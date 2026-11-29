package services

import (
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
)

// ChallengeClear is one challenge phase a match completed.
type ChallengeClear struct {
	Index uint32
	Phase uint8 // 1-4
	Name  string
	Medal uint16
	Exp   uint64
	Point uint64
	Item  uint32
}

// challengeGain is how much a finished match adds to a challenge's counter.
func challengeGain(ch catalog.Challenge, o MatchOutcome, mode int) uint32 {
	if ch.Mode != 0 && ch.Mode != mode {
		return 0
	}
	if ch.MapIndex != 0 && ch.MapIndex != o.MapIndex {
		return 0
	}
	switch ch.KillType {
	case catalog.ChallengeKills:
		if o.PvE {
			return 0
		}
		return uint32(o.Kills)
	case catalog.ChallengeWins:
		if !o.PvE && o.Result == MatchWin {
			return 1
		}
	case catalog.ChallengeMatches:
		return 1
	case catalog.ChallengeAssists:
		return uint32(o.Assists)
	case catalog.ChallengePvE:
		if o.PvE && o.Result == MatchWin {
			return 1
		}
	case catalog.ChallengeAIKills:
		if o.PvE {
			return uint32(o.AIKills)
		}
	}
	return 0
}

// advanceChallenges adds a match to every challenge counter and pays each
// phase the counters crossed. The medal and quest step are recorded on the
// player; the caller saves.
func (s *PlayerService) advanceChallenges(player *models.Player, o MatchOutcome, mode int, now time.Time, g *Grant) {
	if s.catalog == nil {
		return
	}
	for _, index := range s.catalog.ChallengeOrder {
		ch := s.catalog.Challenges[index]
		gain := challengeGain(ch, o, mode)
		if gain == 0 {
			continue
		}
		state := player.Progress.Challenge(index)
		state.Count += gain
		for int(state.Phase) < catalog.Phases && ch.Count[state.Phase] > 0 && state.Count >= ch.Count[state.Phase] {
			phase := state.Phase
			state.Phase++
			clear := ChallengeClear{
				Index: index,
				Phase: state.Phase,
				Name:  ch.Names[phase],
				Medal: ch.RewardMedal[phase],
				Exp:   ch.RewardExp[phase],
				Point: ch.RewardPoint[phase],
				Item:  ch.RewardItem[phase],
			}
			player.Point += clear.Point
			g.Point += clear.Point
			if clear.Exp > 0 {
				s.applyExp(player, clear.Exp, now, g)
			}
			if clear.Item != 0 {
				s.grantItem(player, clear.Item, now, g)
			}
			if clear.Medal != 0 {
				player.Progress.AddMedal(clear.Medal)
			}
			player.Progress.SetQuest(index, state.Phase)
			g.Challenges = append(g.Challenges, clear)
		}
	}
}

// ChallengeProgress is one challenge as a player sees it.
type ChallengeProgress struct {
	Challenge catalog.Challenge
	State     models.ChallengeState
}

// Challenges lists every challenge with the player's progress, in table order.
func (s *PlayerService) Challenges(player models.Player) []ChallengeProgress {
	if s.catalog == nil {
		return nil
	}
	out := make([]ChallengeProgress, 0, len(s.catalog.ChallengeOrder))
	for _, index := range s.catalog.ChallengeOrder {
		out = append(out, ChallengeProgress{Challenge: s.catalog.Challenges[index], State: player.Progress.ChallengeOf(index)})
	}
	return out
}
