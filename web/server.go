package main

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed static
var staticFiles embed.FS

type Server struct {
	cfg   Config
	r2    *R2
	index *Index
	auth  *Auth

	zipMu   sync.Mutex
	zips    map[string]zipTicket
	mux     *http.ServeMux
	started time.Time
}

type zipTicket struct {
	filename string
	entries  []zipEntry
	expires  time.Time
}

type zipEntry struct {
	key, name string // storage key, name in the archive
	modified  int64
}

const (
	indexMaxAge   = 20 * time.Second
	textLimit     = 512 << 10
	maxJSONBody   = 4 << 20
	workerCount   = 8
	maxShareTime  = 7 * 24 * time.Hour // the longest a presigned URL can live
	linkSignEvery = time.Hour          // raw links are re-signed hourly so browsers can cache them
)

func NewServer(cfg Config, r2 *R2) *Server {
	s := &Server{cfg: cfg, r2: r2, index: NewIndex(r2), auth: NewAuth(cfg.Password, cfg.SecretKey),
		zips: map[string]zipTicket{}, mux: http.NewServeMux(), started: time.Now()}

	static, _ := fs.Sub(staticFiles, "static")
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, static, "index.html")
	})

	s.mux.HandleFunc("GET /api/session", s.handleSession)
	s.mux.HandleFunc("POST /api/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/objects", s.private(s.handleObjects))
	s.mux.HandleFunc("GET /api/raw", s.private(s.handleRaw))
	s.mux.HandleFunc("GET /api/text", s.private(s.handleText))
	s.mux.HandleFunc("PUT /api/upload", s.private(s.handleUpload))
	s.mux.HandleFunc("POST /api/folder", s.private(s.handleFolder))
	s.mux.HandleFunc("POST /api/move", s.private(s.handleMove))
	s.mux.HandleFunc("POST /api/delete", s.private(s.handleDelete))
	s.mux.HandleFunc("POST /api/visibility", s.private(s.handleVisibility))
	s.mux.HandleFunc("POST /api/share", s.private(s.handleShare))
	s.mux.HandleFunc("POST /api/zip", s.private(s.handleZipTicket))
	s.mux.HandleFunc("GET /api/zip/{ticket}/{name}", s.private(s.handleZip))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; "+
		"img-src 'self' data: blob: https:; media-src 'self' blob: https:; frame-src 'self' https:; "+
		"connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-cache")
	// Every state-changing call must carry this header. Browsers won't add a custom
	// header to a cross-site request, so it stops cross-site request forgery.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Loft") != "1" {
		httpError(w, http.StatusForbidden, "missing X-Loft header")
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) private(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.auth.Valid(r) {
			httpError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		next(w, r)
	}
}

// MARK: - Session

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"authRequired": s.auth.Required(),
		"authed":       s.auth.Valid(r),
		"bucket":       s.cfg.Bucket,
		"publicURL":    s.cfg.PublicURL,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct{ Password string }
	if !readJSON(w, r, &body) {
		return
	}
	ok, locked := s.auth.CheckPassword(body.Password)
	switch {
	case locked:
		httpError(w, http.StatusTooManyRequests, "Too many attempts. Try again in a few minutes.")
	case !ok:
		httpError(w, http.StatusUnauthorized, "Wrong password")
	default:
		s.auth.SetSession(w, r)
		writeJSON(w, map[string]bool{"ok": true})
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.ClearSession(w, r)
	writeJSON(w, map[string]bool{"ok": true})
}

// MARK: - Browsing

func (s *Server) handleObjects(w http.ResponseWriter, r *http.Request) {
	maxAge := indexMaxAge
	if r.URL.Query().Get("fresh") == "1" {
		maxAge = 0
	}
	objects, err := s.index.Snapshot(r.Context(), maxAge)
	if err != nil {
		httpError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]any{"objects": objects})
}

