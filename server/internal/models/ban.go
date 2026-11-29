package models

import (
	"fmt"
	"time"
)

// Ban is why and until when an account may not log in. A zero Until is
// permanent.
type Ban struct {
	Reason string    `bson:"reason" json:"reason"`
	By     string    `bson:"by" json:"by"`
	At     time.Time `bson:"at" json:"at"`
	Until  time.Time `bson:"until,omitempty" json:"until,omitempty"`
}

func (b Ban) Permanent() bool { return b.Until.IsZero() }

// Describe is the ban in one line, for chat and the player records.
func (b Ban) Describe() string {
	length := "permanently"
	if !b.Permanent() {
		length = "until " + b.Until.Local().Format("2006-01-02 15:04")
	}
	if b.Reason == "" {
		return length
	}
	return fmt.Sprintf("%s: %s", length, b.Reason)
}

// ActiveBan is the ban in force at now, if any. Accounts banned before bans
// had details (Banned set, no record) count as permanent.
func (p Player) ActiveBan(now time.Time) (Ban, bool) {
	if p.BanInfo != nil {
		if p.BanInfo.Permanent() || now.Before(p.BanInfo.Until) {
			return *p.BanInfo, true
		}
		return Ban{}, false
	}
	if p.Banned {
		return Ban{Reason: "banned before ban reasons were recorded"}, true
	}
	return Ban{}, false
}

// BanExpired reports a timed ban whose end has passed and should be cleared.
func (p Player) BanExpired(now time.Time) bool {
	return p.BanInfo != nil && !p.BanInfo.Permanent() && !now.Before(p.BanInfo.Until)
}
