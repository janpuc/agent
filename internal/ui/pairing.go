package ui

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	deviceCookieName = "agent_ui_token"
	pairingTTL       = 10 * time.Minute
	maxPairFailures  = 5
	pairWindow       = time.Minute
	maxPendingCodes  = 3
	cookieMaxAge     = 30 * 24 * 3600 // 30 days
	codeAlphabet     = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
)

type PairedDevice struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	TokenHash string `json:"tokenHash,omitempty"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt"`
}

type pendingCode struct {
	ID        string `json:"id"`
	Label     string `json:"label,omitempty"`
	CodeHash  string `json:"codeHash"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt"`
}

// pairLimiter keeps the pairing attempts of the last minute. Each attempt reserves its own
// slot, which stays as a failure unless the attempt releases it.
type pairLimiter struct {
	mu       sync.Mutex
	attempts []*pairAttempt
}

type pairAttempt struct{ at time.Time }

// try atomically checks the budget and reserves one attempt. Returns nil if rate limited.
func (l *pairLimiter) try(now time.Time) *pairAttempt {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now)
	if len(l.attempts) >= maxPairFailures {
		return nil
	}
	attempt := &pairAttempt{at: now}
	l.attempts = append(l.attempts, attempt)
	return attempt
}

// release removes the caller's own reservation and leaves every other attempt in place, so a
// success or a malformed request does not refund someone else's failure.
func (l *pairLimiter) release(attempt *pairAttempt) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, a := range l.attempts {
		if a == attempt {
			l.attempts = append(l.attempts[:i], l.attempts[i+1:]...)
			return
		}
	}
}

func (l *pairLimiter) prune(now time.Time) {
	cutoff := now.Add(-pairWindow)
	kept := l.attempts[:0]
	for _, a := range l.attempts {
		if a.at.After(cutoff) {
			kept = append(kept, a)
		}
	}
	l.attempts = kept
}

func uiStateDir(home string) string {
	return filepath.Join(home, ".local/state/agents/ui")
}

// lockUIState opens the owner-only state directory and takes its lock. Close the directory
// after the lock, which releases it.
func lockUIState(home string) (*stateDir, *os.File, error) {
	dir, err := openStateDir(uiStateDir(home), true)
	if err != nil {
		return nil, nil, err
	}
	lock, err := dir.lock()
	if err != nil {
		dir.Close()
		return nil, nil, err
	}
	return dir, lock, nil
}

// maxStateFile caps devices.json and pending.json.
const maxStateFile = 256 << 10

