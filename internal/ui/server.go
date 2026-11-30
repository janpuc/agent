package ui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// BuildHint tells operators how to build the embedded browser assets.
const BuildHint = "From the workspace root, run mise run cockpit-build. See the agent README for a standalone build."

const (
	defaultPort         = 8791
	defaultHeartbeat    = 15 * time.Second
	defaultEventStreams = 8
)

const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'none'; object-src 'none'"

//go:embed all:assets
var embeddedAssets embed.FS

// Config controls one fixture preview server. NewHandler defaults every zero field.
type Config struct {
	Port         int
	Assets       fs.FS
	Heartbeat    time.Duration
	EventStreams int
}

// Server is the read-only fixture API and static file handler.
type Server struct {
	ws          *workspace
	assets      fs.FS
	assetsBuilt bool
	port        int
	heartbeat   time.Duration
	streams     chan struct{}
}

// NewHandler builds the fixture handler. It never reads the filesystem at request time when
// Assets is supplied; the default embedded assets include only the committed placeholder until
// the web build writes index.html.
func NewHandler(cfg Config) (*Server, error) {
	ws, err := loadWorkspace(fixtureWorkspace)
	if err != nil {
		return nil, err
	}
	if cfg.Port == 0 {
		cfg.Port = defaultPort
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("port %d is outside 1-65535", cfg.Port)
	}
	if cfg.Heartbeat <= 0 {
		cfg.Heartbeat = defaultHeartbeat
	}
	if cfg.EventStreams <= 0 {
		cfg.EventStreams = defaultEventStreams
	}
	assets := cfg.Assets
	if assets == nil {
		sub, err := fs.Sub(embeddedAssets, "assets/bundle")
		if err != nil {
			return nil, err
		}
		assets = sub
	}
	info, err := fs.Stat(assets, "index.html")
	built := err == nil && !info.IsDir()
	return &Server{
		ws:          ws,
		assets:      assets,
		assetsBuilt: built,
		port:        cfg.Port,
		heartbeat:   cfg.Heartbeat,
		streams:     make(chan struct{}, cfg.EventStreams),
	}, nil
}

// AssetsBuilt reports whether the embedded tree has a browser entry point. A Go-only build has
// the placeholder only, and the command prints BuildHint instead of failing to compile.
func (s *Server) AssetsBuilt() bool { return s.assetsBuilt }

// Serve binds the fixed loopback address and serves until ctx is canceled.
func Serve(ctx context.Context, cfg Config) error {
	port := cfg.Port
	if port == 0 {
		port = defaultPort
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	tcp, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		listener.Close()
		return fmt.Errorf("unexpected listener address %s", listener.Addr())
	}
	cfg.Port = tcp.Port
	handler, err := NewHandler(cfg)
	if err != nil {
		listener.Close()
		return err
	}
	if !handler.AssetsBuilt() {
		fmt.Fprintf(os.Stderr, "agent ui: UI assets are not built. %s\n", BuildHint)
	}
	fmt.Printf("agent ui: fixtures at http://127.0.0.1:%d\n", tcp.Port)

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	shutdown := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdownCtx)
		case <-shutdown:
		}
	}()
	err = server.Serve(listener)
	close(shutdown)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	writeSecurityHeaders(w)
	if !loopbackRemote(r.RemoteAddr) {
		writeError(w, r, http.StatusForbidden, "forbidden", "Requests are accepted from loopback only.")
		return
	}
	if !s.allowedHost(r.Host) {
		writeError(w, r, http.StatusForbidden, "forbidden", "The Host header does not name this loopback preview.")
		return
	}
	if !allowedOrigin(r.Host, r.Header.Values("Origin")) {
		writeError(w, r, http.StatusForbidden, "forbidden", "The Origin header is not this loopback preview.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Fixture mode is read-only.")
		return
	}
	if r.URL.Path == "/api/v1/snapshot" {
		writeJSON(w, r, http.StatusOK, s.ws.Snapshot)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/") {
		s.serveAPI(w, r)
		return
	}
	s.serveStatic(w, r)
}

func writeSecurityHeaders(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Security-Policy", contentSecurityPolicy)
	header.Set("Cross-Origin-Opener-Policy", "same-origin")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=()")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Cache-Control", "no-store")
}

