package proudnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

func TestPayMatchWritesOneRewardRowPerSeat(t *testing.T) {
	gameCatalog, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewMemoryPlayerRepository()
	players := services.NewPlayerService(repo, gameCatalog, 0, 0)
	for _, id := range []string{"winner", "loser"} {
		if _, err := players.LoginBySteam(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := NewLobby(log, gameCatalog, players, NewRoomRegistry())
	lobby.sessions = NewSessionRegistry()

	saved := services.Roll
	services.Roll = func(int) int { return 1 }
	defer func() { services.Roll = saved }()

	room := &Room{MapIndex: 515, Users: []RoomUser{
		{ID: 1, Team: 1, SteamID: "winner", Score: Score{Kills: 10}},
		{ID: 2, Team: 2, SteamID: "loser", Score: Score{Kills: 2}},
	}}
	body, _ := lobby.payMatch(room, room.Members(), 1)

	if body[0] != 2 {
		t.Fatalf("count %d, want 2", body[0])
	}
	rows := body[1:]
	const rowLen = 1 + 2 + 2 + 4
	if len(rows) != 2*rowLen {
		t.Fatalf("rows are %d bytes, want %d", len(rows), 2*rowLen)
	}
	winExp, winPoint := services.MatchPay(services.MatchOutcome{Kills: 10, Result: services.MatchWin})
	if rows[0] != 1 || binary.LittleEndian.Uint16(rows[1:]) != uint16(winExp) || binary.LittleEndian.Uint16(rows[3:]) != uint16(winPoint) {
		t.Errorf("winner row % x, want seat 1 exp %d point %d", rows[:rowLen], winExp, winPoint)
	}
	loseExp, _ := services.MatchPay(services.MatchOutcome{Kills: 2})
	if rows[rowLen] != 2 || binary.LittleEndian.Uint16(rows[rowLen+1:]) != uint16(loseExp) {
		t.Errorf("loser row % x, want seat 2 exp %d", rows[rowLen:], loseExp)
	}

	stored, _, _ := repo.Find(context.Background(), "winner")
	if stored.Exp != winExp || stored.Records.PvP.Win != 1 {
		t.Errorf("winner saved exp=%d wins=%d", stored.Exp, stored.Records.PvP.Win)
	}
}

func TestRoomResetMatch(t *testing.T) {
	room := &Room{RoundLimit: 2, Users: []RoomUser{{ID: 1, Score: Score{Kills: 4}}}}
	room.FinishRound()
	room.FinishRound()
	room.MarkPvEStage(3)
	room.ResetMatch()
	if room.Round != 0 || room.PvECleared() || room.Users[0].Score != (Score{}) {
		t.Fatalf("room kept match state: round=%d pve=%t score=%+v", room.Round, room.PvECleared(), room.Users[0].Score)
	}
	if _, last := room.FinishRound(); last {
		t.Fatal("a fresh match ended after its first round")
	}
}

func TestPickQuickJoin(t *testing.T) {
	rooms := NewRoomRegistry()
	lobby := &Lobby{rooms: rooms, matches: newMatchSessions()}
	locked := &Room{Public: true, Password: "x", MaxUsers: 8, MapIndex: 515}
	full := &Room{Public: true, MaxUsers: 1, MapIndex: 515, Users: []RoomUser{{ID: 1}}}
	other := &Room{Public: true, MaxUsers: 8, MapIndex: 600, DisplayModeIndex: 2}
	wanted := &Room{Public: true, MaxUsers: 8, MapIndex: 515}
	for _, r := range []*Room{locked, full, other, wanted} {
		rooms.Open(r)
	}

	if got := lobby.pickQuickJoin(0, 515); got != wanted {
		t.Errorf("map 515 picked room %v, want the open one", got)
	}
	if got := lobby.pickQuickJoin(2, 9999); got != other {
		t.Errorf("mode 2 picked %v, want the mode-2 room", got)
	}
	if got := lobby.pickQuickJoin(0, 0); got == nil || got == locked || got == full {
		t.Errorf("any-room pick returned %v", got)
	}
}

func TestMailRecordLayout(t *testing.T) {
	at := time.Date(2026, 11, 17, 15, 4, 5, 0, time.Local)
	letter := appendMail(nil, models.Mail{ID: 9, FromName: "a", ToName: "b", Title: "t", Body: "x", SentAt: at, Read: true})
	want := appendUint64(nil, 9)
	for _, s := range []string{"a", "b", "t", "x"} {
		want = WriteProudString(want, s)
	}
	want = append(appendUint16(want, 2026), 11, 17, 15, 4, 5, 1, 0, 0)
	if !bytes.Equal(letter, want) {
		t.Fatalf("letter\n got % x\nwant % x", letter, want)
	}

	gift := appendMail(nil, models.Mail{ID: 9, Gift: true, FromName: "a", ToName: "b", Body: "x", ItemIndex: 7, SentAt: at, Received: true})
	wantGift := appendUint64(nil, 9)
	for _, s := range []string{"a", "b", "x"} {
		wantGift = WriteProudString(wantGift, s)
	}
	wantGift = appendUint32(wantGift, 7)
	wantGift = append(appendUint16(wantGift, 2026), 11, 17, 15, 4, 5, 0, 1, 0)
	if !bytes.Equal(gift, wantGift) {
		t.Fatalf("gift\n got % x\nwant % x", gift, wantGift)
	}
}

func TestLateJoinerIsToldToDialTheHost(t *testing.T) {
	lobby := NewLobby(nil, nil, services.NewPlayerService(repositories.NewMemoryPlayerRepository(), nil, 0, 0), nil)
	room := &Room{Host: "10.0.0.5", LeaderID: 1, Users: []RoomUser{{ID: 1}, {ID: 2}}}
	hostRow := func(intrude bool) []byte {
		for _, msg := range lobby.matchSnapshot(room, room.Members(), 2, intrude) {
			if msg.ID == rmiNotifyHostServer {
				return msg.Body
			}
		}
		t.Fatal("no NotifyHostServer in the snapshot")
		return nil
	}
	flags := func(body []byte) []byte { return body[len(body)-4:] }

	if got := flags(hostRow(false)); !bytes.Equal(got, []byte{0, 0, 0, 0}) {
		t.Errorf("guest at match start: flags % x", got)
	}
	if got := flags(hostRow(true)); !bytes.Equal(got, []byte{0, 1, 1, 0}) {
		t.Errorf("late joiner: flags % x, want intrude set", got)
	}
}

func TestMatchGoesLiveOnceEveryoneLoaded(t *testing.T) {
	m := newMatchSessions()
	a, b := &Session{}, &Session{}
	m.join(4, a)
	m.join(4, b)
	if m.markLoaded(4, a) || m.isLive(4) {
		t.Fatal("live before everyone loaded")
	}
	if !m.markLoaded(4, b) || !m.isLive(4) {
		t.Fatal("not live after everyone loaded")
	}
	m.end(4)
	if m.isLive(4) {
		t.Fatal("still live after the match ended")
	}
}
