package ui

import (
	"errors"
	"net/http"
	"strings"
)

// liveAuthorize checks the full live-mode tailnet gate. Returns nil on success.
func (h *liveHandler) liveAuthorize(r *http.Request) error {
	if !strings.EqualFold(r.Host, "localhost") {
		return errors.New("host is not localhost")
	}
	// X-Forwarded-Host: exactly one value, must match canonical host.
	xfh := r.Header.Values("X-Forwarded-Host")
	if len(xfh) != 1 || xfh[0] != h.canonicalHost {
		return errors.New("X-Forwarded-Host mismatch")
	}
	// X-Forwarded-Proto: exactly one value, must be "https".
	xfp := r.Header.Values("X-Forwarded-Proto")
	if len(xfp) != 1 || xfp[0] != "https" {
		return errors.New("X-Forwarded-Proto is not https")
	}
	// Tailscale-User-Login: exactly one value, non-empty, must match.
	login := r.Header.Values("Tailscale-User-Login")
	if len(login) != 1 || login[0] == "" || login[0] != h.trustedUser {
		return errors.New("Tailscale-User-Login mismatch")
	}
	// Reject Funnel and variant spellings by presence, even with an empty value. Serve 1.104.7
	// sets the canonical identity headers but passes underscore variants through, so any key that
	// normalises to a Tailscale or forwarding header while containing an underscore is refused.
	for key := range r.Header {
		normal := strings.ToLower(strings.ReplaceAll(key, "_", "-"))
		if normal == "tailscale-funnel-request" {
			return errors.New("funnel request refused")
		}
		if strings.Contains(key, "_") && (strings.HasPrefix(normal, "tailscale-") || strings.HasPrefix(normal, "x-forwarded-")) {
			return errors.New("underscore variant identity header present")
		}
	}
	// Origin check: non-GET/HEAD writes require exactly one matching Origin and X-Cockpit-Action,
	// since any site open in a browser on the tailnet could otherwise drive a write.
	// GET, HEAD and SSE accept absent Origin, and reject a mismatched Origin if present.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		origins := r.Header.Values("Origin")
		if len(origins) != 1 || origins[0] != "https://"+h.canonicalHost {
			return errors.New("origin mismatch")
		}
		if r.Header.Get("X-Cockpit-Action") == "" {
			return errors.New("missing X-Cockpit-Action")
		}
	} else {
		if origins := r.Header.Values("Origin"); len(origins) > 0 {
			if len(origins) != 1 || origins[0] != "https://"+h.canonicalHost {
				return errors.New("origin mismatch")
			}
		}
	}
	return nil
}
