//go:build linux

package ui

import (
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLiveGzipAndStaticCaching(t *testing.T) {
	h, _ := liveFixture(t)

	// 1. JSON snapshot compresses when client accepts gzip and stays no-store.
	req := gatedRequest(http.MethodGet, "/api/v1/snapshot", "")
	req.Header.Set("Accept-Encoding", "gzip, br")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("snapshot status %d", w.Code)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("snapshot Cache-Control = %q, want no-store", got)
	}
	if got := w.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("snapshot Content-Encoding = %q, want gzip", got)
	}
	gr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	body, err := io.ReadAll(gr)
	gr.Close()
	if err != nil || !strings.Contains(string(body), `"mode":"live"`) {
		t.Fatalf("decompressed snapshot unexpected: %v %s", err, string(body))
	}

	// 2. Explicit gzip;q=0 does not compress.
	req2 := gatedRequest(http.MethodGet, "/api/v1/snapshot", "")
	req2.Header.Set("Accept-Encoding", "gzip;q=0")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2)
	if got := w2.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("gzip;q=0 was compressed: %q", got)
	}

	// 3. Root HTML stays no-store; hashed JS gets immutable + gzip; woff2 gets immutable + no gzip.
	reqRoot := gatedRequest(http.MethodGet, "/", "")
	reqRoot.Header.Set("Accept-Encoding", "gzip")
	wRoot := httptest.NewRecorder()
	h.ServeHTTP(wRoot, reqRoot)
	if got := wRoot.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("/ Cache-Control = %q, want no-store", got)
	}

	entries, err := fs.ReadDir(embeddedAssets, "assets/bundle/assets")
	if err != nil {
		t.Fatalf("read embedded assets: %v", err)
	}
	var jsName, fontName string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".js") && jsName == "" {
			jsName = e.Name()
		}
		if strings.HasSuffix(e.Name(), ".woff2") && fontName == "" {
			fontName = e.Name()
		}
	}
	if jsName != "" {
		reqJS := gatedRequest(http.MethodGet, "/assets/"+jsName, "")
		reqJS.Header.Set("Accept-Encoding", "gzip")
		wJS := httptest.NewRecorder()
		h.ServeHTTP(wJS, reqJS)
		if wJS.Code != http.StatusOK {
			t.Fatalf("js status %d", wJS.Code)
		}
		if !strings.Contains(wJS.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("js Cache-Control = %q, want immutable", wJS.Header().Get("Cache-Control"))
		}
		if wJS.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("js Content-Encoding = %q, want gzip", wJS.Header().Get("Content-Encoding"))
		}
	}
	if fontName != "" {
		reqFont := gatedRequest(http.MethodGet, "/assets/"+fontName, "")
		reqFont.Header.Set("Accept-Encoding", "gzip")
		wFont := httptest.NewRecorder()
		h.ServeHTTP(wFont, reqFont)
		if wFont.Code != http.StatusOK {
			t.Fatalf("font status %d", wFont.Code)
		}
		if !strings.Contains(wFont.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("font Cache-Control = %q, want immutable", wFont.Header().Get("Cache-Control"))
		}
		if wFont.Header().Get("Content-Encoding") != "" {
			t.Fatalf("woff2 should not be gzipped, got %q", wFont.Header().Get("Content-Encoding"))
		}
	}
}
