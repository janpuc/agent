package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/ui/view"
	ws "github.com/janpuc/agent/internal/workspace"
)

const liveEventStreams = 16

// LiveConfig is the live-mode cockpit configuration.
type LiveConfig struct {
	CanonicalHost  string
	TrustedUser    string
	SocketPath     string
	UIStateDir     string
	Home           string
	Registry       *registry.Registry
	Name           string
	Root           string
	TrustedPeerUID int
}

// liveHandler serves the cockpit in live mode behind the tailnet gate and SO_PEERCRED.
type liveHandler struct {
	home            string
	uiState         string
	canonicalHost   string
	trustedUser     string
	trustedPeerUID  int
	now             func() time.Time
	vh              view.Host
	sseHeartbeat    time.Duration // for tests, 0 means default 15s
	sseWriteTimeout time.Duration // for tests, 0 means default 5s
	sseWatch        time.Duration // for tests, 0 means default 2s
	searchBudget    time.Duration // for tests, 0 means defaultSearchBudget
	streams         chan struct{}
	watches         watchCache
}

// validCanonicalHost accepts the name browsers use, with a port for any port but 443. Serve sends
// X-Forwarded-Host without the port on 443, and the gate compares it exactly.
func validCanonicalHost(host string) error {
	name := host
	if strings.Contains(host, ":") {
		var port string
		var err error
		if name, port, err = net.SplitHostPort(host); err != nil {
			return fmt.Errorf("--canonical-host must be host or host:port: %w", err)
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || n == 443 {
			return fmt.Errorf("--canonical-host port %q is not 1-65535 except 443, which is written without a port", port)
		}
	}
	if name == "" || strings.ContainsAny(name, " /\\@?#[]") || name != strings.ToLower(name) {
		return fmt.Errorf("--canonical-host %q is not a lower case host name", host)
	}
	return nil
}

// newLiveHandler builds the live handler.
func newLiveHandler(cfg LiveConfig) (*liveHandler, error) {
	if cfg.CanonicalHost == "" || cfg.TrustedUser == "" {
		return nil, fmt.Errorf("--canonical-host and --trusted-user are required in live mode")
	}
	if err := validCanonicalHost(cfg.CanonicalHost); err != nil {
		return nil, err
	}
	if cfg.SocketPath != "" && (!filepath.IsAbs(cfg.SocketPath) || filepath.Clean(cfg.SocketPath) != cfg.SocketPath) {
		return nil, fmt.Errorf("--socket must be a clean absolute path")
	}
	if cfg.UIStateDir != "" && (!filepath.IsAbs(cfg.UIStateDir) || filepath.Clean(cfg.UIStateDir) != cfg.UIStateDir) {
		return nil, fmt.Errorf("--ui-state-dir must be a clean absolute path")
	}
	stateDir := cfg.UIStateDir
	if stateDir == "" {
		stateDir = uiStateDir(cfg.Home)
	}
	return &liveHandler{
		home:           cfg.Home,
		uiState:        stateDir,
		canonicalHost:  cfg.CanonicalHost,
		trustedUser:    cfg.TrustedUser,
		trustedPeerUID: cfg.TrustedPeerUID,
		now:            time.Now,
		vh:             view.Host{Registry: cfg.Registry, Home: cfg.Home, Name: cfg.Name, Root: cfg.Root},
		streams:        make(chan struct{}, liveEventStreams),
	}, nil
}

// ServeLive binds a Unix socket, authenticates peers with SO_PEERCRED and serves until ctx
// is cancelled.
func ServeLive(ctx context.Context, cfg LiveConfig) error {
	handler, err := newLiveHandler(cfg)
	if err != nil {
		return err
	}
	sockPath := cfg.SocketPath
	if sockPath == "" {
		sockPath = filepath.Join(handler.stateDir(), "cockpit.sock")
	}
	dir, err := openStateDir(filepath.Dir(sockPath), true)
	if err != nil {
		handler.audit(noActor, "socket_bind", "refused", auditIDs{})
		return fmt.Errorf("socket directory: %w", err)
	}
	defer dir.Close()
	listener, err := dir.listenUnix(filepath.Base(sockPath))
	if err != nil {
		handler.audit(noActor, "socket_bind", "refused", auditIDs{})
		return err
	}
	defer listener.Close()
	handler.audit(noActor, "socket_bind", "ok", auditIDs{})

	fmt.Printf("agent ui: socket at %s (trusted peer uid %d)\n", sockPath, handler.trustedPeerUID)
	fmt.Printf("agent ui: once tailscale serve is configured, https://%s\n", cfg.CanonicalHost)

	uid := handler.trustedPeerUID
	authListener := &peerAuthListener{Listener: listener, handler: handler,
		check: func(conn net.Conn) error { return peerAuth(conn, uid) }}

	// Request contexts derive from the server's lifetime, so a shutdown also ends every open
	// event stream instead of waiting for its next heartbeat.
	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return serveCtx },
	}
	served := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
		case <-served:
			return
		}
		cancelServe()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if server.Shutdown(shutdownCtx) != nil {
			server.Close()
		}
	}()
	err = server.Serve(authListener)
	close(served)
	<-stopped
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (h *liveHandler) stateDir() string {
	if h.uiState != "" {
		return h.uiState
	}
	return uiStateDir(h.home)
}