// handleRaw redirects to a short-lived signed R2 URL, so file bytes never pass
// through this server. Links are signed per hour so the browser can cache them.
// p=1 marks a private file; the browser knows each file's visibility.
func (s *Server) handleRaw(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	key := q.Get("key")
	if !validKey(key) {
		httpError(w, http.StatusBadRequest, "invalid key")
		return
	}
	extra := url.Values{}
	name := path.Base(key)
	if q.Get("dl") == "1" {
		extra.Set("response-content-disposition", disposition("attachment", name))
	} else {
		extra.Set("response-content-disposition", disposition("inline", name))
		if t := previewType(name); t != "" {
			extra.Set("response-content-type", t)
		}
	}
	signedAt := time.Now().Truncate(linkSignEvery)
	storage := toStorage(key, q.Get("p") == "1")
	w.Header().Set("Cache-Control", "private, max-age=1800")
	http.Redirect(w, r, s.r2.Presign(http.MethodGet, storage, 2*linkSignEvery, extra, signedAt), http.StatusFound)
}

func (s *Server) handleText(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if !validKey(key) {
		httpError(w, http.StatusBadRequest, "invalid key")
		return
	}
	storage := toStorage(key, r.URL.Query().Get("p") == "1")
	resp, err := s.r2.Get(r.Context(), storage, "bytes=0-"+itoa(textLimit-1))
	if err != nil {
		httpErrorFrom(w, err)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// Content-Range is "bytes 0-N/TOTAL"; R2 answers 206 even when the whole file fits.
	if _, total, ok := strings.Cut(resp.Header.Get("Content-Range"), "/"); ok {
		if n, err := strconv.Atoi(total); err == nil && n > textLimit {
			w.Header().Set("X-Truncated", "1")
		}
	}
	io.Copy(w, resp.Body)
}

// MARK: - Changes

// handleUpload stores a file. Images and videos are public unless
// visibility=private is given; everything else is private unless visibility=public.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	key := q.Get("key")
	if !validKey(key) || strings.HasSuffix(key, "/") {
		httpError(w, http.StatusBadRequest, "invalid file name")
		return
	}
	if r.ContentLength < 0 {
		httpError(w, http.StatusLengthRequired, "Content-Length required")
		return
	}
	if _, err := s.index.Snapshot(r.Context(), time.Hour); err != nil {
		httpErrorFrom(w, err)
		return
	}
	if s.index.Exists(key) {
		httpError(w, http.StatusConflict, "a file with that name already exists")
		return
	}
	private := !isMedia(key)
	switch q.Get("visibility") {
	case "private":
		private = true
	case "public":
		private = false
	}
	contentType := r.Header.Get("Content-Type")
	if contentType == "" || contentType == "application/octet-stream" {
		if t := mime.TypeByExtension(strings.ToLower(path.Ext(key))); t != "" {
			contentType = t
		}
	}
	storage := toStorage(key, private)
	if err := s.r2.Put(r.Context(), storage, contentType, r.Body, r.ContentLength); err != nil {
		log.Printf("upload %s: %v", storage, err)
		httpErrorFrom(w, err)
		return
	}
	obj := Object{Key: storage, Size: r.ContentLength, Modified: time.Now().UnixMilli()}
	s.index.Put(obj)
	obj.Key, obj.Private = key, private
	writeJSON(w, obj)
}

