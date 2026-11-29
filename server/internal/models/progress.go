package models

// Progress is everything a player earns outside the shop: missions, quests,
// medals, attendance and the tutorial.
type Progress struct {
	StartedMissions []uint32     `bson:"started_missions,omitempty" json:"startedMissions,omitempty"`
	ClearedMissions []uint32     `bson:"cleared_missions,omitempty" json:"clearedMissions,omitempty"`
	Quests          []QuestState `bson:"quests,omitempty" json:"quests,omitempty"`
	Medals          []uint16     `bson:"medals,omitempty" json:"medals,omitempty"`

	// Challenges holds the counter and reached phase of every challenge the
	// player has made progress on.
	Challenges []ChallengeState `bson:"challenges,omitempty" json:"challenges,omitempty"`

	// AttendanceDay is the last date (yyyymmdd) attendance was paid, and
	// AttendanceCount how many days have been paid in total.
	AttendanceDay   int    `bson:"attendance_day,omitempty" json:"attendanceDay,omitempty"`
	AttendanceCount uint16 `bson:"attendance_count,omitempty" json:"attendanceCount,omitempty"`

	TutorialStep uint8 `bson:"tutorial_step,omitempty" json:"tutorialStep,omitempty"`
	GuideCleared bool  `bson:"guide_cleared,omitempty" json:"guideCleared,omitempty"`

	// NewCraft / NewPerk are the menu's "NEW" badge flags for the forge and
	// perk pages (Menu.ChangeNewValue -> RequestOpenNew), kept for the next
	// login's NotifyOption.
	NewCraft uint8 `bson:"new_craft,omitempty" json:"newCraft,omitempty"`
	NewPerk  uint8 `bson:"new_perk,omitempty" json:"newPerk,omitempty"`
}

type QuestState struct {
	QuestID uint32 `bson:"quest_id" json:"questId"`
	Step    uint8  `bson:"step" json:"step"`
}

func containsU32(list []uint32, v uint32) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (p Progress) MissionCleared(index uint32) bool { return containsU32(p.ClearedMissions, index) }
func (p Progress) MissionStarted(index uint32) bool { return containsU32(p.StartedMissions, index) }

func (p *Progress) SetQuest(id uint32, step uint8) {
	for i := range p.Quests {
		if p.Quests[i].QuestID == id {
			p.Quests[i].Step = step
			return
		}
	}
	p.Quests = append(p.Quests, QuestState{QuestID: id, Step: step})
}

func (p *Progress) AddMedal(id uint16) bool {
	for _, m := range p.Medals {
		if m == id {
			return false
		}
	}
	p.Medals = append(p.Medals, id)
	return true
}

type ChallengeState struct {
	ID    uint32 `bson:"id" json:"id"`
	Count uint32 `bson:"count" json:"count"`
	Phase uint8  `bson:"phase" json:"phase"`
}

// Challenge returns a pointer to the challenge's state, adding it if new.
func (p *Progress) Challenge(id uint32) *ChallengeState {
	for i := range p.Challenges {
		if p.Challenges[i].ID == id {
			return &p.Challenges[i]
		}
	}
	p.Challenges = append(p.Challenges, ChallengeState{ID: id})
	return &p.Challenges[len(p.Challenges)-1]
}

// ChallengeOf reads a challenge's state without adding it.
func (p Progress) ChallengeOf(id uint32) ChallengeState {
	for _, c := range p.Challenges {
		if c.ID == id {
			return c
		}
	}
	return ChallengeState{ID: id}
}
