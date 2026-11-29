package ui

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
)

const minGzipBytes = 512

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
		return w
	},
}

var staticGzipCache sync.Map // staticPath -> []byte

func acceptsGzip(r *http.Request) bool {
	for _, raw := range r.Header.Values("Accept-Encoding") {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			enc, params, _ := strings.Cut(part, ";")
			if !strings.EqualFold(strings.TrimSpace(enc), "gzip") {
				continue
			}
			// Respect explicit q=0 rejection.
			rejected := false
			for _, p := range strings.Split(params, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					v = strings.TrimSpace(v)
					if v == "0" || v == "0.0" || v == "0.00" || v == "0.000" {
						rejected = true
					}
				}
			}
			if !rejected {
				return true
			}
		}
	}
	return false
}

func isCompressibleAsset(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".js", ".css", ".svg", ".json", ".webmanifest", ".txt":
		return true
	default:
		return false
	}
}

func gzipBytes(data []byte) ([]byte, bool) {
	var buf bytes.Buffer
	buf.Grow(len(data) / 2)
	gw := gzipWriterPool.Get().(*gzip.Writer)
	gw.Reset(&buf)
	_, werr := gw.Write(data)
	cerr := gw.Close()
	gw.Reset(nil)
	gzipWriterPool.Put(gw)
	if werr != nil || cerr != nil || buf.Len() >= len(data) {
		return nil, false
	}
	return buf.Bytes(), true
}

func gzipStaticAsset(staticPath string, data []byte) ([]byte, bool) {
	if cached, ok := staticGzipCache.Load(staticPath); ok {
		b := cached.([]byte)
		return b, len(b) > 0
	}
	gz, ok := gzipBytes(data)
	if !ok {
		staticGzipCache.Store(staticPath, []byte(nil))
		return nil, false
	}
	staticGzipCache.Store(staticPath, gz)
	return gz, true
}
