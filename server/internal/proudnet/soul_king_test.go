package proudnet

import (
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

// Soul King (the map table's Ghost rows, MapMode 6) is one round that the
// host times: its time-out ends the match for the seat holding the most
// souls, and only the host may report it.
func TestSoulKingEndsOnTheHostsTimeOutForTheKing(t *testing.T) {
	items := loadCatalog(t)
	const killHouse = 618
	if info := items.Maps[killHouse]; info.MapMode != mapModeGhost || info.MapName != "TAM_Killhouse" {
		t.Fatalf("Soul King on Kill House is missing from the catalog: %+v", info)
	}
	open := false
	for _, info := range items.OpenMaps() {
		open = open || info.MapIndex == killHouse
	}
	if !open {
		t.Fatal("Soul King on Kill House is not among the open maps")
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, items, nil, NewRoomRegistry())
	lobby.sessions = NewSessionRegistry()
	room := &Room{Number: 1, MapIndex: killHouse, RoundLimit: 1, State: roomStatePlaying, Dedicated: true,
		Users: []RoomUser{
			{ID: 21, Team: 1, Name: "first", Score: Score{Kills: 9}},
			{ID: 22, Team: 1, Name: "second", Score: Score{Kills: 2}},
			{ID: 23, Team: 2, Name: "third"},
		}}
	room.RecordGhost(2, 30, 2) // seat 2 holds the most souls
	room.RecordGhost(1, 10, 2)
	if got := ghostWinner(room, room.Members()); got != 2 {
		t.Fatalf("winner seat %d, want the Soul King's seat 2", got)
	}

	client, conn := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	player := &Session{conn: conn, State: &sessionData{room: room, match: true, roomUser: 21}}
	host := &Session{conn: conn, State: &sessionData{room: room, match: true, dedi: true}}
	lobby.matches.join(room.Number, player)
	done := make(chan error, 2)
	go func() {
		defer conn.Close()
		done <- lobby.timeOut(player, Message{ID: rmiRequestTimeOut})
		if !room.InMatch() {
			done <- io.ErrUnexpectedEOF // a player's time-out must not end the match
			return
		}
		done <- lobby.timeOut(host, Message{ID: rmiRequestTimeOut})
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if room.InMatch() {
		t.Fatal("the match went on after the host's time-out")
	}
	messages := readPlainMessages(t, raw)
	if len(messages) == 0 || messages[len(messages)-1].ID != rmiNotifyGameEnd {
		t.Fatalf("no game end after the time-out, got %v", messages)
	}
	// With nobody holding a soul the match is a draw.
	room.ResetMatch()
	if got := ghostWinner(room, room.Members()); got != 0 {
		t.Fatalf("winner seat %d with no souls, want a draw", got)
	}
}

// In a Soul King room everybody is sent into the match as a specter (the
// specter's character item and its attack, nothing of their own), and only
// there.
func TestSoulKingSendsEveryoneInAsASpecter(t *testing.T) {
	items := loadCatalog(t)
	for _, index := range []uint32{ghostCharacterItem, ghostAttackItem} {
		if _, ok := items.Items[index]; !ok {
			t.Fatalf("item %d is missing from the catalog", index)
		}
	}
	if items.Items[ghostCharacterItem].RecordName != "TakeMP_SPECTER" || items.Items[ghostAttackItem].RecordName != "1_Ghost_Flame" {
		t.Fatalf("specter items are %q and %q", items.Items[ghostCharacterItem].RecordName, items.Items[ghostAttackItem].RecordName)
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, items, nil, NewRoomRegistry())
	own := gameUserEquip{UserIndex: 2, Weapon: [5]uint32{21100101, 22100101, 23100101, 24100101, 0},
		Custom: [6]uint32{1, 2, 3}, Perk: [3]uint32{7, 8, 9}, Look: [5]uint32{11100101, 5, 6, 7, 8}}

	ghost := &Room{Number: 1, MapIndex: 618}
	player := lobby.ghostEquip(ghost, own, false)
	if player.Look != [5]uint32{ghostCharacterItem} || player.Weapon != [5]uint32{ghostAttackItem} || player.Custom != [6]uint32{} {
		t.Fatalf("a player's copy = %+v", player)
	}
	if player.Perk != own.Perk || player.UserIndex != 2 {
		t.Fatalf("perks or seat changed: %+v", player)
	}
	host := lobby.ghostEquip(ghost, own, true)
	if host.Weapon != [5]uint32{ghostAttackItem, gunGameStrip, gunGameStrip, gunGameStrip, 0} {
		t.Fatalf("the host's copy must empty the other slots: %v", host.Weapon)
	}
	if !lobby.singleRoster(ghost) || lobby.usesScenarioRoster(ghost) {
		t.Fatal("a Soul King room lists one team, and is not a scenario room")
	}

	other := &Room{Number: 2, MapIndex: 518}
	if got := lobby.ghostEquip(other, own, true); got != own {
		t.Fatalf("a Team Deathmatch room's equipment changed: %+v", got)
	}
	if lobby.singleRoster(other) {
		t.Fatal("a Team Deathmatch room has two teams")
	}
}