// peerAuthListener wraps a Unix listener and authenticates each accepted connection.
// A refused peer is closed, audited and the listener continues accepting.
type peerAuthListener struct {
	net.Listener
	check   func(net.Conn) error
	handler *liveHandler
}

func (l *peerAuthListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if err := l.check(conn); err != nil {
			conn.Close()
			l.handler.audit(noActor, "socket_peer_refused", "refused", auditIDs{})
			continue
		}
		return conn, nil
	}
}

func (h *liveHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	writeSecurityHeaders(w)
	if err := h.liveAuthorize(r); err != nil {
		h.audit(noActor, "request_refused", "refused", auditIDs{})
		http.Error(w, "403 forbidden", http.StatusForbidden)
		return
	}

	// Only canonical paths are routed. Ids never need escaping, and a percent-encoded spelling
	// could name an API route that the service worker would not recognise as one.
	if strings.Contains(r.URL.EscapedPath(), "%") {
		writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
		return
	}

	// Static assets: GET and HEAD only.
	if r.URL.Path == "/" || !strings.HasPrefix(r.URL.Path, "/api/") {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
			return
		}
		h.serveStaticAsset(w, r)
		return
	}

	// Route live API.
	switch {
	case r.URL.Path == "/api/v1/snapshot":
		if !allowGetHead(w, r) {
			return
		}
		h.serveSnapshot(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/v1/projects/"):
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			h.serveLiveProject(w, r)
		case http.MethodPost:
			h.serveLiveProjectWrite(w, r)
		default:
			w.Header().Set("Allow", "GET, HEAD, POST")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
		}
	case r.URL.Path == "/api/v1/scratch":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
			return
		}
		h.serveLiveScratchWrite(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/v1/conversations/"):
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			h.serveLiveChat(w, r)
		case http.MethodPost:
			h.serveLiveChatWrite(w, r)
		default:
			w.Header().Set("Allow", "GET, HEAD, POST")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
		}
	case r.URL.Path == "/api/v1/events":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
			return
		}
		h.serveLiveEvents(w, r)
	case r.URL.Path == "/api/v1/usage":
		if !allowGetHead(w, r) {
			return
		}
		h.serveLiveUsage(w, r)
	case r.URL.Path == "/api/v1/attention":
		if !allowGetHead(w, r) {
			return
		}
		h.serveLiveAttention(w, r)
	case r.URL.Path == "/api/v1/today":
		if !allowGetHead(w, r) {
			return
		}
		h.serveLiveToday(w, r)
	case r.URL.Path == "/api/v1/search":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
			return
		}
		h.serveLiveSearch(w, r)
	default:
		writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
	}
}

func allowGetHead(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
	return false
}

