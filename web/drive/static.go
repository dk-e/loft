package drive

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed static
var staticFiles embed.FS

const (
	foreverCache = "max-age=31536000, immutable"
	// Vercel keeps these at its edge until the next deploy and strips the header,
	// so browsers and other proxies only ever follow Cache-Control.
	edgeCacheHeader = "Vercel-CDN-Cache-Control"
)

// staticSite serves the web app. Its files are addressed by a hash of their
// contents, so browsers can keep them forever and still get new ones at once.
type staticSite struct {
	files   fs.FS
	version string
	page    []byte
}

func newStaticSite(r2Origin string) (*staticSite, error) {
	files, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, err
	}
	var all bytes.Buffer
	err = fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, name)
		all.WriteString(name)
		all.Write(data)
		return err
	})
	if err != nil {
		return nil, err
	}
	page, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return nil, err
	}
	version := sha256Hex(all.Bytes())[:12]
	html := strings.NewReplacer(
		routePrefix+"/static/", routePrefix+"/static/"+version+"/",
		"{{r2}}", r2Origin,
	).Replace(string(page))
	return &staticSite{files: files, version: version, page: []byte(html)}, nil
}

func (s *staticSite) servePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("ETag", `"`+sha256Hex(s.page)[:16]+`"`)
	w.Header().Set(edgeCacheHeader, "max-age=31536000")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(s.page))
}

func (s *staticSite) serveFile(w http.ResponseWriter, r *http.Request) {
	// A page from another deploy may ask for a version this one doesn't have.
	// It gets the current file, uncached so it can't stick under the wrong name.
	if r.PathValue("version") == s.version {
		w.Header().Set("Cache-Control", "public, "+foreverCache)
		w.Header().Set(edgeCacheHeader, "max-age=31536000")
	}
	http.ServeFileFS(w, r, s.files, r.PathValue("file"))
}