func loopbackRemote(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) allowedHost(host string) bool {
	return host == "127.0.0.1:"+strconv.Itoa(s.port) || host == "localhost:"+strconv.Itoa(s.port)
}

func allowedOrigin(host string, values []string) bool {
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		return false
	}
	origin := values[0]
	// The preview is plain HTTP. Comparing the full serialized origin rejects schemes, paths,
	// userinfo and the opaque null origin before they reach a route.
	return origin == "http://"+host
}

func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	segments := strings.Split(rest, "/")
	if rest == "events" {
		s.serveEvents(w, r)
		return
	}
	if rest == "search" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
			return
		}
		s.serveSearch(w, r)
		return
	}
	if rest == "" || len(segments) < 2 || segments[0] != "projects" && segments[0] != "conversations" {
		writeError(w, r, http.StatusNotFound, "not_found", "No fixture resource matches this path.")
		return
	}
	if len(segments) > 4 || !validID(segments[1]) {
		writeError(w, r, http.StatusBadRequest, "bad_request", "The path identifier is invalid.")
		return
	}
	switch segments[0] {
	case "projects":
		s.serveProject(w, r, segments)
	case "conversations":
		if len(segments) == 3 && segments[2] == "messages" {
			s.serveMessages(w, r, segments[1])
			return
		}
		writeError(w, r, http.StatusNotFound, "not_found", "No fixture resource matches this path.")
	}
}

func (s *Server) serveProject(w http.ResponseWriter, r *http.Request, segments []string) {
	id := segments[1]
	detail, ok := s.ws.Projects[id]
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "No fixture project matches this id.")
		return
	}
	if len(segments) == 2 {
		writeJSON(w, r, http.StatusOK, detail)
		return
	}
	sections, err := decodeProject(detail)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "bad_request", "The fixture project is malformed.")
		return
	}
	if len(segments) == 3 {
		switch segments[2] {
		case "tasks":
			writeJSON(w, r, http.StatusOK, sections.Tasks)
		case "requests":
			writeJSON(w, r, http.StatusOK, sections.Requests)
		case "schedules":
			writeJSON(w, r, http.StatusOK, sections.Schedules)
		case "usage":
			if len(sections.Usage) == 0 {
				writeError(w, r, http.StatusNotFound, "not_found", "This fixture project has no usage.")
				return
			}
			writeJSON(w, r, http.StatusOK, sections.Usage)
		case "terminal-snapshot":
			if len(sections.Terminal) == 0 {
				writeError(w, r, http.StatusNotFound, "not_found", "This fixture project has no terminal snapshot.")
				return
			}
			writeJSON(w, r, http.StatusOK, sections.Terminal)
		default:
			writeError(w, r, http.StatusNotFound, "not_found", "No fixture resource matches this path.")
		}
		return
	}
	resourceID := segments[3]
	if !validID(resourceID) {
		writeError(w, r, http.StatusBadRequest, "bad_request", "The resource identifier is invalid.")
		return
	}
	var resources []json.RawMessage
	switch segments[2] {
	case "notes":
		resources = sections.Notes
	case "files":
		resources = sections.Files
	case "diffs":
		resources = sections.Diffs
	default:
		writeError(w, r, http.StatusNotFound, "not_found", "No fixture resource matches this path.")
		return
	}
	resource := findResource(resources, resourceID)
	if resource == nil {
		writeError(w, r, http.StatusNotFound, "not_found", "No fixture resource matches this id.")
		return
	}
	writeJSON(w, r, http.StatusOK, resource)
}

type projectSections struct {
	Tasks     []json.RawMessage `json:"tasks"`
	Requests  []json.RawMessage `json:"requests"`
	Notes     []json.RawMessage `json:"notes"`
	Files     []json.RawMessage `json:"files"`
	Diffs     []json.RawMessage `json:"diffs"`
	Schedules []json.RawMessage `json:"schedules"`
	Usage     json.RawMessage   `json:"usage"`
	Terminal  json.RawMessage   `json:"terminal"`
}

