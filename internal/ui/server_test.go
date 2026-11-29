package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const testPort = 8791

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":     &fstest.MapFile{Data: []byte("<!doctype html><title>fixture cockpit</title>")},
		"app.js":         &fstest.MapFile{Data: []byte("console.log('fixture')")},
		"nested/app.css": &fstest.MapFile{Data: []byte("body { color: black }")},
		".gitignore":     &fstest.MapFile{Data: []byte("placeholder")},
		"secret.txt":     &fstest.MapFile{Data: []byte("TOP SECRET")},
	}
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	server, err := NewHandler(Config{Port: testPort, Assets: testAssets(), Heartbeat: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func baseRequest(method, target string) *http.Request {
	request := httptest.NewRequest(method, "http://127.0.0.1:8791"+target, nil)
	request.RemoteAddr = "127.0.0.1:50000"
	return request
}

func serve(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestFixtureServerGatesLoopbackHostAndOrigin(t *testing.T) {
	server := newTestServer(t)
	cases := []struct {
		name   string
		change func(*http.Request)
		want   int
	}{
		{name: "loopback same host", change: func(*http.Request) {}, want: http.StatusOK},
		{name: "localhost host", change: func(r *http.Request) { r.Host = "localhost:8791" }, want: http.StatusOK},
		{name: "same origin", change: func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:8791") }, want: http.StatusOK},
		{name: "remote address", change: func(r *http.Request) { r.RemoteAddr = "10.1.2.3:50000" }, want: http.StatusForbidden},
		{name: "rebound host", change: func(r *http.Request) { r.Host = "attacker.test:8791" }, want: http.StatusForbidden},
		{name: "wrong port", change: func(r *http.Request) { r.Host = "127.0.0.1:9999" }, want: http.StatusForbidden},
		{name: "foreign origin", change: func(r *http.Request) { r.Header.Set("Origin", "http://attacker.test") }, want: http.StatusForbidden},
		{name: "other loopback origin", change: func(r *http.Request) { r.Header.Set("Origin", "http://localhost:8791") }, want: http.StatusForbidden},
		{name: "opaque origin", change: func(r *http.Request) { r.Header.Set("Origin", "null") }, want: http.StatusForbidden},
		{name: "https origin", change: func(r *http.Request) { r.Header.Set("Origin", "https://127.0.0.1:8791") }, want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := baseRequest(http.MethodGet, "/api/v1/snapshot")
			tc.change(request)
			if got := serve(server, request).Code; got != tc.want {
				t.Fatalf("status %d, want %d", got, tc.want)
			}
		})
	}

	recorder := serve(server, baseRequest(http.MethodGet, "/api/v1/snapshot"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("snapshot status %d", recorder.Code)
	}
	csp := recorder.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "script-src 'self'") ||
		strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") ||
		strings.Contains(csp, "http:") {
		t.Fatalf("content security policy is not restrictive: %q", csp)
	}
	var snapshot struct {
		Mode         string `json:"mode"`
		Capabilities struct {
			Write bool `json:"write"`
		} `json:"capabilities"`
		EventCursor string `json:"eventCursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Mode != "fixtures" || snapshot.Capabilities.Write || snapshot.EventCursor != "fixture:4" {
		t.Fatalf("unexpected fixture snapshot: %+v", snapshot)
	}
}

func TestFixtureServerRejectsEveryWriteMethod(t *testing.T) {
	server := newTestServer(t)
	methods := []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions}
	paths := []string{"/", "/api/v1/snapshot", "/api/v1/conversations/wb-t12/messages", "/pair", "/api/v1/tasks"}
	for _, method := range methods {
		for _, path := range paths {
			recorder := serve(server, baseRequest(method, path))
			if recorder.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: status %d, want 405", method, path, recorder.Code)
			}
			if allow := recorder.Header().Get("Allow"); allow != "GET, HEAD" {
				t.Errorf("%s %s: Allow %q", method, path, allow)
			}
		}
	}
}

func TestFixtureServerKeepsStaticPathsInsideTheEmbeddedTree(t *testing.T) {
	server := newTestServer(t)
	for _, tc := range []struct{ path, contains string }{
		{path: "/", contains: "fixture cockpit"},
		{path: "/index.html", contains: "fixture cockpit"},
		{path: "/app.js", contains: "console.log"},
		{path: "/nested/app.css", contains: "body"},
	} {
		recorder := serve(server, baseRequest(http.MethodGet, tc.path))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), tc.contains) {
			t.Errorf("%s: status %d body %q", tc.path, recorder.Code, recorder.Body.String())
		}
	}
	for _, target := range []string{
		"/.gitignore",
		"/../secret.txt",
		"/%2e%2e/secret.txt",
		"/%2e%2e%2fsecret.txt",
		"/..%2fsecret.txt",
		"/nested/../secret.txt",
		"/nested/../.gitignore",
		"//secret.txt",
		"/nested",
	} {
		recorder := serve(server, baseRequest(http.MethodGet, target))
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", target, recorder.Code)
		}
		if strings.Contains(recorder.Body.String(), "TOP SECRET") {
			t.Errorf("%s leaked a file outside the allowed static names", target)
		}
	}
}
