package models

import (
	"testing"
	"time"
)

func TestActiveBan(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		player  Player
		active  bool
		expired bool
	}{
		{"not banned", Player{}, false, false},
		{"permanent", Player{Banned: true, BanInfo: &Ban{Reason: "cheating"}}, true, false},
		{"timed, running", Player{Banned: true, BanInfo: &Ban{Until: now.Add(time.Hour)}}, true, false},
		{"timed, over", Player{Banned: true, BanInfo: &Ban{Until: now.Add(-time.Second)}}, false, true},
		{"banned before reasons existed", Player{Banned: true}, true, false},
	}
	for _, tc := range cases {
		if _, active := tc.player.ActiveBan(now); active != tc.active {
			t.Errorf("%s: active %t", tc.name, active)
		}
		if expired := tc.player.BanExpired(now); expired != tc.expired {
			t.Errorf("%s: expired %t", tc.name, expired)
		}
	}
	if got := (Ban{Reason: "bullying"}).Describe(); got != "permanently: bullying" {
		t.Errorf("describe %q", got)
	}
}
