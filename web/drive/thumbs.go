package drive

import (
	"context"
	"io"
	"log"
	"net/http"
	"path"
	"strings"
	"time"
)

// Thumbnails are made by the browser, which can decode far more formats than the
// server (including video), and kept in the drive's private data. They are
// named after the file's ETag, so they survive renames and go stale on their own
// when the contents change.
const (
	thumbDir = privatePrefix + driveDataDir + "thumbs/"
	// Images this small are their own thumbnail. The browser has the same limit.
	thumbMinSize = 64 << 10
	maxThumbSize = 512 << 10
)

func thumbKey(o Object) string { return thumbDir + o.ETag }

func hasThumb(o Object) bool {
	t := previewType(o.Key)
	return o.ETag != "" && (strings.HasPrefix(t, "video/") || strings.HasPrefix(t, "image/") && o.Size > thumbMinSize)
}

// thumbSource finds the file a thumbnail request is about.
func (s *Server) thumbSource(w http.ResponseWriter, r *http.Request) (Object, bool) {
	key := r.URL.Query().Get("key")
	if !validKey(key) {
		httpError(w, http.StatusBadRequest, "invalid key")
		return Object{}, false
	}
	storage := toStorage(key, r.URL.Query().Get("p") == "1")
	// Most requests are for files already listed; only an unknown one is worth re-listing for.
	for _, maxAge := range []time.Duration{time.Hour, indexMaxAge} {
		if err := s.index.Refresh(r.Context(), maxAge); err != nil {
			httpErrorFrom(w, err)
			return Object{}, false
		}
		if o, ok := s.index.Get(storage); ok {
			return o, true
		}
	}
	httpError(w, http.StatusNotFound, "file not found")
	return Object{}, false
}

// handleThumb serves a file's thumbnail, or 404 if none has been made yet. These
// come through the server rather than by redirect because R2 only speaks
// HTTP/1.1, where a browser fetches six at a time. The URL changes with the file.
func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	o, ok := s.thumbSource(w, r)
	if !ok {
		return
	}
	source, contentType := o.Key, previewType(o.Key)
	if hasThumb(o) {
		source, contentType = thumbKey(o), ""
	} else if !strings.HasPrefix(contentType, "image/") {
		httpError(w, http.StatusNotFound, "no thumbnail")
		return
	}
	resp, err := s.r2.Get(r.Context(), source, "")
	if err != nil {
		httpErrorFrom(w, err)
		return
	}
	defer resp.Body.Close()
	if contentType == "" {
		contentType = resp.Header.Get("Content-Type")
	}
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "private, "+foreverCache)
	// A small SVG is served as is, and must not run scripts if opened directly.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	io.Copy(w, resp.Body)
}

func (s *Server) handlePutThumb(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxThumbSize))
	if err != nil {
		httpError(w, http.StatusRequestEntityTooLarge, "thumbnail too large")
		return
	}
	contentType := http.DetectContentType(data)
	if contentType != "image/webp" && contentType != "image/png" {
		httpError(w, http.StatusBadRequest, "not a thumbnail")
		return
	}
	o, ok := s.thumbSource(w, r)
	if !ok {
		return
	}
	if !hasThumb(o) {
		httpError(w, http.StatusBadRequest, path.Base(o.Key)+" doesn't need a thumbnail")
		return
	}
	if err := s.r2.Put(r.Context(), thumbKey(o), contentType, strings.NewReader(string(data)), int64(len(data))); err != nil {
		httpErrorFrom(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// deleteThumb removes a deleted file's thumbnail. An identical copy of the file
// shares it, and just gets a new one made.
func (s *Server) deleteThumb(ctx context.Context, o Object) {
	if !hasThumb(o) {
		return
	}
	if err := s.r2.Delete(ctx, thumbKey(o)); err != nil {
		log.Printf("deleting thumbnail of %s: %v", o.Key, err)
	}
}
