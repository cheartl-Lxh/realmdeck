package auth

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

const SessionCookieName = "realmdeck_session"

type Session struct {
	Username  string
	Role      string
	ExpiresAt time.Time
}

// Manager holds active in-memory sessions for the single-node RealmDeck server.
type Manager struct {
	mu       sync.Mutex
	ttl      time.Duration
	sessions map[string]Session
}

func NewManager(ttl time.Duration) *Manager {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &Manager{
		ttl:      ttl,
		sessions: make(map[string]Session),
	}
}

func (m *Manager) Create(username, role string) (string, time.Time, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	tok := hex.EncodeToString(buf)
	exp := time.Now().Add(m.ttl)

	m.mu.Lock()
	m.sessions[tok] = Session{Username: username, Role: role, ExpiresAt: exp}
	m.mu.Unlock()
	return tok, exp, nil
}

func (m *Manager) Get(token string) (Session, bool) {
	if token == "" {
		return Session{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[token]
	if !ok {
		return Session{}, false
	}
	if time.Now().After(sess.ExpiresAt) {
		delete(m.sessions, token)
		return Session{}, false
	}
	return sess, true
}

func (m *Manager) Delete(token string) {
	m.mu.Lock()
	delete(m.sessions, token)
	m.mu.Unlock()
}

func (m *Manager) SetCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *Manager) ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *Manager) FromRequest(r *http.Request) (Session, string, bool) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil {
		return Session{}, "", false
	}
	s, ok := m.Get(c.Value)
	return s, c.Value, ok
}
