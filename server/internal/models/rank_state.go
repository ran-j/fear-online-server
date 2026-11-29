package models

// RankState remembers a ladder position across days so the rank arrow can
// show the change since the start of the day: Base is the position the day
// began with (the last one seen the day before), Last the latest seen.
type RankState struct {
	Day  int    `bson:"day,omitempty" json:"day,omitempty"`
	Base uint32 `bson:"base,omitempty" json:"base,omitempty"`
	Last uint32 `bson:"last,omitempty" json:"last,omitempty"`
}

// Observe records rank on day (yyyymmdd) and returns the change since the
// day began (positive = climbed, so a smaller rank number) and whether the
// state changed and needs saving.
func (r *RankState) Observe(rank uint32, day int) (change int32, changed bool) {
	if rank == 0 {
		return 0, false
	}
	if r.Day != day {
		base := r.Last
		if base == 0 {
			base = rank
		}
		r.Day, r.Base, changed = day, base, true
	}
	if r.Last != rank {
		r.Last, changed = rank, true
	}
	return int32(r.Base) - int32(rank), changed
}