func (s *Server) handleFolder(w http.ResponseWriter, r *http.Request) {
	var body struct{ Key string }
	if !readJSON(w, r, &body) {
		return
	}
	if !validKey(body.Key) || !strings.HasSuffix(body.Key, "/") {
		httpError(w, http.StatusBadRequest, "invalid folder name")
		return
	}
	if err := s.putFolderMarker(r.Context(), body.Key); err != nil {
		httpErrorFrom(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// Folder markers are empty objects that only hold a name, so they stay public.
func (s *Server) putFolderMarker(ctx context.Context, key string) error {
	if err := s.r2.Put(ctx, key, "application/x-directory", strings.NewReader(""), 0); err != nil {
		return err
	}
	s.index.Put(Object{Key: key, Modified: time.Now().UnixMilli()})
	return nil
}

// relocation copies one stored object to a new storage key and deletes the original.
type relocation struct {
	from Entry
	to   string // storage key
}

func (s *Server) relocate(ctx context.Context, moves []relocation) map[int]error {
	return parallel(len(moves), func(i int) error {
		m := moves[i]
		if err := s.r2.Copy(ctx, m.from.Object.Key, m.to); err != nil {
			return err
		}
		obj := m.from.Object
		obj.Key = m.to
		s.index.Put(obj)
		if err := s.r2.Delete(ctx, m.from.Object.Key); err != nil {
			return err
		}
		s.index.Remove(m.from.Object.Key)
		return nil
	})
}

// handleMove renames or moves files and folders, keeping each file's
// visibility. R2 has no rename, so each object is copied and the original deleted.
func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Moves []struct{ From, To string }
	}
	if !readJSON(w, r, &body) {
		return
	}
	if _, err := s.index.Snapshot(r.Context(), indexMaxAge); err != nil {
		httpErrorFrom(w, err)
		return
	}

	var moves []relocation
	sources := map[string]bool{}
	var vacated []string
	for _, m := range body.Moves {
		if !validKey(m.From) || !validKey(m.To) || strings.HasSuffix(m.From, "/") != strings.HasSuffix(m.To, "/") {
			httpError(w, http.StatusBadRequest, "invalid move")
			return
		}
		if m.From == m.To {
			continue
		}
		if strings.HasSuffix(m.From, "/") && strings.HasPrefix(m.To, m.From) {
			httpError(w, http.StatusBadRequest, "can't move a folder into itself")
			return
		}
		for _, e := range s.index.Expand([]string{m.From}) {
			to := m.To
			if strings.HasSuffix(m.From, "/") {
				to = m.To + strings.TrimPrefix(e.Logical, m.From)
			}
			moves = append(moves, relocation{e, toStorage(to, e.Private)})
			sources[e.Logical] = true
		}
		vacated = append(vacated, m.From)
	}
	for _, m := range moves {
		to, _ := toLogical(m.to)
		if s.index.Exists(to) && !sources[to] {
			httpError(w, http.StatusConflict, "“"+path.Base(strings.TrimSuffix(to, "/"))+"” already exists there")
			return
		}
	}
	failed := s.relocate(r.Context(), moves)
	s.keepParents(r.Context(), vacated)
	s.respondBatch(w, len(moves), failed)
}

// handleVisibility makes files public or private. For a folder it changes
// every file inside it.
func (s *Server) handleVisibility(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keys    []string
		Private bool
	}
	if !readJSON(w, r, &body) {
		return
	}
	for _, k := range body.Keys {
		if !validKey(k) {
			httpError(w, http.StatusBadRequest, "invalid key")
			return
		}
	}
	if _, err := s.index.Snapshot(r.Context(), indexMaxAge); err != nil {
		httpErrorFrom(w, err)
		return
	}
	var moves []relocation
	for _, e := range s.index.Expand(body.Keys) {
		if e.Private == body.Private || strings.HasSuffix(e.Logical, "/") {
			continue
		}
		to := toStorage(e.Logical, body.Private)
		if _, taken := s.index.Get(to); taken {
			httpError(w, http.StatusConflict, "“"+path.Base(e.Logical)+"” exists both as public and private")
			return
		}
		moves = append(moves, relocation{e, to})
	}
	s.respondBatch(w, len(moves), s.relocate(r.Context(), moves))
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	var body struct{ Keys []string }
	if !readJSON(w, r, &body) {
		return
	}
	for _, k := range body.Keys {
		if !validKey(k) {
			httpError(w, http.StatusBadRequest, "invalid key")
			return
		}
	}
	if _, err := s.index.Snapshot(r.Context(), indexMaxAge); err != nil {
		httpErrorFrom(w, err)
		return
	}
	entries := s.index.Expand(body.Keys)
	failed := parallel(len(entries), func(i int) error {
		key := entries[i].Object.Key
		if err := s.r2.Delete(r.Context(), key); err != nil {
			return err
		}
		s.index.Remove(key)
		return nil
	})
	s.keepParents(r.Context(), body.Keys)
	s.respondBatch(w, len(entries), failed)
}

