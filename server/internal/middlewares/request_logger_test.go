package middlewares

import (
	"strings"
	"testing"
)

func TestRedactURL(t *testing.T) {
	got := redactURL("/dialog/oauth/authorize?steam_id=765&steam_session_ticket=DEADBEEF&state=xyz")
	if strings.Contains(got, "DEADBEEF") || !strings.Contains(got, "steam_id=765") {
		t.Errorf("redacted %q", got)
	}
	if got := redactURL("/code2token.php?state=xyz&code=abc123"); strings.Contains(got, "abc123") {
		t.Errorf("code leaked: %q", got)
	}
	if got := redactURL("/fogame/notice"); got != "/fogame/notice" {
		t.Errorf("plain path changed: %q", got)
	}
}
