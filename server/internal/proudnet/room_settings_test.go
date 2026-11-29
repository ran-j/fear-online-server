package proudnet

import (
	"testing"
	"time"
)

func TestParseRoomSetting(t *testing.T) {
	body := WriteProudString(nil, "Rooftop only")
	body = WriteProudString(body, "pw")
	body = appendUint16(body, 515)
	// max 8, type MATCH, 50 kills, 5 rounds, balance, join, dead chat, perks, 3rd
	body = append(body, 8, 2, 50, 5, 1, 0, 1, 1, 0)

	s, err := parseRoomSetting(body)
	if err != nil {
		t.Fatal(err)
	}
	want := roomSetting{
		Title: "Rooftop only", Password: "pw", MapIndex: 515,
		MaxUsers: 8, RoomType: 2, ObjectiveLimit: 50, RoundLimit: 5, // the mode comes from the map
		TeamBalance: true, Instruction: false, DeathChat: true, PerkUse: true, ThirdViewUse: false,
	}
	if s != want {
		t.Fatalf("got %+v\nwant %+v", s, want)
	}

	if _, err := parseRoomSetting(body[:len(body)-1]); err == nil {
		t.Fatal("a short fixed block parsed")
	}
}

func TestRoomApplyKeepsSeatedPlayers(t *testing.T) {
	room := &Room{MaxUsers: 8}
	for i := 0; i < 3; i++ {
		room.AddUser(RoomUser{})
	}
	room.Apply(roomSetting{MaxUsers: 2, MapIndex: 7}, "X")
	if room.MaxUsers != 3 {
		t.Fatalf("max users %d, want 3 (the seated count)", room.MaxUsers)
	}
	if room.MapName != "X" || room.MapIndex != 7 {
		t.Fatalf("map not applied: %d %q", room.MapIndex, room.MapName)
	}
}

// Settings never touch the room's state (dead chat used to land there and
// show a waiting room as playing) and public follows the password.
func TestRoomApplyLeavesStateAndDerivesPublic(t *testing.T) {
	room := &Room{State: roomStateWaiting, Public: true}
	room.Apply(roomSetting{Password: "pw", DeathChat: true, PerkUse: true}, "X")
	if room.State != roomStateWaiting || room.Public || !room.DeathChat || !room.PerkUse {
		t.Fatalf("state %d public %t deadchat %t perks %t", room.State, room.Public, room.DeathChat, room.PerkUse)
	}
}

func TestRoomSetTeam(t *testing.T) {
	newRoom := func(balance bool, teams ...uint8) *Room {
		room := &Room{MaxUsers: 16, TeamBalance: balance}
		for _, team := range teams {
			room.AddUser(RoomUser{Team: team})
		}
		return room
	}

	if !newRoom(false, 1, 2).SetTeam(1, 2) {
		t.Error("free move refused without team balance")
	}
	if newRoom(true, 1, 2).SetTeam(1, 2) {
		t.Error("1v1 -> 0v2 allowed with team balance on")
	}
	if !newRoom(true, 1, 1, 2).SetTeam(1, 2) {
		t.Error("2v1 -> 1v2 refused with team balance on")
	}
	if newRoom(false, 1).SetTeam(1, 3) {
		t.Error("team 3 accepted")
	}
	if newRoom(false, 1).SetTeam(9, 2) {
		t.Error("unknown seat accepted")
	}
	room := newRoom(false, 1, 1)
	room.SetTeam(2, 2)
	if user, _ := room.Member(2); user.Team != 2 {
		t.Errorf("seat 2 is on team %d after moving to 2", user.Team)
	}
}

func TestRoomHandOff(t *testing.T) {
	room := &Room{MaxUsers: 4}
	leader, _ := room.AddUser(RoomUser{})
	room.AddUser(RoomUser{})
	room.AddUser(RoomUser{})
	room.LeaderID = leader.ID

	if _, changed := room.HandOff(); changed {
		t.Fatal("leadership moved while the leader is still seated")
	}
	room.RemoveUser(leader.ID)
	next, changed := room.HandOff()
	if !changed || next != 2 {
		t.Fatalf("hand-off went to %d (changed=%t), want user 2", next, changed)
	}
}

func TestChatLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newChatLimiter(func() time.Time { return now })

	if !l.allow("a", "hi") {
		t.Fatal("first line refused")
	}
	if l.allow("a", "HI") {
		t.Fatal("immediate repeat allowed")
	}
	now = now.Add(chatRepeatWindow)
	if !l.allow("a", "hi") {
		t.Fatal("repeat after the window refused")
	}

	for i := 0; i < chatBurst-2; i++ {
		if !l.allow("a", string(rune('b'+i))) {
			t.Fatalf("line %d inside the burst refused", i)
		}
	}
	if l.allow("a", "one too many") {
		t.Fatal("line past the burst allowed")
	}
	if !l.allow("b", "other speaker") {
		t.Fatal("a different speaker was limited")
	}
	now = now.Add(chatWindow)
	if !l.allow("a", "later") {
		t.Fatal("still limited after the window passed")
	}
}

// The leader can pick another mode from inside the room. A PvE room seats
// everybody on the players' team; going to a mode with two teams deals them
// out again, and going back puts them on one team.
func TestRoomApplySplitsTeamsWhenLeavingAScenario(t *testing.T) {
	room := &Room{MaxUsers: 8}
	for i := 0; i < 5; i++ {
		room.AddUser(RoomUser{Team: pveTeamPlayers})
	}
	if !room.Apply(roomSetting{MaxUsers: 8, SplitTeams: true}, "X") {
		t.Fatal("teams were not reported as changed")
	}
	want := []uint8{1, 2, 1, 2, 1}
	for i, user := range room.Members() {
		if user.Team != want[i] {
			t.Fatalf("seat %d on team %d, want %v", i+1, user.Team, want)
		}
	}
	if !room.Apply(roomSetting{MaxUsers: 8, ScenarioRoster: true}, "X") {
		t.Fatal("teams were not reported as changed on the way back")
	}
	for i, user := range room.Members() {
		if user.Team != pveTeamPlayers {
			t.Fatalf("seat %d on team %d in a scenario room", i+1, user.Team)
		}
	}
	// A team room that changes its map keeps the teams its players chose.
	room.Users[0].Team, room.Users[1].Team = 2, 2
	if room.Apply(roomSetting{MaxUsers: 8}, "Y") {
		t.Fatal("a plain map change moved players between teams")
	}
}
