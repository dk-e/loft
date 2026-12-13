package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// R2 is a small S3 (SigV4) client covering what the drive needs: list, get, put
// (single and multipart), copy, delete and presigned URLs. It talks to Cloudflare
// R2 but works against any S3-compatible endpoint.
type R2 struct {
	endpoint  *url.URL // scheme and host only
	bucket    string
	accessKey string
	secretKey string
	region    string
	client    *http.Client
}

// Object is one stored file. JSON names are short because the whole bucket
// listing goes to the browser in one response.
type Object struct {
	Key      string `json:"k"`
	Size     int64  `json:"s"`
	Modified int64  `json:"m"` // Unix milliseconds
	Private  bool   `json:"p,omitempty"`
}

type S3Error struct {
	Status  int
	Code    string
	Message string
}

func (e *S3Error) Error() string {
	msg := e.Message
	if msg == "" {
		msg = e.Code
	}
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	return fmt.Sprintf("R2 %d: %s", e.Status, msg)
}

func IsNotFound(err error) bool {
	var s3 *S3Error
	return errors.As(err, &s3) && s3.Status == http.StatusNotFound
}

const (
	unsignedPayload = "UNSIGNED-PAYLOAD"
	emptySHA256     = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	// Files above this go up in parts. R2 wants every part but the last to be the same size.
	multipartThreshold = 64 << 20
	partSize           = 16 << 20
)

func NewR2(endpoint, bucket, accessKey, secretKey string) (*R2, error) {
	u, err := url.Parse(strings.TrimRight(endpoint, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid R2 endpoint %q", endpoint)
	}
	return &R2{
		endpoint:  &url.URL{Scheme: u.Scheme, Host: u.Host},
		bucket:    bucket,
		accessKey: accessKey,
		secretKey: secretKey,
		region:    "auto",
		client:    &http.Client{Timeout: 0}, // uploads and zips can run long; requests carry contexts
	}, nil
}

// MARK: - Operations

// List returns every object in the bucket.
func (c *R2) List(ctx context.Context) ([]Object, error) {
	var out []Object
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "max-keys": {"1000"}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := c.do(ctx, http.MethodGet, "", q, nil, nil, emptySHA256)
		if err != nil {
			return nil, err
		}
		var page struct {
			Contents []struct {
				Key          string
				Size         int64
				LastModified time.Time
			}
			IsTruncated           bool
			NextContinuationToken string
		}
		err = xml.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("reading bucket listing: %w", err)
		}
		for _, o := range page.Contents {
			out = append(out, Object{Key: o.Key, Size: o.Size, Modified: o.LastModified.UnixMilli()})
		}
		if !page.IsTruncated || page.NextContinuationToken == "" {
			return out, nil
		}
		token = page.NextContinuationToken
	}
}

// Get fetches an object. rangeHeader may be empty. The caller closes the body.
func (c *R2) Get(ctx context.Context, key, rangeHeader string) (*http.Response, error) {
	h := http.Header{}
	if rangeHeader != "" {
		h.Set("Range", rangeHeader)
	}
	return c.do(ctx, http.MethodGet, key, nil, h, nil, emptySHA256)
}

// Put streams size bytes from body into key, in parts when the file is large.
func (c *R2) Put(ctx context.Context, key, contentType string, body io.Reader, size int64) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if size > multipartThreshold {
		return c.putMultipart(ctx, key, contentType, body)
	}
	h := http.Header{"Content-Type": {contentType}}
	resp, err := c.do(ctx, http.MethodPut, key, nil, h, &sizedReader{body, size}, unsignedPayload)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c *R2) putMultipart(ctx context.Context, key, contentType string, body io.Reader) (err error) {
	resp, err := c.do(ctx, http.MethodPost, key, url.Values{"uploads": {""}},
		http.Header{"Content-Type": {contentType}}, nil, emptySHA256)
	if err != nil {
		return err
	}
	var started struct{ UploadId string }
	err = xml.NewDecoder(resp.Body).Decode(&started)
	resp.Body.Close()
	if err != nil || started.UploadId == "" {
		return fmt.Errorf("starting multipart upload: %v", err)
	}
	uploadID := started.UploadId
	defer func() {
		if err != nil {
			// Don't leave half an upload (and its storage bill) behind.
			if r, abortErr := c.do(context.Background(), http.MethodDelete, key,
				url.Values{"uploadId": {uploadID}}, nil, nil, emptySHA256); abortErr == nil {
				r.Body.Close()
			}
		}
	}()

	type part struct {
		PartNumber int
		ETag       string
	}
	var parts []part
	buf := make([]byte, partSize)
	for n := 1; ; n++ {
		read, readErr := io.ReadFull(body, buf)
		if read == 0 && n > 1 {
			break
		}
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return readErr
		}
		q := url.Values{"partNumber": {strconv.Itoa(n)}, "uploadId": {uploadID}}
		r, err := c.do(ctx, http.MethodPut, key, q, nil, bytes.NewReader(buf[:read]), unsignedPayload)
		if err != nil {
			return fmt.Errorf("uploading part %d: %w", n, err)
		}
		r.Body.Close()
		parts = append(parts, part{n, r.Header.Get("ETag")})
		if readErr != nil { // short read: that was the last part
			break
		}
	}

	var doc bytes.Buffer
	doc.WriteString("<CompleteMultipartUpload>")
	for _, p := range parts {
		fmt.Fprintf(&doc, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", p.PartNumber, xmlEscape(p.ETag))
	}
	doc.WriteString("</CompleteMultipartUpload>")
	r, err := c.do(ctx, http.MethodPost, key, url.Values{"uploadId": {uploadID}},
		http.Header{"Content-Type": {"application/xml"}}, bytes.NewReader(doc.Bytes()), sha256Hex(doc.Bytes()))
	if err != nil {
		return err
	}
	return checkEmbeddedError(r)
}

