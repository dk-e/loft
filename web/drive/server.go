package drive

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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

type Server struct {
	cfg      Config
	r2       *R2
	index    *Index
	auth     *Auth
	settings *SettingsStore

	mux *http.ServeMux
	csp string
}

const (
	indexMaxAge   = 20 * time.Second
	textLimit     = 512 << 10
	maxJSONBody   = 4 << 20
	workerCount   = 32
	maxShareTime  = 7 * 24 * time.Hour // the longest a presigned URL can live
	linkSignEvery = time.Hour          // raw links are re-signed hourly so browsers can cache them

	// Files go from the browser straight to R2. Larger ones go in parts, which
	// R2 needs to be equal in size (bar the last) and at most 10,000 of.
	singleUploadMax = 100 << 20
	minPartSize     = 16 << 20
	maxParts        = 10000
	uploadLinkLife  = 6 * time.Hour
)

// Everything the drive serves, apart from the page itself, lives under this
// prefix so it can share a domain with the bucket's public files.
const routePrefix = "/_loft"

func New(cfg Config) (*Server, error) {
	r2, err := NewR2(cfg.Endpoint, cfg.Bucket, cfg.AccessKey, cfg.SecretKey)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, r2: r2, index: NewIndex(r2), auth: NewAuth(cfg.Password, cfg.SecretKey),
		settings: &SettingsStore{r2: r2}, mux: http.NewServeMux()}
	// The browser talks to R2 directly for uploads and zip downloads.
	s.csp = "default-src 'self'; script-src 'self'; style-src 'self'; " +
		"img-src 'self' data: blob: https:; media-src 'self' blob: https:; frame-src 'self' https:; " +
		"connect-src 'self' " + r2.endpoint.String() + "; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

	static, err := newStaticSite(r2.endpoint.String())
	if err != nil {
		return nil, err
	}
	s.mux.HandleFunc("GET /{$}", static.servePage)
	s.mux.HandleFunc("GET "+routePrefix+"/static/{version}/{file}", static.serveFile)

	s.mux.HandleFunc("GET "+routePrefix+"/api/session", s.handleSession)
	s.mux.HandleFunc("POST "+routePrefix+"/api/login", s.handleLogin)
	s.mux.HandleFunc("POST "+routePrefix+"/api/logout", s.handleLogout)
	s.mux.HandleFunc("GET "+routePrefix+"/api/objects", s.private(s.handleObjects))
	s.mux.HandleFunc("GET "+routePrefix+"/api/raw", s.private(s.handleRaw))
	s.mux.HandleFunc("GET "+routePrefix+"/api/thumb", s.private(s.handleThumb))
	s.mux.HandleFunc("POST "+routePrefix+"/api/thumb", s.private(s.handlePutThumb))
	s.mux.HandleFunc("GET "+routePrefix+"/api/text", s.private(s.handleText))
	s.mux.HandleFunc("POST "+routePrefix+"/api/uploads", s.private(s.handleStartUpload))
	s.mux.HandleFunc("POST "+routePrefix+"/api/uploads/finish", s.private(s.handleFinishUpload))
	s.mux.HandleFunc("POST "+routePrefix+"/api/uploads/abort", s.private(s.handleAbortUpload))
	s.mux.HandleFunc("POST "+routePrefix+"/api/folder", s.private(s.handleFolder))
	s.mux.HandleFunc("POST "+routePrefix+"/api/move", s.private(s.handleMove))
	s.mux.HandleFunc("POST "+routePrefix+"/api/delete", s.private(s.handleDelete))
	s.mux.HandleFunc("POST "+routePrefix+"/api/visibility", s.private(s.handleVisibility))
	s.mux.HandleFunc("GET "+routePrefix+"/api/settings", s.private(s.handleGetSettings))
	s.mux.HandleFunc("PUT "+routePrefix+"/api/settings", s.private(s.handlePutSettings))
	s.mux.HandleFunc("POST "+routePrefix+"/api/share", s.private(s.handleShare))
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", s.csp)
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

