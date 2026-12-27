package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"strings"
)

// compressed makes text smaller on the way to browsers. Photos and videos already are.
func compressed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Header.Get("Range") != "" || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		smaller := &gzipWriter{ResponseWriter: w}
		defer smaller.close()
		next.ServeHTTP(smaller, r)
	})
}

type gzipWriter struct {
	http.ResponseWriter
	zip       *gzip.Writer // nil for everything that is sent as it is
	isStarted bool
}

func (w *gzipWriter) WriteHeader(status int) {
	if !w.isStarted && status >= http.StatusOK {
		w.isStarted = true
		w.Header().Add("Vary", "Accept-Encoding")
		if status == http.StatusOK && isText(w.Header().Get("Content-Type")) {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Del("Content-Length")
			w.Header().Del("Accept-Ranges")
			w.zip, _ = gzip.NewWriterLevel(w.ResponseWriter, gzip.BestSpeed)
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *gzipWriter) Write(data []byte) (int, error) {
	if !w.isStarted {
		w.WriteHeader(http.StatusOK)
	}
	if w.zip != nil {
		return w.zip.Write(data)
	}
	return w.ResponseWriter.Write(data)
}

// ReadFrom lets the system send originals straight from the disk.
func (w *gzipWriter) ReadFrom(from io.Reader) (int64, error) {
	if !w.isStarted {
		w.WriteHeader(http.StatusOK)
	}
	if w.zip != nil {
		return io.Copy(w.zip, from)
	}
	return io.Copy(w.ResponseWriter, from)
}

func (w *gzipWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *gzipWriter) close() {
	if w.zip != nil {
		w.zip.Close()
	}
}

func isText(contentType string) bool {
	kind, _, _ := strings.Cut(contentType, ";")
	return strings.HasPrefix(kind, "text/") || kind == "application/json" || kind == "image/svg+xml"
}

// withTag lets browsers keep the pages, and only ask whether there is a new version.
func withTag(files fs.FS, next http.Handler) http.Handler {
	sum := sha256.New()
	fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, path)
		sum.Write(data)
		return err
	})
	tag := `W/"` + hex.EncodeToString(sum.Sum(nil))[:16] + `"`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", tag)
		next.ServeHTTP(w, r)
	})
}