func decodeProject(detail json.RawMessage) (projectSections, error) {
	var sections projectSections
	if err := json.Unmarshal(detail, &sections); err != nil {
		return projectSections{}, err
	}
	if sections.Tasks == nil {
		sections.Tasks = []json.RawMessage{}
	}
	if sections.Requests == nil {
		sections.Requests = []json.RawMessage{}
	}
	if sections.Notes == nil {
		sections.Notes = []json.RawMessage{}
	}
	if sections.Files == nil {
		sections.Files = []json.RawMessage{}
	}
	if sections.Diffs == nil {
		sections.Diffs = []json.RawMessage{}
	}
	if sections.Schedules == nil {
		sections.Schedules = []json.RawMessage{}
	}
	return sections, nil
}

func findResource(resources []json.RawMessage, id string) json.RawMessage {
	for _, raw := range resources {
		var resource struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &resource); err == nil && resource.ID == id {
			return raw
		}
	}
	return nil
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if encodedPathHasSlash(r) {
		http.NotFound(w, r)
		return
	}
	if !s.assetsBuilt {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.Method != http.MethodHead {
			fmt.Fprintf(w, "UI assets are not built. %s\n", BuildHint)
		}
		return
	}
	name := ""
	if r.URL.Path == "/" {
		name = "index.html"
	} else if !strings.HasPrefix(r.URL.Path, "/") {
		http.NotFound(w, r)
		return
	} else {
		name = strings.TrimPrefix(r.URL.Path, "/")
	}
	if !safeStaticName(name) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	contentType := mime.TypeByExtension(filepath.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, path.Base(name), time.Time{}, bytes.NewReader(data))
}

// safeStaticName keeps a request inside the embedded tree. Dotfiles are never served, so the
// committed placeholder cannot be read through the browser either.
func safeStaticName(name string) bool {
	if name == "" || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "bad_request", "The fixture could not be encoded.")
		return
	}
	data = append(data, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Add("Vary", "Accept-Encoding")
	if r.Method != http.MethodHead && len(data) >= minGzipBytes && acceptsGzip(r) {
		if gz, ok := gzipBytes(data); ok {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(len(gz)))
			w.WriteHeader(status)
			_, _ = w.Write(gz)
			return
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	body := map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	}
	writeJSON(w, r, status, body)
}

func (s *Server) serveSearch(w http.ResponseWriter, r *http.Request) {
	q, msg := validateSearchQuery(r.URL.Query().Get("q"))
	if msg != "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", msg)
		return
	}
	needleLower := strings.ToLower(q)
	hits := make([]uiSearchHit, 0, searchMaxHits)
	for _, conv := range s.ws.Conversations {
		var ident struct {
			TaskID string `json:"taskId"`
		}
		_ = json.Unmarshal(conv.Identity, &ident)
		label := conv.ProjectID
		if ident.TaskID != "" {
			label = conv.ProjectID + " / " + ident.TaskID
		}
		for _, raw := range conv.Messages {
			var m struct {
				ID       string `json:"id"`
				At       string `json:"at"`
				Heading  string `json:"heading"`
				Markdown string `json:"markdown"`
				Surface  string `json:"surface"`
			}
			if json.Unmarshal(raw, &m) != nil || m.Surface != "" || m.At == "" {
				continue
			}
			plain := plainPreview(m.Markdown)
			if !strings.Contains(strings.ToLower(m.Heading), needleLower) && !strings.Contains(strings.ToLower(plain), needleLower) {
				continue
			}
			hits = append(hits, uiSearchHit{
				ConversationID: conv.ID,
				ProjectID:      conv.ProjectID,
				TaskID:         ident.TaskID,
				Label:          label,
				MessageID:      m.ID,
				At:             m.At,
				Heading:        m.Heading,
				Snippet:        searchSnippet(plain, q, 200),
			})
		}
	}
	if len(hits) > searchMaxHits {
		hits = hits[:searchMaxHits]
	}
	writeJSON(w, r, http.StatusOK, uiSearchResponse{Query: q, Hits: hits, Partial: false})
}

// encodedPathHasSlash reports whether the client encoded a separator differently from URL.Path.
// Such a path is never needed by the static preview.
func encodedPathHasSlash(r *http.Request) bool {
	if r.URL.RawPath == "" {
		return false
	}
	return strings.Contains(strings.ToLower(r.URL.RawPath), "%2f") ||
		strings.Contains(strings.ToLower(r.URL.RawPath), "%5c")
}