func (h *liveHandler) serveStaticAsset(w http.ResponseWriter, r *http.Request) {
	staticPath := strings.TrimPrefix(r.URL.Path, "/")
	if staticPath == "" {
		staticPath = "index.html"
	}
	if !safeStaticName(staticPath) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(embeddedAssets, "assets/bundle/"+staticPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	contentType := mime.TypeByExtension(filepath.Ext(staticPath))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	// Content-hashed Vite assets carry no private data and are immutable across loads.
	// Root HTML, sw.js, theme.js and all API routes remain Cache-Control: no-store.
	if strings.HasPrefix(staticPath, "assets/") {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	if isCompressibleAsset(staticPath) {
		w.Header().Add("Vary", "Accept-Encoding")
		if r.Method == http.MethodGet && len(data) >= minGzipBytes && acceptsGzip(r) {
			if gz, ok := gzipStaticAsset(staticPath, data); ok {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Length", strconv.Itoa(len(gz)))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(gz)
				return
			}
		}
	}
	http.ServeContent(w, r, path.Base(staticPath), time.Time{}, bytes.NewReader(data))
}

func (h *liveHandler) serveSnapshot(w http.ResponseWriter, r *http.Request) {
	attention := h.liveAttention()
	projects, _, err := h.liveProjectsWithAttention(attention)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "")
		return
	}
	now := h.now()
	upcoming, completed := h.liveToday(now, "")
	resp := map[string]any{
		"mode":         "live",
		"capabilities": map[string]any{"read": true, "write": true, "actions": true, "terminalSnapshot": false, "terminalControl": false},
		"observedAt":   now.UTC().Format(time.RFC3339),
		"eventCursor":  fmt.Sprintf("live:%d", now.Unix()),
		"timeZone":     "Europe/Warsaw",
		"projects":     projects,
		"attention":    attention,
		"today": map[string]any{
			"baselineAt": now.Add(-12 * time.Hour).UTC().Format(time.RFC3339),
			"changes":    []any{},
			"upcoming":   upcoming,
			"completed":  completed,
			"coverage":   "Live on this host.",
		},
		"notifications": []any{},
	}
	if obs, stale, pools, ok := h.usagePools(); ok && obs != "" {
		resp["usage"] = uiHostUsage{ObservedAt: obs, Stale: stale, Pools: pools}
	}
	writeJSON(w, r, http.StatusOK, resp)
}

func (h *liveHandler) serveLiveProject(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/projects/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Missing project id.")
		return
	}
	projectName := parts[0]
	if !registry.ValidName(projectName) {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid project name.")
		return
	}
	// Every subroute reads only projects registered on this host.
	if !h.knownProject(projectName) {
		writeError(w, r, http.StatusNotFound, "not_found", "No project matches this id.")
		return
	}
	if len(parts) == 1 {
		h.serveProjectDetail(w, r, projectName)
		return
	}
	sub := parts[1]
	switch sub {
	case "tasks":
		if len(parts) != 2 {
			writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
			return
		}
		tasks, _ := h.liveTasks(projectName)
		writeJSON(w, r, http.StatusOK, tasks)
	case "notes":
		if len(parts) < 3 {
			writeError(w, r, http.StatusBadRequest, "bad_request", "Missing note path.")
			return
		}
		notePath := strings.Join(parts[2:], "/")
		note, err := view.ReadNote(h.vh, projectName, notePath)
		if err != nil {
			writeError(w, r, http.StatusNotFound, "not_found", "")
			return
		}
		writeJSON(w, r, http.StatusOK, uiNote{ID: note.ID, Title: note.Name, Name: note.Name, Markdown: note.Content})
	case "diffs":
		if len(parts) != 2 {
			writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
			return
		}
		diffs := view.ReadProjectDiffs(h.vh, projectName)
		if diffs == nil {
			diffs = []view.RepoDiff{}
		}
		writeJSON(w, r, http.StatusOK, diffs)
	default:
		writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
	}
}