func hashSecret(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func equalHash(a, b string) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func normalizeCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sanitizeLabel(label string) string {
	label = strings.Join(strings.Fields(label), " ")
	runes := []rune(label)
	if len(runes) > 48 {
		runes = runes[:48]
	}
	return string(runes)
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func generatePairingCode() (string, error) {
	raw := make([]byte, 16) // more bytes to avoid rejection looping
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	chars := make([]byte, 8)
	ri := 0
	for i := 0; i < 8 && ri < len(raw); ri++ {
		b := raw[ri]
		// Rejection sampling: only accept values in a complete multiple of the alphabet size.
		// 256 / 31 = 8 remainder 8, so reject b >= 248.
		if int(b) >= 248 {
			continue
		}
		chars[i] = codeAlphabet[int(b)%len(codeAlphabet)]
		i++
	}
	if ri >= len(raw) {
		// Fallback: modulo is biased but we tried rejection first.
		for i := 0; i < 8; i++ {
			chars[i] = codeAlphabet[int(raw[i])%len(codeAlphabet)]
		}
	}
	return string(chars[:4]) + "-" + string(chars[4:]), nil
}

// CreatePairingCode generates one single-use code valid for 10 minutes. The clock is read
// after the state lock is held.
func CreatePairingCode(home, label string, clock func() time.Time) (string, time.Time, error) {
	dir, lock, err := lockUIState(home)
	if err != nil {
		return "", time.Time{}, err
	}
	defer dir.Close()
	defer lock.Close()
	now := clock()

	pending, err := readPending(dir, now)
	if err != nil {
		return "", time.Time{}, err
	}
	if len(pending) >= maxPendingCodes {
		return "", time.Time{}, errors.New("too many pending codes")
	}
	code, err := generatePairingCode()
	if err != nil {
		return "", time.Time{}, err
	}
	id, err := randomHex(4)
	if err != nil {
		return "", time.Time{}, err
	}
	expires := now.UTC().Add(pairingTTL)
	pending = append(pending, pendingCode{
		ID:        id,
		Label:     sanitizeLabel(label),
		CodeHash:  hashSecret(normalizeCode(code)),
		CreatedAt: now.UTC().Format(time.RFC3339),
		ExpiresAt: expires.Format(time.RFC3339),
	})
	if err := writePending(dir, pending); err != nil {
		return "", time.Time{}, err
	}
	return code, expires, nil
}

// RedeemPairingCode consumes a valid single-use code. Returns the device (without token hash)
// and the raw token. The raw token is only for Set-Cookie. Expiry is checked against the clock
// read after the state lock is held, so a wait for the lock cannot extend a code's life.
func RedeemPairingCode(home, code, label string, clock func() time.Time) (PairedDevice, string, error) {
	normalized := normalizeCode(code)
	if len(normalized) != 8 {
		return PairedDevice{}, "", errors.New("invalid pairing code")
	}
	dir, lock, err := lockUIState(home)
	if err != nil {
		return PairedDevice{}, "", err
	}
	defer dir.Close()
	defer lock.Close()
	now := clock()

	pending, err := readPending(dir, now)
	if err != nil {
		return PairedDevice{}, "", err
	}
	wantHash := hashSecret(normalized)
	matchedIndex := -1
	for i, item := range pending {
		if equalHash(item.CodeHash, wantHash) {
			matchedIndex = i
			break
		}
	}
	if matchedIndex < 0 {
		_ = writePending(dir, pending)
		return PairedDevice{}, "", errors.New("invalid pairing code")
	}
	matched := pending[matchedIndex]
	rawToken, err := randomHex(32)
	if err != nil {
		return PairedDevice{}, "", err
	}
	deviceID, err := randomHex(6)
	if err != nil {
		return PairedDevice{}, "", err
	}
	deviceLabel := sanitizeLabel(label)
	if deviceLabel == "" {
		deviceLabel = matched.Label
	}
	if deviceLabel == "" {
		deviceLabel = "device-" + deviceID[:6]
	}
	expiresAt := now.UTC().Add(cookieMaxAge * time.Second)
	device := PairedDevice{
		ID:        deviceID,
		Label:     deviceLabel,
		TokenHash: hashSecret(rawToken),
		CreatedAt: now.UTC().Format(time.RFC3339),
		ExpiresAt: expiresAt.Format(time.RFC3339),
	}
	devices, err := readDevices(dir)
	if err != nil {
		return PairedDevice{}, "", err
	}
	// The new store is encoded and size checked before the code is consumed, so a store that
	// would cross the cap leaves both files and the code as they were.
	devicesData, err := encodeState(append(liveDevices(devices, now), device))
	if err != nil {
		return PairedDevice{}, "", fmt.Errorf("devices.json: %w", err)
	}
	remaining := append(append([]pendingCode{}, pending[:matchedIndex]...), pending[matchedIndex+1:]...)
	if err := writePending(dir, remaining); err != nil {
		return PairedDevice{}, "", err
	}
	if err := dir.writeFile("devices.json", devicesData); err != nil {
		return PairedDevice{}, "", err
	}
	public := device
	public.TokenHash = ""
	return public, rawToken, nil
}

// VerifyDeviceToken checks rawToken against stored device hashes in constant time.
func VerifyDeviceToken(home, rawToken string, now time.Time) (*PairedDevice, bool) {
	if len(rawToken) < 32 {
		return nil, false
	}
	dir, err := openStateDir(uiStateDir(home), false)
	if err != nil {
		return nil, false
	}
	devices, err := readDevices(dir)
	dir.Close()
	if err != nil {
		return nil, false
	}
	wantHash := hashSecret(rawToken)
	for i := range devices {
		if !equalHash(devices[i].TokenHash, wantHash) {
			continue
		}
		if devices[i].ExpiresAt == "" {
			return nil, false // device without expiry is invalid
		}
		exp, err := time.Parse(time.RFC3339, devices[i].ExpiresAt)
		if err != nil || !now.Before(exp) {
			return nil, false // malformed or expired
		}
		copyDevice := devices[i]
		copyDevice.TokenHash = ""
		return &copyDevice, true
	}
	return nil, false
}

// ListDevices returns all paired devices without their token hashes.
func ListDevices(home string) ([]PairedDevice, error) {
	dir, err := openStateDir(uiStateDir(home), false)
	if errors.Is(err, os.ErrNotExist) {
		return []PairedDevice{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	devices, err := readDevices(dir)
	if err != nil {
		return nil, err
	}
	out := make([]PairedDevice, len(devices))
	for i, d := range devices {
		d.TokenHash = ""
		out[i] = d
	}
	return out, nil
}

// RevokeDevice removes one device by id, or every paired device when target is "all". Expired
// devices are pruned against the clock, read with the state lock held.
func RevokeDevice(home, target string, clock func() time.Time) (int, error) {
	if target == "" {
		return 0, errors.New("missing device id")
	}
	dir, lock, err := lockUIState(home)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	defer lock.Close()

	devices, err := readDevices(dir)
	if err != nil {
		return 0, err
	}
	if target == "all" {
		count := len(devices)
		if err := writeDevices(dir, []PairedDevice{}); err != nil {
			return 0, err
		}
		if err := writePending(dir, []pendingCode{}); err != nil {
			return 0, fmt.Errorf("revoked %d devices but failed to clear pending codes: %w", count, err)
		}
		return count, nil
	}
	kept := make([]PairedDevice, 0, len(devices))
	removed := 0
	for _, d := range devices {
		if d.ID == target {
			removed++
			continue
		}
		kept = append(kept, d)
	}
	if removed == 0 {
		return 0, fmt.Errorf("device %s not found", target)
	}
	if err := writeDevices(dir, liveDevices(kept, clock())); err != nil {
		return 0, err
	}
	return removed, nil
}

// readPending returns the unexpired pending codes. A missing file is empty, an unsafe or
// unreadable one is an error so a write never replaces state it could not read.
func readPending(dir *stateDir, now time.Time) ([]pendingCode, error) {
	data, err := dir.readFile("pending.json", maxStateFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var raw []pendingCode
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("pending.json: %w", err)
	}
	valid := make([]pendingCode, 0, len(raw))
	for _, item := range raw {
		exp, err := time.Parse(time.RFC3339, item.ExpiresAt)
		if err != nil || !now.Before(exp) {
			continue
		}
		valid = append(valid, item)
	}
	return valid, nil
}

func writePending(dir *stateDir, pending []pendingCode) error {
	if pending == nil {
		pending = []pendingCode{}
	}
	data, err := encodeState(pending)
	if err != nil {
		return fmt.Errorf("pending.json: %w", err)
	}
	return dir.writeFile("pending.json", data)
}

// encodeState encodes a state file and refuses one the reader would reject, so no write can
// leave a store that later reads, verification and revoke cannot open.
func encodeState(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	if len(data) > maxStateFile {
		return nil, fmt.Errorf("state would be %d bytes, over the %d byte cap", len(data), maxStateFile)
	}
	return data, nil
}

// liveDevices drops devices whose cookie has expired or whose expiry cannot be read.
func liveDevices(devices []PairedDevice, now time.Time) []PairedDevice {
	kept := make([]PairedDevice, 0, len(devices))
	for _, d := range devices {
		if exp, err := time.Parse(time.RFC3339, d.ExpiresAt); err == nil && now.Before(exp) {
			kept = append(kept, d)
		}
	}
	return kept
}

// readDevices returns the paired devices, none when the file is missing.
func readDevices(dir *stateDir) ([]PairedDevice, error) {
	data, err := dir.readFile("devices.json", maxStateFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var devices []PairedDevice
	if err := json.Unmarshal(data, &devices); err != nil {
		return nil, fmt.Errorf("devices.json: %w", err)
	}
	return devices, nil
}

func writeDevices(dir *stateDir, devices []PairedDevice) error {
	if devices == nil {
		devices = []PairedDevice{}
	}
	data, err := encodeState(devices)
	if err != nil {
		return fmt.Errorf("devices.json: %w", err)
	}
	return dir.writeFile("devices.json", data)
}

func deviceTokenFromRequest(r *http.Request) string {
	cookie, err := r.Cookie(deviceCookieName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cookie.Value)
}

func setDeviceCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     deviceCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   cookieMaxAge,
	})
}

func clearDeviceCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     deviceCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// Pairing handlers on liveHandler.

func (h *liveHandler) handlePair(w http.ResponseWriter, r *http.Request) {
	attempt := h.limiter.try(h.now())
	if attempt == nil {
		h.audit(h.actor(nil), "pair", "rate_limited", auditIDs{})
		writeError(w, r, http.StatusTooManyRequests, "rate_limited", "")
		return
	}
	var body struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	if !decodeSingleJSON(w, r, &body) {
		h.limiter.release(attempt)
		writeError(w, r, http.StatusBadRequest, "bad_request", "")
		return
	}
	device, token, err := RedeemPairingCode(h.home, body.Code, body.Label, h.now)
	if err != nil {
		// The reservation stays as this attempt's failure.
		h.audit(h.actor(nil), "pair", "not_found", auditIDs{})
		writeError(w, r, http.StatusBadRequest, "bad_request", "")
		return
	}
	h.limiter.release(attempt)
	setDeviceCookie(w, token)
	h.audit(h.actor(nil), "pair", "ok", auditIDs{Target: device.ID})
	writeJSON(w, r, http.StatusOK, device)
}

// decodeSingleJSON reads exactly one JSON value from a body capped at 1 KiB. A second decode
// on the same decoder must report io.EOF, so trailing data the decoder buffered is caught too.
func decodeSingleJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if err := decoder.Decode(value); err != nil {
		return false
	}
	var extra json.RawMessage
	return errors.Is(decoder.Decode(&extra), io.EOF)
}

func (h *liveHandler) handleDevices(w http.ResponseWriter, r *http.Request, device *PairedDevice) {
	devices, err := ListDevices(h.home)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "")
		return
	}
	h.audit(h.actor(device), "devices_listed", "ok", auditIDs{})
	writeJSON(w, r, http.StatusOK, devices)
}

func (h *liveHandler) handleRevoke(w http.ResponseWriter, r *http.Request, device *PairedDevice) {
	var body struct {
		ID string `json:"id"`
	}
	if !decodeSingleJSON(w, r, &body) {
		writeError(w, r, http.StatusBadRequest, "bad_request", "")
		return
	}
	if body.ID == "" || (body.ID != "all" && !validDeviceID(body.ID)) {
		writeError(w, r, http.StatusBadRequest, "bad_request", "")
		return
	}
	count, err := RevokeDevice(h.home, body.ID, h.now)
	if err != nil {
		h.audit(h.actor(device), "revoke", "not_found", auditIDs{Target: body.ID})
		writeError(w, r, http.StatusNotFound, "not_found", "")
		return
	}
	h.audit(h.actor(device), "revoke", "ok", auditIDs{Target: body.ID})
	writeJSON(w, r, http.StatusOK, map[string]int{"revoked": count})
}

// validDeviceID reports whether id is a valid device identifier (12 hex chars).
func validDeviceID(id string) bool {
	if len(id) != 12 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' {
			continue
		}
		return false
	}
	return true
}