// handleObjects always lists the bucket: several copies of the server can be
// running, and another one may have made the latest change. The browser shows its
// own copy meanwhile, and sends that copy's version so it isn't sent again.
func (s *Server) handleObjects(w http.ResponseWriter, r *http.Request) {
	objects, err := s.index.Snapshot(r.Context(), 0)
	if err != nil {
		httpError(w, http.StatusBadGateway, err.Error())
		return
	}
	data, err := json.Marshal(objects)
	if err != nil {
		httpErrorFrom(w, err)
		return
	}
	version := sha256Hex(data)[:16]
	if r.URL.Query().Get("v") == version {
		writeJSON(w, map[string]any{"version": version, "unchanged": true})
		return
	}
	writeJSON(w, map[string]any{"version": version, "objects": json.RawMessage(data)})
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

// handleStartUpload checks a new file's name and returns signed URLs that let the
// browser send it straight to R2. File contents never pass through this server,
// which matters on hosts that cap request size (Vercel allows 4.5 MB).
func (s *Server) handleStartUpload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key, ContentType, Visibility string
		Size                         int64
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !validKey(body.Key) || strings.HasSuffix(body.Key, "/") || body.Size < 0 {
		httpError(w, http.StatusBadRequest, "invalid file name")
		return
	}
	if err := s.index.Refresh(r.Context(), time.Hour); err != nil {
		httpErrorFrom(w, err)
		return
	}
	if s.index.Exists(body.Key) {
		httpError(w, http.StatusConflict, "a file with that name already exists")
		return
	}
	contentType := body.ContentType
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = mime.TypeByExtension(strings.ToLower(path.Ext(body.Key)))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	// A request that doesn't say is stored privately.
	private := body.Visibility != "public"
	storage := toStorage(body.Key, private)
	now := time.Now()
	if body.Size <= singleUploadMax {
		writeJSON(w, map[string]any{"private": private, "contentType": contentType,
			"url": s.r2.Presign(http.MethodPut, storage, uploadLinkLife, nil, now)})
		return
	}
	partSize := max(int64(minPartSize), (body.Size+maxParts-1)/maxParts)
	partSize = (partSize + 1<<20 - 1) &^ (1<<20 - 1)
	uploadID, err := s.r2.CreateMultipart(r.Context(), storage, contentType)
	if err != nil {
		httpErrorFrom(w, err)
		return
	}
	urls := make([]string, (body.Size+partSize-1)/partSize)
	for i := range urls {
		q := url.Values{"partNumber": {strconv.Itoa(i + 1)}, "uploadId": {uploadID}}
		urls[i] = s.r2.Presign(http.MethodPut, storage, uploadLinkLife, q, now)
	}
	writeJSON(w, map[string]any{"private": private, "contentType": contentType,
		"uploadId": uploadID, "partSize": partSize, "urls": urls})
}

func (s *Server) handleFinishUpload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key      string
		Private  bool
		UploadID string `json:"uploadId"`
		Parts    []Part
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !validKey(body.Key) || strings.HasSuffix(body.Key, "/") {
		httpError(w, http.StatusBadRequest, "invalid file name")
		return
	}
	storage := toStorage(body.Key, body.Private)
	if body.UploadID != "" {
		if err := s.r2.CompleteMultipart(r.Context(), storage, body.UploadID, body.Parts); err != nil {
			httpErrorFrom(w, err)
			return
		}
	}
	obj, err := s.r2.Head(r.Context(), storage)
	if err != nil {
		httpErrorFrom(w, err)
		return
	}
	s.index.Put(obj)
	obj.Key, obj.Private = body.Key, body.Private
	writeJSON(w, obj)
}

// handleAbortUpload discards the parts of a cancelled upload, which R2 would
// otherwise keep (and bill for).
func (s *Server) handleAbortUpload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key      string
		Private  bool
		UploadID string `json:"uploadId"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !validKey(body.Key) || body.UploadID == "" {
		httpError(w, http.StatusBadRequest, "invalid upload")
		return
	}
	if err := s.r2.AbortMultipart(r.Context(), toStorage(body.Key, body.Private), body.UploadID); err != nil {
		httpErrorFrom(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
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
	if err := s.index.Refresh(r.Context(), indexMaxAge); err != nil {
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
	if err := s.index.Refresh(r.Context(), indexMaxAge); err != nil {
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
	if err := s.index.Refresh(r.Context(), indexMaxAge); err != nil {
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
		s.deleteThumb(r.Context(), entries[i].Object)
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

// MARK: - Helpers

// validKey rejects keys that would be awkward or dangerous as paths: empty
// segments, "." and "..", leading slashes and control characters.
func validKey(key string) bool {
	if key == "" || len(key) > 1024 || strings.HasPrefix(key, "/") {
		return false
	}
	if strings.HasPrefix(key+"/", privatePrefix) || strings.HasPrefix(key+"/", driveDataDir) {
		return false // reserved for private files and the drive's own data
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

// Minimal containers have almost no system MIME table, so register the common
// media types here. Previews and stored content types depend on them.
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

func itoa(n int) string { return strconv.Itoa(n) }