// keepParents leaves a folder in place when the last thing in it is moved or
// deleted, as people expect from a drive. R2 itself only has keys, so an
// emptied folder would otherwise disappear.
func (s *Server) keepParents(ctx context.Context, removed []string) {
	done := map[string]bool{}
	for _, k := range removed {
		parent := path.Dir(strings.TrimSuffix(k, "/"))
		if parent == "." || parent == "/" || done[parent] {
			continue
		}
		done[parent] = true
		if len(s.index.Expand([]string{parent + "/"})) == 0 {
			if err := s.putFolderMarker(ctx, parent+"/"); err != nil {
				log.Printf("keeping folder %s: %v", parent, err)
			}
		}
	}
}

func (s *Server) respondBatch(w http.ResponseWriter, total int, failed map[int]error) {
	if len(failed) == 0 {
		writeJSON(w, map[string]any{"ok": true, "count": total})
		return
	}
	var first error
	for _, err := range failed {
		first = err
		break
	}
	log.Printf("%d of %d operations failed, e.g. %v", len(failed), total, first)
	httpError(w, http.StatusBadGateway, itoa(len(failed))+" of "+itoa(total)+" failed: "+first.Error())
}

// MARK: - Sharing and downloads

func (s *Server) handleShare(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key     string
		Private bool
		Seconds int
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !validKey(body.Key) || strings.HasSuffix(body.Key, "/") {
		httpError(w, http.StatusBadRequest, "invalid key")
		return
	}
	d := time.Duration(body.Seconds) * time.Second
	d = max(time.Minute, min(d, maxShareTime))
	name := path.Base(body.Key)
	extra := url.Values{"response-content-disposition": {disposition("inline", name)}}
	if t := previewType(name); t != "" {
		extra.Set("response-content-type", t)
	}
	writeJSON(w, map[string]any{
		"url":     s.r2.Presign(http.MethodGet, toStorage(body.Key, body.Private), d, extra, time.Now()),
		"expires": time.Now().Add(d).UnixMilli(),
	})
}

// handleZipTicket prepares a zip download of files and folders. The browser then
// navigates to the returned URL, which streams the archive.
func (s *Server) handleZipTicket(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keys []string
		Name string
	}
	if !readJSON(w, r, &body) {
		return
	}
	if _, err := s.index.Snapshot(r.Context(), indexMaxAge); err != nil {
		httpErrorFrom(w, err)
		return
	}
	var entries []zipEntry
	used := map[string]bool{}
	for _, sel := range body.Keys {
		if !validKey(sel) {
			continue
		}
		base := path.Dir(strings.TrimSuffix(sel, "/")) + "/" // entries are named relative to the selection's parent
		if base == "./" {
			base = ""
		}
		for _, e := range s.index.Expand([]string{sel}) {
			rel := strings.TrimPrefix(e.Logical, base)
			name := rel
			for i := 2; used[name]; i++ {
				ext := path.Ext(rel)
				name = strings.TrimSuffix(rel, ext) + " (" + itoa(i) + ")" + ext
			}
			used[name] = true
			entries = append(entries, zipEntry{e.Object.Key, name, e.Object.Modified})
		}
	}
	if len(entries) == 0 {
		httpError(w, http.StatusBadRequest, "nothing to download")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || strings.ContainsAny(name, "/\\") {
		name = "Loft"
	}
	ticket := randomID()
	s.zipMu.Lock()
	for id, t := range s.zips {
		if time.Now().After(t.expires) {
			delete(s.zips, id)
		}
	}
	s.zips[ticket] = zipTicket{filename: name + ".zip", entries: entries, expires: time.Now().Add(5 * time.Minute)}
	s.zipMu.Unlock()
	writeJSON(w, map[string]string{"url": "/api/zip/" + ticket + "/" + url.PathEscape(name+".zip")})
}

