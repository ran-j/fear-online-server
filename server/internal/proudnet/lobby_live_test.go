package proudnet

import (
	"bytes"
	"testing"

	"go-service-template/internal/models"
)

func TestLobbyFeedTracksRooms(t *testing.T) {
	rooms := NewRoomRegistry()
	lobby := &Lobby{rooms: rooms}
	feed := &lobbyFeed{}

	a := &Room{MapIndex: 515, MaxUsers: 8, Users: []RoomUser{{ID: 1}}}
	rooms.Open(a)
	lobby.broadcastLobby(feed)
	if !bytes.Equal(feed.rooms[a.Number], roomInfo(a)) {
		t.Fatal("a new room was not recorded")
	}

	a.Users = append(a.Users, RoomUser{ID: 2})
	before := feed.rooms[a.Number]
	lobby.broadcastLobby(feed)
	if bytes.Equal(before, feed.rooms[a.Number]) {
		t.Fatal("a room change was not picked up")
	}

	rooms.Close(a.Number)
	lobby.broadcastLobby(feed)
	if _, ok := feed.rooms[a.Number]; ok {
		t.Fatal("a closed room stayed in the feed")
	}
}

func TestLobbyUserRowLayout(t *testing.T) {
	player := models.Player{SteamID: "76561198000200001", Name: "Raven", ClanName: "raven", Level: 5}
	row := appendLobbyUser(nil, player)
	name, n, err := ReadProudString(row, 4)
	if err != nil || name != "Raven" {
		t.Fatalf("name %q %v", name, err)
	}
	if len(row) != n+8+2 || row[n+8] != 1 || row[n+9] != levelByte(player) {
		t.Fatalf("tail %x: want 4 x u16 mark, isClan=1, level", row[n:])
	}
}

func TestModeMapCountsPlayersPerTab(t *testing.T) {
	rooms := NewRoomRegistry()
	lobby := &Lobby{rooms: rooms, catalog: loadCatalog(t)}
	// 515 Rooftop is Team Deathmatch: MapMode 5, the mode the world popup
	// (missions' AbleToMode) asks about, not its DisplayModeIndex 1.
	rooms.Open(&Room{DisplayModeIndex: 1, MapIndex: 515, Users: []RoomUser{{ID: 1}, {ID: 2}}})
	rooms.Open(&Room{DisplayModeIndex: 1, MapIndex: 515, Users: []RoomUser{{ID: 1}}})
	counts := lobby.modeMapCounts()
	if got := counts[modeMapKey{5, 515}]; got != 3 {
		t.Fatalf("players on Team Deathmatch map 515: %d, want 3", got)
	}
	if _, ok := counts[modeMapKey{1, 515}]; ok {
		t.Fatal("counts must not be keyed by DisplayModeIndex")
	}
	if row := appendModeMap(nil, modeMapKey{1, 515}, 3); len(row) != 5 || row[0] != 1 || row[3] != 3 {
		t.Fatalf("ModeMap row %x, want [mode][u16 map][u16 players]", row)
	}
}

func TestRoomCreateFlags(t *testing.T) {
	lobby := &Lobby{catalog: loadCatalog(t)}
	body := WriteProudString(nil, "fun")
	body = WriteProudString(body, "")
	// map 515, 16 players, mode 1, 100 kills, 1 round, ping 300,
	// balance on, join-in-progress on, dead chat off, perks on, third person off
	body = append(body, 0x03, 0x02, 16, 1, 100, 1, 0x2C, 0x01, 1, 1, 0, 1, 0)
	room, err := lobby.parseCreate(body, models.Player{Name: "a", SteamID: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if !room.Public || room.State != roomStateWaiting || !room.TeamBalance || !room.Instruction || room.DeathChat || !room.PerkUse || room.ThirdViewUse {
		t.Fatalf("flags public=%t state=%d balance=%t intrusion=%t deadchat=%t perk=%t third=%t",
			room.Public, room.State, room.TeamBalance, room.Instruction, room.DeathChat, room.PerkUse, room.ThirdViewUse)
	}
	if room.MapIndex != 515 || room.MaxUsers != 16 || room.DisplayModeIndex != 1 {
		t.Fatalf("map %d max %d mode %d", room.MapIndex, room.MaxUsers, room.DisplayModeIndex)
	}
}

func TestRoomUserIDIsTheClientsUserIndex(t *testing.T) {
	lobby := &Lobby{catalog: loadCatalog(t)}
	body := WriteProudString(nil, "r")
	body = WriteProudString(body, "")
	body = append(body, 0x03, 0x02, 16, 1, 100, 1, 0, 0, 1, 1, 0, 1, 0)
	leader := models.Player{Name: "Raven", SteamID: "76561198000200001"}
	room, err := lobby.parseCreate(body, leader)
	if err != nil {
		t.Fatal(err)
	}
	// The client's own index comes from AnswerCheckCredential; START only
	// arms when it equals the room's leader id.
	if want := userIndex(leader.SteamID); room.LeaderID != want || want == 0 {
		t.Fatalf("leader id %d, client index %d", room.LeaderID, want)
	}
	// Another player gets their own index, and the same one next time.
	other, ok := room.AddUser(RoomUser{Name: "x", SteamID: "local"})
	if !ok || other.ID == 0 || other.ID == room.LeaderID || other.ID != userIndex("local") {
		t.Fatalf("second player id %d", other.ID)
	}
	if room.LeaderID > 0xFFFF {
		t.Fatalf("user index %d does not fit the u16 NotifyGameStart carries", room.LeaderID)
	}
}

func TestClearReadyAfterMatch(t *testing.T) {
	room := &Room{MaxUsers: 4, Users: []RoomUser{{ID: 1}, {ID: 2}}}
	room.ToggleReady(2)
	room.ClearReady()
	if u, _ := room.Member(2); u.WireState != wireStateWait || room.Ready {
		t.Fatalf("after a match: state %d ready %t", u.WireState, room.Ready)
	}
}
