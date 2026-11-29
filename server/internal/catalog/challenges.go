package catalog

import "sort"

// Challenge is a row of Challenges.csv. The stock Steam client reads
// ./CSV/Challenges.csv as plain text (it is not one of the archived [a-r]3
// tables) and the file was never shipped, so this server authors it: the same
// file goes into the client's FEAR_Online/CSV folder so the profile's
// challenge tab lists the same rows the server pays for.
//
// Each challenge has four phases. Phase n is reached when the counter hits
// Count[n-1]; it pays RewardExp/RewardPoint/RewardItem and awards RewardMedal.
//
// KillType is what the counter counts. The client only displays it, so the
// meaning is this server's:
//
//	1 player kills   2 wins   3 matches finished   4 assists
//	5 PvE clears     6 AI kills in PvE
//
// Mode (MapInfo.csv MapMode) and MapIndex narrow the counter to one mode or
// map; 0 means any.
type Challenge struct {
	Index       uint32
	KillType    int
	Mode        int
	MapIndex    uint32
	Names       [4]string
	Description string
	Count       [4]uint32
	RewardExp   [4]uint64
	RewardPoint [4]uint64
	RewardItem  [4]uint32
	RewardMedal [4]uint16
}

const (
	ChallengeKills   = 1
	ChallengeWins    = 2
	ChallengeMatches = 3
	ChallengeAssists = 4
	ChallengePvE     = 5
	ChallengeAIKills = 6
)

// Phases is how many phases a challenge has.
const Phases = 4

func loadChallenges(c *Catalog) error {
	c.Challenges = make(map[uint32]Challenge)
	err := each("data/Challenges.csv", func(r record) {
		ch := Challenge{
			Index:       r.u32("ChallengesIndex"),
			KillType:    r.int("KillType"),
			Mode:        r.int("Mode"),
			MapIndex:    r.u32("MapIndex"),
			Description: r.str("ChallengesDes"),
		}
		for i := 0; i < Phases; i++ {
			n := string(rune('1' + i))
			ch.Names[i] = r.str("ChallengesName" + n)
			ch.Count[i] = r.u32("Count" + n)
			ch.RewardExp[i] = r.u64("RewardEXP" + n)
			ch.RewardPoint[i] = r.u64("RewardPoint" + n)
			ch.RewardItem[i] = r.u32("RewardItemIndex" + n)
			ch.RewardMedal[i] = uint16(r.u32("RewardMedal" + n))
		}
		if ch.Index != 0 {
			c.Challenges[ch.Index] = ch
		}
	})
	if err != nil {
		return err
	}
	c.ChallengeOrder = make([]uint32, 0, len(c.Challenges))
	for index := range c.Challenges {
		c.ChallengeOrder = append(c.ChallengeOrder, index)
	}
	sort.Slice(c.ChallengeOrder, func(i, j int) bool { return c.ChallengeOrder[i] < c.ChallengeOrder[j] })
	return nil
}

// MedalChallenge finds the challenge and phase (1-4) that award a medal.
func (c *Catalog) MedalChallenge(medal uint16) (Challenge, int, bool) {
	for _, index := range c.ChallengeOrder {
		ch := c.Challenges[index]
		for i, m := range ch.RewardMedal {
			if m == medal && m != 0 {
				return ch, i + 1, true
			}
		}
	}
	return Challenge{}, 0, false
}

// loadAiPoints reads PveAiInfo.csv: how much contribution killing each PvE
// enemy type is worth.
func loadAiPoints(c *Catalog) error {
	c.AiPoints = make(map[uint32]uint32)
	return each("data/PveAiInfo.csv", func(r record) {
		if index := r.u32("AiIndex"); index != 0 {
			c.AiPoints[index] = r.u32("AiKillConPoint")
		}
	})
}

// AiKillPoint is the contribution for killing AI type index. Death reports do
// not always say which enemy died, so an unknown type pays the table's most
// common value.
func (c *Catalog) AiKillPoint(index uint32) uint32 {
	if p, ok := c.AiPoints[index]; ok && p > 0 {
		return p
	}
	counts := map[uint32]int{}
	best, bestN := uint32(10), 0
	for _, p := range c.AiPoints {
		counts[p]++
		if counts[p] > bestN || (counts[p] == bestN && p < best) {
			best, bestN = p, counts[p]
		}
	}
	return best
}
