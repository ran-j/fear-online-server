package proudnet

import (
	"testing"
	"time"
)

func TestControlPointHoldTimeDecidesTheWinner(t *testing.T) {
	t0 := time.Date(2026, 11, 18, 16, 40, 0, 0, time.UTC)
	room := &Room{Users: []RoomUser{{ID: 1, Team: 1}, {ID: 2, Team: 2}, {ID: 3, Team: 1}}}

	// Team 1 takes point 1; both of its players in the zone report it.
	room.RecordOccupy(1, 1, occupyCaptured, t0)
	room.RecordOccupy(3, 1, occupyCaptured, t0.Add(time.Second))
	// Team 2 takes point 2 a minute later, then team 1 neutralises and
	// retakes it at minute 3.
	room.RecordOccupy(2, 2, occupyCaptured, t0.Add(time.Minute))
	room.RecordOccupy(1, 2, occupyNeutralized, t0.Add(3*time.Minute))
	room.RecordOccupy(1, 2, occupyCaptured, t0.Add(3*time.Minute))

	end := t0.Add(8 * time.Minute)
	holds := room.ObjectiveHolds(end)
	if holds[1] != 8*time.Minute+5*time.Minute {
		t.Errorf("team 1 held %v, want 13m (8m of point 1 + 5m of point 2)", holds[1])
	}
	if holds[2] != 2*time.Minute {
		t.Errorf("team 2 held %v, want 2m", holds[2])
	}

	// Team 2 has more kills but team 1 held the points.
	room.Users[1].Score.Kills = 9
	if got := matchWinner(room, room.Members(), end); got != 1 {
		t.Errorf("winner %d, want team 1 on objective", got)
	}
}

func TestMatchWinnerFallsBackToKillsWithoutObjectives(t *testing.T) {
	room := &Room{Users: []RoomUser{{ID: 1, Team: 1, Score: Score{Kills: 2}}, {ID: 2, Team: 2, Score: Score{Kills: 5}}}}
	if got := matchWinner(room, room.Members(), time.Now()); got != 2 {
		t.Errorf("winner %d, want team 2 on kills", got)
	}
	room.ResetMatch()
	room.RecordOccupy(1, 1, occupyCaptured, time.Now().Add(-time.Minute))
	room.ResetMatch()
	if holds := room.ObjectiveHolds(time.Now()); len(holds) != 0 {
		t.Errorf("a new match kept old point holds: %v", holds)
	}
}
