package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

// LoginCodes ties a game login to the launcher login that came before it.
//
// The launcher signs in over HTTP (Steam ID + Steam session ticket) and is
// handed an OAuth "code"; the launcher passes that code to the game, which
// sends it back in RequestAeriaAutentication (0x7534) next to the Steam ID.
// Each code is random, belongs to one Steam ID, works once and expires, so a
// client cannot log in as a Steam ID it never proved at the launcher step.
type LoginCodes struct {
	mu      sync.Mutex
	codes   map[string]issuedCode
	ttl     time.Duration
	enforce bool
	now     func() time.Time
}

type issuedCode struct {
	steamID string
	expires time.Time
}

var (
	ErrUnknownCode  = errors.New("login code unknown, used or expired")
	ErrCodeMismatch = errors.New("login code belongs to another Steam ID")
)

// NewLoginCodes keeps codes for ttl. With enforce false every code is
// accepted (local testing only).
func NewLoginCodes(ttl time.Duration, enforce bool) *LoginCodes {
	return &LoginCodes{codes: map[string]issuedCode{}, ttl: ttl, enforce: enforce, now: time.Now}
}

func (l *LoginCodes) Enforced() bool { return l != nil && l.enforce }

// Issue makes a fresh code for steamID: 64 hex characters, the same shape as
// the launcher's original code.
func (l *LoginCodes) Issue(steamID string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	code := hex.EncodeToString(raw)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	l.codes[code] = issuedCode{steamID: steamID, expires: l.now().Add(l.ttl)}
	return code, nil
}

// Known reports whether code was issued and is still valid (the launcher's
// own pages call this; they do not use it up).
func (l *LoginCodes) Known(code string) bool {
	if !l.Enforced() {
		return code != ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	issued, ok := l.codes[code]
	return ok && l.now().Before(issued.expires)
}

// Redeem uses code up for a game login as steamID.
func (l *LoginCodes) Redeem(code, steamID string) error {
	if !l.Enforced() {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	issued, ok := l.codes[code]
	if !ok || !l.now().Before(issued.expires) {
		return ErrUnknownCode
	}
	if issued.steamID != steamID {
		return ErrCodeMismatch
	}
	delete(l.codes, code)
	return nil
}

func (l *LoginCodes) sweep() {
	now := l.now()
	for code, issued := range l.codes {
		if !now.Before(issued.expires) {
			delete(l.codes, code)
		}
	}
}