// knownProject reports whether name is a registered project on this host.
func (h *liveHandler) knownProject(name string) bool {
	if h.vh.Registry == nil {
		return false
	}
	if _, ok := h.vh.Registry.Projects[name]; !ok {
		return false
	}
	return h.vh.Registry.ProjectHost(name) == h.vh.Name
}

func (h *liveHandler) serveProjectDetail(w http.ResponseWriter, r *http.Request, name string) {
	attention := h.liveAttention()
	tasks, open := h.liveTasksWithAttention(name, attention)
	project := h.liveOneProject(name, attention, open)
	upcoming, _ := h.liveToday(h.now(), name)
	members := view.ListMembers(h.vh, name)
	if members == nil {
		members = []view.MemberSummary{}
	}
	detail := map[string]any{
		"project":    project,
		"observedAt": h.now().UTC().Format(time.RFC3339),
		"taskLimit":  h.taskLimit(name),
		"openTasks":  open,
		"tasks":      tasks,
		"requests":   h.liveRequests(name),
		"notes":      h.liveNotes(name),
		"members":    members,
		"files":      []any{},
		"diffs":      []any{},
		"schedules":  upcoming,
	}
	if usage := h.liveUsage(name); usage != nil {
		detail["usage"] = usage
	}
	writeJSON(w, r, http.StatusOK, detail)
}

func (h *liveHandler) serveLiveChat(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/conversations/")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 2 || parts[1] != "messages" {
		writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
		return
	}
	projectName, task, ok := splitConversation(parts[0])
	if !ok {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid conversation id.")
		return
	}
	if !h.knownProject(projectName) {
		writeError(w, r, http.StatusNotFound, "not_found", "")
		return
	}

	// A task session runs in its task folder, a project session in the workspace.
	cwd := filepath.Join(h.vh.Root, projectName)
	if task != "" {
		cwd = filepath.Join(cwd, "tasks", task)
		if !exists(cwd) {
			writeError(w, r, http.StatusNotFound, "not_found", "")
			return
		}
	} else if !exists(cwd) {
		writeError(w, r, http.StatusNotFound, "not_found", "")
		return
	}
	var messages []view.Message
	var oldest, next int64
	var hasMore bool
	var model string
	reader, err := view.NewChatReader(h.vh.Home, cwd, projectName, task)
	if err == nil {
		model = reader.LatestModel()
		limit := defaultPageLimit
		if lv := r.URL.Query().Get("limit"); lv != "" {
			if n, err := strconv.Atoi(lv); err == nil && n > 0 && n <= maxPageLimit {
				limit = n
			}
		}
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)

		switch {
		case after > 0:
			var reset bool
			messages, next, reset, err = reader.ReadNew(after)
			if err == nil && reset {
				messages, oldest, next, hasMore, err = reader.ReadVisiblePage(0, limit)
			}
		default:
			messages, oldest, next, hasMore, err = reader.ReadVisiblePage(max(before, 0), limit)
		}
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal", "")
			return
		}
	}

	page := map[string]any{
		"id":          parts[0],
		"projectId":   projectName,
		"title":       projectName,
		"status":      "idle",
		"identity":    map[string]any{"generation": h.generation(projectName)},
		"revision":    fmt.Sprintf("live:%d", next),
		"messages":    liveMessages(messages),
		"eventCursor": fmt.Sprintf("live:%d", h.now().Unix()),
	}
	if model != "" {
		page["model"] = retained(model, 80)
	}
	if receipts := liveReceipts(h.vh.Root, projectName, task); len(receipts) > 0 {
		page["receipts"] = receipts
	}
	if task != "" {
		page["identity"] = map[string]any{"taskId": task}
		page["title"] = task
		if title, status, ok := h.liveOneTask(projectName, task); ok {
			page["title"], page["status"] = title, status
		}
		running := page["status"] != "closed" && ws.RunningTask(filepath.Join(h.vh.Root, projectName), task)
		if live := h.liveStatus(projectName, task, running); live != nil {
			page["live"] = live
			if live.State == "working" && page["status"] != "closed" {
				page["status"] = "working"
			}
			if model == "" && live.Model != "" {
				page["model"] = live.Model
			}
		}
	} else {
		p := h.liveOneProject(projectName, h.liveAttention(), 0)
		page["status"] = p.Status
		if p.Live != nil {
			page["live"] = p.Live
		}
		if model == "" && p.Model != "" {
			page["model"] = p.Model
		}
	}
	if hasMore && oldest > 0 {
		page["beforeCursor"] = strconv.FormatInt(oldest, 10)
	}
	// An after read keeps the client's cursor when nothing new arrived.
	if next > 0 {
		page["afterCursor"] = strconv.FormatInt(next, 10)
	}
	writeJSON(w, r, http.StatusOK, page)
}

