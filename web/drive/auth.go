package drive

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie   = "loft_session"
	sessionLifetime = 30 * 24 * time.Hour
)

// Auth is a single shared password with signed session cookies. The signing key is
// derived from the password and the R2 secret, so sessions survive restarts and
// changing the password signs everyone out.
type Auth struct {
	password string
	key      []byte

	mu       sync.Mutex
	failures []time.Time
}

func NewAuth(password, secret string) *Auth {
	return &Auth{password: password, key: hmacSHA256([]byte(secret), "loft-session:"+password)}
}

func (a *Auth) Required() bool { return a.password != "" }

func (a *Auth) Valid(r *http.Request) bool {
	if !a.Required() {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	expiry, mac, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	want := hex.EncodeToString(hmacSHA256(a.key, expiry))
	if !hmac.Equal([]byte(mac), []byte(want)) {
		return false
	}
	exp, err := strconv.ParseInt(expiry, 10, 64)
	return err == nil && time.Now().Unix() < exp
}

// CheckPassword compares in constant time and slows down guessing: after
// repeated failures every attempt is refused for a while.
func (a *Auth) CheckPassword(given string) (ok bool, locked bool) {
	a.mu.Lock()
	cutoff := time.Now().Add(-10 * time.Minute)
	kept := a.failures[:0]
	for _, t := range a.failures {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	a.failures = kept
	if len(a.failures) >= 10 {
		a.mu.Unlock()
		return false, true
	}
	a.mu.Unlock()

	g := sha256.Sum256([]byte(given))
	w := sha256.Sum256([]byte(a.password))
	if subtle.ConstantTimeCompare(g[:], w[:]) == 1 {
		return true, false
	}
	a.mu.Lock()
	a.failures = append(a.failures, time.Now())
	a.mu.Unlock()
	time.Sleep(400 * time.Millisecond)
	return false, false
}

func (a *Auth) SetSession(w http.ResponseWriter, r *http.Request) {
	expiry := strconv.FormatInt(time.Now().Add(sessionLifetime).Unix(), 10)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    expiry + "." + hex.EncodeToString(hmacSHA256(a.key, expiry)),
		Path:     "/",
		MaxAge:   int(sessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (a *Auth) ClearSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteStrictMode})
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
