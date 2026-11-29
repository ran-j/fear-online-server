package services

import (
	"time"

	"go-service-template/internal/models"
)

// Match boosters. FunctionItem.csv gives some items a percentage bonus to
// match pay (FunctionType: 1 PointUp, 2 ExpUp, 5 HeadshotExpUp, 6 DoubleUp =
// both exp and point). Two kinds of item carry them:
//
//   - shop boosters (GameItem HighGroup 4, e.g. "EXP Up 30_Period_24"): they
//     work while owned and not expired;
//   - gear (HighGroup 3: helmets, goggles, ...): it works while worn on the
//     character the player uses in the match.
//
// Bonuses of the same kind add up. The results screen shows which kinds were
// active (Game::UserResult flags, see Boost).
const (
	functionPointUp       = 1
	functionExpUp         = 2
	functionHeadshotExpUp = 5
	functionDoubleUp      = 6

	itemGroupGear    = 3
	itemGroupBooster = 4

	// maxBoostPercent caps each kind, whatever a player stacks.
	maxBoostPercent = 300
)

// Boost is the percentage bonus a player's items add to one match's pay.
type Boost struct {
	Exp         uint32
	Point       uint32
	HeadshotExp uint32
}

// MatchBoost adds up the boosters active for player in a match where they
// wear the character with serial character (0: none counted from gear).
func (s *PlayerService) MatchBoost(player models.Player, character uint16, now time.Time) Boost {
	worn := map[uint16]bool{}
	for _, a := range player.Attachments {
		if character != 0 && a.ParentSerial == character && a.Slot >= models.SlotWearFirst && a.Slot <= models.SlotWearLast {
			worn[a.ChildSerial] = true
		}
	}
	var b Boost
	for _, item := range player.Inventory {
		def, ok := s.catalog.Items[item.ItemIndex]
		if !ok || def.FunctionIndex == 0 || item.IsExpired(now) {
			continue
		}
		switch def.HighGroup {
		case itemGroupBooster:
		case itemGroupGear:
			if !worn[item.Serial] {
				continue
			}
			if def.UseType == useTypeDurability && def.Durability > 0 && item.Value == 0 {
				continue // worn out
			}
		default:
			continue
		}
		fn, ok := s.catalog.Functions[uint32(def.FunctionIndex)]
		if !ok || fn.Value <= 0 {
			continue
		}
		v := uint32(fn.Value)
		switch fn.FunctionType {
		case functionPointUp:
			b.Point += v
		case functionExpUp:
			b.Exp += v
		case functionHeadshotExpUp:
			b.HeadshotExp += v
		case functionDoubleUp:
			b.Exp += v
			b.Point += v
		}
	}
	for _, p := range []*uint32{&b.Exp, &b.Point, &b.HeadshotExp} {
		if *p > maxBoostPercent {
			*p = maxBoostPercent
		}
	}
	return b
}

// apply adds the boost to a match's base pay. Headshot boosts pay a share of
// the per-kill exp for every headshot kill.
func (b Boost) apply(exp, point uint64, headshots uint16) (uint64, uint64) {
	exp += exp * uint64(b.Exp) / 100
	point += point * uint64(b.Point) / 100
	if b.HeadshotExp > 0 {
		hs := uint64(headshots)
		if hs > MatchMaxKillPay {
			hs = MatchMaxKillPay
		}
		exp += hs * MatchExpPerKill * uint64(b.HeadshotExp) / 100
	}
	return exp, point
}
