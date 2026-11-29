package catalog

import "sort"

// Mission is a row of Mission.csv. A mission is cleared by doing ActionType
// ActionCount times in the given mode / map / difficulty, and pays up to three
// reward items.
type Mission struct {
	MissionIndex  uint32
	AbleToMode    int
	AbleToSubMode int
	MapInfo       uint32
	DiffType      int
	ActionType    int
	ActionCount   int
	RewardItems   []uint32
}

// Capsule is a row of CapsuleItem.csv: what a capsule costs and which
// CapsuleReward table it draws from.
type Capsule struct {
	CapsuleIndex uint32
	Type         int
	Max          int
	RewardIndex  uint32
	ItemIndex    uint32
	Count        int
	Point        uint64
	Cash         uint64
}

// CapsuleReward is a row of CapsuleReward.csv. Count is the row's weight in the
// draw; Grade 1 is the rarest tier.
type CapsuleReward struct {
	RewardIndex uint32
	Grade       int
	Count       int
	Items       []uint32
	RewardPoint uint64
}

// Attendance is a row of EventAttendance.csv: the reward for the Index-th
// day attended between StartDate and EndDate (yyyymmdd, inclusive).
type Attendance struct {
	Index       int
	StartDate   int
	EndDate     int
	RewardType  int
	RewardItem  uint32
	RewardPoint uint64
	RewardExp   uint64
}

func loadProgression(c *Catalog) error {
	c.Missions = make(map[uint32]Mission)
	c.Capsules = make(map[uint32]Capsule)
	c.CapsuleRewards = make(map[uint32][]CapsuleReward)

	if err := each("data/Mission.csv", func(r record) {
		m := Mission{
			MissionIndex:  r.u32("MissionIndex"),
			AbleToMode:    r.int("AbleToMode"),
			AbleToSubMode: r.int("AbleToSubMode"),
			MapInfo:       r.u32("MapInfo"),
			DiffType:      r.int("DiffType"),
			ActionType:    r.int("ActionType"),
			ActionCount:   r.int("ActionCount"),
		}
		for _, column := range []string{"RewardItemIndex1", "RewardItemIndex2", "RewardItemIndex3"} {
			if item := r.u32(column); item != 0 {
				m.RewardItems = append(m.RewardItems, item)
			}
		}
		if m.MissionIndex != 0 {
			c.Missions[m.MissionIndex] = m
		}
	}); err != nil {
		return err
	}
	if err := each("data/CapsuleItem.csv", func(r record) {
		capsule := Capsule{
			CapsuleIndex: r.u32("CapsuleIndex"),
			Type:         r.int("Type"),
			Max:          r.int("Max"),
			RewardIndex:  r.u32("RewardIndex"),
			ItemIndex:    r.u32("ItemIndex"),
			Count:        r.int("Count"),
			Point:        r.u64("Point"),
			Cash:         r.u64("Cash"),
		}
		c.Capsules[capsule.CapsuleIndex] = capsule
	}); err != nil {
		return err
	}
	if err := each("data/CapsuleReward.csv", func(r record) {
		reward := CapsuleReward{
			RewardIndex: r.u32("RewardIndex"),
			Grade:       r.int("Grade"),
			Count:       r.int("Count"),
			RewardPoint: r.u64("RewardPoint"),
		}
		for _, column := range []string{"RewardItem1", "RewardItem2", "RewardItem3"} {
			if item := r.u32(column); item != 0 {
				reward.Items = append(reward.Items, item)
			}
		}
		c.CapsuleRewards[reward.RewardIndex] = append(c.CapsuleRewards[reward.RewardIndex], reward)
	}); err != nil {
		return err
	}
	if err := each("data/EventAttendance.csv", func(r record) {
		c.Attendance = append(c.Attendance, Attendance{
			Index:       r.int("Index"),
			StartDate:   r.int("StartDate"),
			EndDate:     r.int("EndDate"),
			RewardType:  r.int("RewardType"),
			RewardItem:  r.u32("RewardItem"),
			RewardPoint: r.u64("RewardPoint"),
			RewardExp:   r.u64("RewardExp"),
		})
	}); err != nil {
		return err
	}
	sort.Slice(c.Attendance, func(i, j int) bool { return c.Attendance[i].Index < c.Attendance[j].Index })
	return nil
}

// ClassFor resolves the ClassInfo row a given exp total falls into: the
// highest row whose ExpMin it has reached.
func (c *Catalog) ClassFor(exp uint64) (ClassInfo, bool) {
	best, found := ClassInfo{}, false
	for _, class := range c.Classes {
		if exp >= class.ExpMin && (!found || class.ClassLevel > best.ClassLevel) {
			best, found = class, true
		}
	}
	return best, found
}

// AttendanceDay returns the reward for the n-th attended day (1-based) of the
// event running on date (yyyymmdd). When the server is past every dated event,
// the newest event's table is reused so attendance keeps paying out.
func (c *Catalog) AttendanceDay(date, n int) (Attendance, bool) {
	var current, newest []Attendance
	newestStart := 0
	for _, row := range c.Attendance {
		if row.StartDate <= date && date <= row.EndDate {
			current = append(current, row)
		}
		if row.StartDate > newestStart {
			newestStart, newest = row.StartDate, nil
		}
		if row.StartDate == newestStart {
			newest = append(newest, row)
		}
	}
	table := current
	if len(table) == 0 {
		table = newest
	}
	if len(table) == 0 || n < 1 {
		return Attendance{}, false
	}
	return table[(n-1)%len(table)], true
}