// Copy duplicates src to dst inside the bucket.
func (c *R2) Copy(ctx context.Context, src, dst string) error {
	h := http.Header{"X-Amz-Copy-Source": {c.path(src)}}
	resp, err := c.do(ctx, http.MethodPut, dst, nil, h, nil, emptySHA256)
	if err != nil {
		return err
	}
	return checkEmbeddedError(resp)
}

func (c *R2) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, http.MethodDelete, key, nil, nil, nil, emptySHA256)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Presign returns a URL that allows method on key until it expires, without credentials.
func (c *R2) Presign(method, key string, expires time.Duration, extra url.Values, now time.Time) string {
	return presignURL(c.endpoint.Scheme, c.endpoint.Host, c.path(key), method, c.region,
		c.accessKey, c.secretKey, expires, extra, now)
}

// MARK: - Signing

func (c *R2) path(key string) string {
	p := "/" + uriEncode(c.bucket)
	if key != "" {
		segments := strings.Split(key, "/")
		for i, s := range segments {
			segments[i] = uriEncode(s)
		}
		p += "/" + strings.Join(segments, "/")
	}
	return p
}

func (c *R2) do(ctx context.Context, method, key string, query url.Values, header http.Header,
	body io.Reader, payloadHash string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint.String(), body)
	if err != nil {
		return nil, err
	}
	req.URL.Path = "/" + c.bucket
	if key != "" {
		req.URL.Path += "/" + key
	}
	req.URL.RawPath = c.path(key)
	req.URL.RawQuery = canonicalQuery(query)
	for name, values := range header {
		req.Header[name] = values
	}
	switch b := body.(type) {
	case *sizedReader:
		req.ContentLength = b.size
		if b.size == 0 {
			req.Body = http.NoBody
		}
	case nil:
		if method == http.MethodPut || method == http.MethodPost {
			req.ContentLength = 0
			req.Body = http.NoBody
		}
	}
	signRequest(req, payloadHash, c.region, c.accessKey, c.secretKey, time.Now())

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, parseS3Error(resp.StatusCode, data)
	}
	return resp, nil
}

func signRequest(req *http.Request, payloadHash, region, accessKey, secretKey string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	day := amzDate[:8]
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	values := map[string]string{"host": req.URL.Host}
	for name, v := range req.Header {
		lower := strings.ToLower(name)
		if lower == "content-type" || lower == "content-md5" || lower == "range" || strings.HasPrefix(lower, "x-amz-") {
			values[lower] = strings.TrimSpace(strings.Join(v, ","))
		}
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name + ":" + values[name] + "\n")
	}
	signedHeaders := strings.Join(names, ";")

	canonicalRequest := strings.Join([]string{req.Method, req.URL.EscapedPath(), req.URL.RawQuery,
		canonicalHeaders.String(), signedHeaders, payloadHash}, "\n")
	scope := day + "/" + region + "/s3/aws4_request"
	signature := sign(secretKey, day, region, "AWS4-HMAC-SHA256\n"+amzDate+"\n"+scope+"\n"+sha256Hex([]byte(canonicalRequest)))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+accessKey+"/"+scope+
		", SignedHeaders="+signedHeaders+", Signature="+signature)
}

func presignURL(scheme, host, path, method, region, accessKey, secretKey string,
	expires time.Duration, extra url.Values, now time.Time) string {
	amzDate := now.UTC().Format("20060102T150405Z")
	day := amzDate[:8]
	scope := day + "/" + region + "/s3/aws4_request"
	q := url.Values{}
	for k, v := range extra {
		q[k] = v
	}
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", accessKey+"/"+scope)
	q.Set("X-Amz-Date", amzDate)
	q.Set("X-Amz-Expires", strconv.Itoa(int(expires.Seconds())))
	q.Set("X-Amz-SignedHeaders", "host")
	query := canonicalQuery(q)

	canonicalRequest := strings.Join([]string{method, path, query, "host:" + host + "\n", "host", unsignedPayload}, "\n")
	signature := sign(secretKey, day, region, "AWS4-HMAC-SHA256\n"+amzDate+"\n"+scope+"\n"+sha256Hex([]byte(canonicalRequest)))
	return scheme + "://" + host + path + "?" + query + "&X-Amz-Signature=" + signature
}

func sign(secretKey, day, region, stringToSign string) string {
	key := []byte("AWS4" + secretKey)
	for _, part := range []string{day, region, "s3", "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	return hex.EncodeToString(hmacSHA256(key, stringToSign))
}

func canonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	pairs := make([]string, 0, len(q))
	for k, vs := range q {
		for _, v := range vs {
			pairs = append(pairs, uriEncode(k)+"="+uriEncode(v))
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}

// uriEncode percent-encodes everything except RFC 3986 unreserved characters, as SigV4 requires.
func uriEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func parseS3Error(status int, body []byte) error {
	var e struct {
		Code    string
		Message string
	}
	_ = xml.Unmarshal(body, &e)
	return &S3Error{Status: status, Code: e.Code, Message: e.Message}
}

// Copy and CompleteMultipartUpload can fail after a 200 response, with an <Error> body.
func checkEmbeddedError(resp *http.Response) error {
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if bytes.Contains(data, []byte("<Error>")) {
		return parseS3Error(http.StatusInternalServerError, data)
	}
	return nil
}

// sizedReader carries a known length so the request is sent with Content-Length
// rather than chunked, which S3 PUT requires.
type sizedReader struct {
	io.Reader
	size int64
}
