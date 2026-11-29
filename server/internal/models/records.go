package models

type Records struct {
	PvP PvPRecord `bson:"pvp" json:"pvp"`
	PvE PvERecord `bson:"pve" json:"pve"`
	Hit HitRecord `bson:"hit" json:"hit"`
	// Maps holds the per-map records, kept since 2026-11-19; history from
	// before then only exists in the PvP and PvE totals.
	Maps []MapRecord `bson:"maps,omitempty" json:"maps,omitempty"`
}

type PvPRecord struct {
	Games    uint32 `bson:"games" json:"games"`
	Win      uint32 `bson:"win" json:"win"`
	Lose     uint32 `bson:"lose" json:"lose"`
	Draw     uint32 `bson:"draw,omitempty" json:"draw,omitempty"`
	Kill     uint32 `bson:"kill" json:"kill"`
	Death    uint32 `bson:"death" json:"death"`
	Headshot uint32 `bson:"headshot" json:"headshot"`
}

type PvERecord struct {
	Complete uint32 `bson:"complete" json:"complete"`
	Games    uint32 `bson:"games" json:"games"`
	NpcKill  uint32 `bson:"npc_kill" json:"npcKill"`
	Death    uint32 `bson:"death" json:"death"`
}

type HitRecord struct {
	Head uint32 `bson:"head" json:"head"`
	Arms uint32 `bson:"arms" json:"arms"`
	Body uint32 `bson:"body" json:"body"`
	Legs uint32 `bson:"legs" json:"legs"`
	Miss uint32 `bson:"miss" json:"miss"`
}

// MapRecord is the player's record on one map (the profile's per-map and
// per-mode tables). PvE maps count cleared runs as wins.
type MapRecord struct {
	Map   uint32 `bson:"map" json:"map"`
	PvE   bool   `bson:"pve,omitempty" json:"pve,omitempty"`
	Win   uint32 `bson:"win" json:"win"`
	Draw  uint32 `bson:"draw,omitempty" json:"draw,omitempty"`
	Lose  uint32 `bson:"lose" json:"lose"`
	Kill  uint32 `bson:"kill" json:"kill"`
	Death uint32 `bson:"death" json:"death"`
	// Headshot counts PvP headshot kills on the map.
	Headshot uint32 `bson:"headshot,omitempty" json:"headshot,omitempty"`
}

// MapRecord returns the record for mapIndex, adding an empty one if needed.
func (r *Records) MapRecord(mapIndex uint32, pve bool) *MapRecord {
	for i := range r.Maps {
		if r.Maps[i].Map == mapIndex {
			return &r.Maps[i]
		}
	}
	r.Maps = append(r.Maps, MapRecord{Map: mapIndex, PvE: pve})
	return &r.Maps[len(r.Maps)-1]
}