func (s *Server) handleZip(w http.ResponseWriter, r *http.Request) {
	s.zipMu.Lock()
	t, ok := s.zips[r.PathValue("ticket")]
	s.zipMu.Unlock()
	if !ok || time.Now().After(t.expires) {
		httpError(w, http.StatusNotFound, "this download link has expired")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", disposition("attachment", t.filename))
	zw := zip.NewWriter(w)
	for _, e := range t.entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Store, Modified: time.UnixMilli(e.modified)}
		if strings.HasSuffix(e.key, "/") {
			if _, err := zw.CreateHeader(header); err != nil {
				return
			}
			continue
		}
		resp, err := s.r2.Get(r.Context(), e.key, "")
		if err != nil {
			log.Printf("zip %s: %v", e.key, err)
			return // the browser reports the download as failed
		}
		fw, err := zw.CreateHeader(header)
		if err == nil {
			_, err = io.Copy(fw, resp.Body)
		}
		resp.Body.Close()
		if err != nil {
			return
		}
	}
	zw.Close()
}

// MARK: - Helpers

// validKey rejects keys that would be awkward or dangerous as paths: empty
// segments, "." and "..", leading slashes and control characters.
func validKey(key string) bool {
	if key == "" || len(key) > 1024 || strings.HasPrefix(key, "/") {
		return false
	}
	if strings.HasPrefix(key+"/", privatePrefix) {
		return false // reserved for private files
	}
	segments := strings.Split(strings.TrimSuffix(key, "/"), "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	for _, c := range key {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

// previewType is the content type to serve a file as when viewing it in the
// browser, for the kinds the preview can show. Uploads from some tools are stored
// as application/octet-stream, which would otherwise download instead.
func previewType(name string) string {
	t := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	if t == "application/pdf" || strings.HasPrefix(t, "image/") || strings.HasPrefix(t, "video/") || strings.HasPrefix(t, "audio/") {
		return t
	}
	return ""
}

// isMedia reports whether a file is an image or a video, which uploads make public by default.
func isMedia(name string) bool {
	t := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	return strings.HasPrefix(t, "image/") || strings.HasPrefix(t, "video/")
}

// Minimal containers have almost no system MIME table, so register the common
// media types here. Visibility and previews depend on them.
func init() {
	for ext, t := range map[string]string{
		".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".jfif": "image/jpeg", ".gif": "image/gif",
		".webp": "image/webp", ".avif": "image/avif", ".svg": "image/svg+xml", ".bmp": "image/bmp", ".ico": "image/x-icon",
		".heic": "image/heic", ".heif": "image/heif", ".tif": "image/tiff", ".tiff": "image/tiff",
		".mp4": "video/mp4", ".m4v": "video/x-m4v", ".mov": "video/quicktime", ".webm": "video/webm", ".mkv": "video/x-matroska",
		".avi": "video/x-msvideo", ".ogv": "video/ogg", ".3gp": "video/3gpp",
		".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".wav": "audio/wav", ".flac": "audio/flac",
		".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/opus", ".aiff": "audio/aiff",
		".pdf": "application/pdf",
	} {
		mime.AddExtensionType(ext, t)
	}
}

func disposition(kind, filename string) string {
	return mime.FormatMediaType(kind, map[string]string{"filename": filename})
}

// parallel runs fn for 0..n-1 on a few workers and returns the errors by index.
func parallel(n int, fn func(int) error) map[int]error {
	var mu sync.Mutex
	failed := map[int]error{}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(workerCount, n) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if err := fn(i); err != nil {
					mu.Lock()
					failed[i] = err
					mu.Unlock()
				}
			}
		}()
	}
	for i := range n {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return failed
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody)).Decode(v); err != nil {
		httpError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func httpErrorFrom(w http.ResponseWriter, err error) {
	var s3 *S3Error
	switch {
	case IsNotFound(err):
		httpError(w, http.StatusNotFound, "file not found")
	case errors.As(err, &s3):
		httpError(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, context.Canceled):
		httpError(w, 499, "cancelled")
	default:
		httpError(w, http.StatusInternalServerError, err.Error())
	}
}

func randomID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func itoa(n int) string { return strconv.Itoa(n) }
