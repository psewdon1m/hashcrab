package control

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hashcrab/hashcrab/internal/audit"
	"golang.org/x/crypto/bcrypt"
)

type User struct {
	Username string
	Role     string
	Hash     []byte
}

type Principal struct {
	Username string
	Role     string
	CSRF     string
	Expires  time.Time
}

type sessionPayload struct {
	Username string `json:"sub"`
	Role     string `json:"role"`
	CSRF     string `json:"csrf"`
	Expires  int64  `json:"exp"`
}

type attemptState struct {
	Count int
	Since time.Time
}

type Auth struct {
	db        *sql.DB
	key       []byte
	ttl       time.Duration
	secure    bool
	users     map[string]User
	dummyHash []byte
	mu        sync.Mutex
	attempts  map[string]attemptState
	now       func() time.Time
}

type contextKey string

const principalKey contextKey = "principal"

func NewAuth(db *sql.DB, key []byte, ttl time.Duration, secure bool, users []User) (*Auth, error) {
	if len(key) < 32 {
		return nil, errors.New("session key must be at least 32 bytes")
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	a := &Auth{db: db, key: append([]byte(nil), key...), ttl: ttl, secure: secure, users: map[string]User{}, attempts: map[string]attemptState{}, now: time.Now}
	for _, user := range users {
		if user.Username == "" || len(user.Hash) == 0 {
			return nil, errors.New("username and password hash are required")
		}
		if user.Role != "Owner" && user.Role != "ReadOnly" {
			return nil, errors.New("unsupported role")
		}
		a.users[strings.ToLower(user.Username)] = user
	}
	a.dummyHash, _ = bcrypt.GenerateFromPassword([]byte("invalid-password-for-timing"), bcrypt.MinCost)
	return a, nil
}

func (a *Auth) Authenticate(ctx context.Context, username, password, remoteAddr string) (Principal, error) {
	ip := remoteIP(remoteAddr)
	if !a.allowAttempt(ip) {
		return Principal{}, errors.New("too many login attempts")
	}
	user, ok := a.users[strings.ToLower(strings.TrimSpace(username))]
	hash := a.dummyHash
	if ok {
		hash = user.Hash
	}
	err := bcrypt.CompareHashAndPassword(hash, []byte(password))
	if err != nil || !ok {
		a.noteFailure(ip)
		if a.db != nil {
			_ = audit.Record(ctx, a.db, audit.Event{Severity: "WARNING", Outcome: "denied", Action: "login", ActorType: "operator", ActorID: strings.TrimSpace(username), TargetType: "control_plane", TargetID: "dashboard", Summary: "Authentication denied"})
		}
		return Principal{}, errors.New("invalid credentials")
	}
	a.clearAttempts(ip)
	csrfBytes := make([]byte, 24)
	if _, err := rand.Read(csrfBytes); err != nil {
		return Principal{}, err
	}
	p := Principal{Username: user.Username, Role: user.Role, CSRF: hex.EncodeToString(csrfBytes), Expires: a.now().UTC().Add(a.ttl)}
	if a.db != nil {
		_ = audit.Record(ctx, a.db, audit.Event{Action: "login", ActorType: "operator", ActorID: user.Username, TargetType: "control_plane", TargetID: "dashboard", Summary: "Authentication succeeded", Context: map[string]any{"role": user.Role}})
	}
	return p, nil
}

func (a *Auth) SetSession(w http.ResponseWriter, p Principal) error {
	payload := sessionPayload{Username: p.Username, Role: p.Role, CSRF: p.CSRF, Expires: p.Expires.Unix()}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	encoded := base64.RawURLEncoding.EncodeToString(body)
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(encoded))
	value := encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	http.SetCookie(w, &http.Cookie{Name: "hashcrab_session", Value: value, Path: "/", Expires: p.Expires, MaxAge: int(a.ttl.Seconds()), HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode})
	return nil
}

func (a *Auth) ClearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: "hashcrab_session", Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(1, 0), HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode})
}

func (a *Auth) Principal(r *http.Request) (Principal, error) {
	cookie, err := r.Cookie("hashcrab_session")
	if err != nil {
		return Principal{}, err
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 2 {
		return Principal{}, errors.New("invalid session")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Principal{}, errors.New("invalid session")
	}
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(parts[0]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return Principal{}, errors.New("invalid session")
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Principal{}, errors.New("invalid session")
	}
	var payload sessionPayload
	if err = json.Unmarshal(body, &payload); err != nil {
		return Principal{}, errors.New("invalid session")
	}
	expires := time.Unix(payload.Expires, 0).UTC()
	if !expires.After(a.now().UTC()) {
		return Principal{}, errors.New("session expired")
	}
	user, ok := a.users[strings.ToLower(payload.Username)]
	if !ok || user.Role != payload.Role {
		return Principal{}, errors.New("session user unavailable")
	}
	return Principal{Username: user.Username, Role: user.Role, CSRF: payload.CSRF, Expires: expires}, nil
}

func (a *Auth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Principal(r)
		if err != nil {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSONError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required")
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, p)))
	})
}

func principalFrom(ctx context.Context) Principal {
	p, _ := ctx.Value(principalKey).(Principal)
	return p
}

func (a *Auth) allowAttempt(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.attempts[ip]
	now := a.now()
	if state.Since.IsZero() || now.Sub(state.Since) > 5*time.Minute {
		return true
	}
	return state.Count < 5
}
func (a *Auth) noteFailure(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.attempts[ip]
	now := a.now()
	if state.Since.IsZero() || now.Sub(state.Since) > 5*time.Minute {
		state = attemptState{Since: now}
	}
	state.Count++
	a.attempts[ip] = state
}
func (a *Auth) clearAttempts(ip string) { a.mu.Lock(); defer a.mu.Unlock(); delete(a.attempts, ip) }
func remoteIP(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		return host
	}
	return addr
}
