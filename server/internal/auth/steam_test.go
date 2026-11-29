package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go-service-template/pkg/clock"
	"go-service-template/pkg/logger"
)

func TestSteamTicketCheck(t *testing.T) {
	var gotKey, gotApp string
	answer := `{"response":{"params":{"result":"OK","steamid":"765","ownersteamid":"765","vacbanned":false,"publisherbanned":false}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey, gotApp = r.URL.Query().Get("key"), r.URL.Query().Get("appid")
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	s := NewSteam(logger.New("t", clock.Mock{}, true), "secret", FearOnlineAppID)
	s.api = srv.URL

	if r, err := s.Authenticate("765", "abcd"); err != nil || !r.OK {
		t.Fatalf("valid ticket refused: %+v %v", r, err)
	}
	if gotKey != "secret" || gotApp != "223650" {
		t.Errorf("sent key=%q appid=%q", gotKey, gotApp)
	}
	if r, _ := s.Authenticate("999", "abcd"); r.OK {
		t.Error("a ticket for 765 logged in 999")
	}
	if r, _ := s.Authenticate("765", "not hex"); r.OK {
		t.Error("a non-hex ticket was sent to Steam")
	}
	answer = `{"response":{"error":{"errorcode":101,"errordesc":"Invalid ticket"}}}`
	if r, err := s.Authenticate("765", "abcd"); err != nil || r.OK {
		t.Errorf("a refused ticket logged in: %+v %v", r, err)
	}
}

func TestLoginCodesExpire(t *testing.T) {
	codes := NewLoginCodes(time.Minute, true)
	now := time.Now()
	codes.now = func() time.Time { return now }
	code, err := codes.Issue("765")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if codes.Known(code) || codes.Redeem(code, "765") == nil {
		t.Error("an expired code still works")
	}
	if NewLoginCodes(time.Minute, false).Redeem("anything", "765") != nil {
		t.Error("LOGIN_SECURITY=off still checks codes")
	}
}

func TestSteamTicketCheckRetries(t *testing.T) {
	ok := `{"response":{"params":{"result":"OK","steamid":"765","ownersteamid":"765"}}}`
	var calls int
	var fail func(n int, w http.ResponseWriter) bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if fail(calls, w) {
			return
		}
		_, _ = w.Write([]byte(ok))
	}))
	defer srv.Close()
	s := NewSteam(logger.New("t", clock.Mock{}, true), "secret", FearOnlineAppID)
	s.api, s.pause = srv.URL, time.Millisecond
	s.client.Timeout = 200 * time.Millisecond

	cases := []struct {
		name  string
		fail  func(n int, w http.ResponseWriter) bool
		ok    bool
		calls int
	}{
		{"one 502 then OK", func(n int, w http.ResponseWriter) bool {
			if n == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return true
			}
			return false
		}, true, 2},
		{"one hang then OK", func(n int, w http.ResponseWriter) bool {
			if n == 1 {
				time.Sleep(400 * time.Millisecond)
				return true
			}
			return false
		}, true, 2},
		{"always 503", func(n int, w http.ResponseWriter) bool { w.WriteHeader(http.StatusServiceUnavailable); return true }, false, steamAuthAttempts},
		{"bad key is not retried", func(n int, w http.ResponseWriter) bool { w.WriteHeader(http.StatusForbidden); return true }, false, 1},
	}
	for _, c := range cases {
		calls, fail = 0, c.fail
		r, err := s.Authenticate("765", "abcd")
		if r.OK != c.ok || calls != c.calls {
			t.Errorf("%s: ok=%v err=%v after %d calls, want ok=%v after %d", c.name, r.OK, err, calls, c.ok, c.calls)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the error shows the key: %v", c.name, err)
		}
	}
}