func (h *liveHandler) serveLiveEvents(w http.ResponseWriter, r *http.Request) {
	if h.streams != nil {
		select {
		case h.streams <- struct{}{}:
			defer func() { <-h.streams }()
		default:
			writeError(w, r, http.StatusTooManyRequests, "too_many_streams", "Too many open event streams.")
			return
		}
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	// Every write leaves a deadline on the connection, so it is never reused.
	w.Header().Set("Connection", "close")

	initialSeq := h.now().Unix()
	if err := h.writeSSE(w, rc, fmt.Sprintf("id: live:%d\ndata: {}\n\n", initialSeq)); err != nil {
		return
	}

	ticker := time.NewTicker(15 * time.Second)
	if h.sseHeartbeat > 0 {
		ticker.Reset(h.sseHeartbeat)
	}
	defer ticker.Stop()
	seq := initialSeq

	// Changes are found by polling. A handler without a registry (the gate tests) only sends
	// heartbeats.
	var poll <-chan time.Time
	var seen liveWatch
	if h.vh.Registry != nil {
		poller := time.NewTicker(h.watchInterval())
		defer poller.Stop()
		poll = poller.C
		seen = h.currentWatch()
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-poll:
			next := h.currentWatch()
			frames := watchFrames(seen, next, &seq)
			seen = next
			if len(frames) == 0 {
				continue
			}
			if err := h.writeSSE(w, rc, strings.Join(frames, "")); err != nil {
				return
			}
		case <-ticker.C:
			seq++
			if err := h.writeSSE(w, rc, fmt.Sprintf("id: live:%d\nevent: heartbeat\ndata: {}\n\n", seq)); err != nil {
				return
			}
		}
	}
}

// writeSSE sets the write deadline first, then writes and flushes the frame under it, so a
// client that stops reading cannot hold the handler past the deadline. Any error ends the
// stream. The deadline is left in place: the next frame sets a new one.
func (h *liveHandler) writeSSE(w http.ResponseWriter, rc *http.ResponseController, frame string) error {
	timeout := h.sseWriteTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if err := rc.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	if _, err := io.WriteString(w, frame); err != nil {
		return err
	}
	return rc.Flush()
}

func (h *liveHandler) serveLiveUsage(w http.ResponseWriter, r *http.Request) {
	observed, stale, pools, ok := h.usagePools()
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "")
		return
	}
	writeJSON(w, r, http.StatusOK, uiHostUsage{ObservedAt: observed, Stale: stale, Pools: pools})
}

func (h *liveHandler) serveLiveAttention(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, http.StatusOK, h.liveAttention())
}

func (h *liveHandler) serveLiveToday(w http.ResponseWriter, r *http.Request) {
	upcoming, completed := h.liveToday(h.now(), "")
	writeJSON(w, r, http.StatusOK, map[string]any{"upcoming": upcoming, "completed": completed})
}

// audit records an event attributed to actor. See writeAudit.
func (h *liveHandler) audit(actor auditActor, action, code string, ids auditIDs) {
	writeAudit(h.stateDir(), h.now(), actor, action, code, ids)
}

// actor is the authenticated identity of a request that passed the tailnet gate.
func (h *liveHandler) actor() auditActor {
	return auditActor{User: h.trustedUser}
}
