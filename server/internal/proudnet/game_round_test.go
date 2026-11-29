package proudnet

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

func TestRecordDeath(t *testing.T) {
	t.Run("a kill credits one side and costs the other", func(t *testing.T) {
		room := &Room{MaxUsers: 4}
		killer, _ := room.AddUser(RoomUser{Name: "A", Team: 1})
		victim, _ := room.AddUser(RoomUser{Name: "B", Team: 2})

		room.RecordDeath(killer.ID, victim.ID, 0)

		seats := room.Members()
		if seats[0].Score.Kills != 1 || seats[0].Score.Deaths != 0 {
			t.Fatalf("killer has %+v, want 1 kill and no deaths", seats[0].Score)
		}
		if seats[1].Score.Deaths != 1 || seats[1].Score.Kills != 0 {
			t.Fatalf("victim has %+v, want 1 death and no kills", seats[1].Score)
		}
	})

	t.Run("killing yourself only costs a death", func(t *testing.T) {
		room := &Room{MaxUsers: 4}
		user, _ := room.AddUser(RoomUser{Name: "A", Team: 1})

		room.RecordDeath(user.ID, user.ID, 0)

		if got := room.Members()[0].Score; got.Kills != 0 || got.Deaths != 1 {
			t.Fatalf("suicide scored %+v, want no kills and one death", got)
		}
	})
}

func TestFinishRound(t *testing.T) {
	t.Run("rounds advance until the limit", func(t *testing.T) {
		room := &Room{MaxUsers: 4, RoundLimit: 3}

		for want := uint8(1); want <= 2; want++ {
			played, last := room.FinishRound()
			if played != want || last {
				t.Fatalf("round %d reported played=%d last=%t", want, played, last)
			}
		}
		played, last := room.FinishRound()
		if played != 3 || !last {
			t.Fatalf("final round reported played=%d last=%t, want 3 and true", played, last)
		}
	})

	t.Run("a match with no limit never ends on time", func(t *testing.T) {
		room := &Room{MaxUsers: 4}

		if _, last := room.FinishRound(); last {
			t.Fatal("a room without a round limit ended after one round")
		}
	})
}

func TestUserResultRow(t *testing.T) {
	row := appendUserResult(nil, 1, RoomUser{Level: 4, Team: 1, Score: Score{Kills: 38, Pickups: 2}},
		resultExtras{Level: 5, Exp: 1912, Point: 2996, LevelUp: true, Boost: services.Boost{Exp: 30, HeadshotExp: 30}})

	// seat + level + five counters + seven flags
	if got := binary.LittleEndian.Uint16(row[10:]); got != 2 {
		t.Fatalf("doll pickups at wire +10 = %d", got)
	}
	// bLevelUp, bIsNetCaffe, bIsEventTime, bIsPlusPointUp, bIsPlusExpUp, -, bIsItemHeadShotExpUp
	if got := row[12:]; !bytes.Equal(got, []byte{1, 0, 0, 0, 1, 0, 1}) {
		t.Fatalf("result flags = %v", got)
	}
	if want := 1 + 1 + 5*2 + 7; len(row) != want {
		t.Fatalf("Game::UserResult is %d bytes, want %d", len(row), want)
	}
	if row[0] != 1 || row[1] != 5 {
		t.Fatalf("result seat/level = %d/%d, want seat 1 and the new level 5", row[0], row[1])
	}
	for _, want := range []struct {
		at    int
		value uint16
		name  string
	}{{2, 1912, "earned EXP"}, {4, 0, "bonus EXP"}, {6, 2996, "earned GP"}, {8, 0, "bonus GP"}} {
		if got := binary.LittleEndian.Uint16(row[want.at:]); got != want.value {
			t.Fatalf("%s at wire +%d is %d, want %d", want.name, want.at, got, want.value)
		}
	}
}

func TestWinningTeam(t *testing.T) {
	cases := []struct {
		name  string
		users []RoomUser
		want  byte
	}{
		{"one side ahead", []RoomUser{{Team: 1, Score: Score{Kills: 3}}, {Team: 2, Score: Score{Kills: 1}}}, 1},
		{"the other side ahead", []RoomUser{{Team: 1, Score: Score{Kills: 1}}, {Team: 2, Score: Score{Kills: 5}}}, 2},
		{"a draw belongs to nobody", []RoomUser{{Team: 1, Score: Score{Kills: 2}}, {Team: 2, Score: Score{Kills: 2}}}, 0},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := winningTeam(test.users); got != test.want {
				t.Fatalf("winner is team %d, want %d", got, test.want)
			}
		})
	}
}

func TestBloodlustResultsSendRecordedDeaths(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, loadCatalog(t), nil, NewRoomRegistry())
	lobby.sessions = NewSessionRegistry()
	room := &Room{Number: 1, MapIndex: 802, Users: []RoomUser{
		{ID: 1, Name: "player", Team: 1},
	}}
	room.ResetMatch()
	for i := 0; i < 3; i++ {
		room.RecordDeath(0, 1, 0)
	}
	users := room.Members()
	want := gameUserList(users, lobby.gradeOfUser)

	client, conn := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	lobby.matches.join(room.Number, &Session{conn: conn, State: &sessionData{room: room, match: true}})
	go func() {
		defer conn.Close()
		lobby.finishMatch(room, users, 0, 1, "time")
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	msgs := readPlainMessages(t, raw)
	if len(msgs) < 2 || msgs[0].ID != rmiNotifyGameUserList || !bytes.Equal(msgs[0].Body, want) ||
		msgs[1].ID != rmiNotifyUserResultList {
		t.Fatalf("results did not send the death count before the payout: %v", msgs)
	}
}

func TestFreeForAllEndsAtIndividualKillLimit(t *testing.T) {
	items := loadCatalog(t)
	const airport = 9213
	if items.Maps[airport].MapMode != mapModeFreeForAll {
		t.Fatal("Free for All Airport is missing from the catalog")
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, items, nil, NewRoomRegistry())
	lobby.sessions = NewSessionRegistry()
	room := &Room{Number: 1, MapIndex: airport, RoundLimit: 1, State: roomStatePlaying, Dedicated: true,
		Users: []RoomUser{
			{ID: 21, Team: 1, Name: "first", Score: Score{Kills: 48}},
			{ID: 22, Team: 1, Name: "second", Score: Score{Kills: 49}},
			{ID: 23, Team: 1, Name: "third"},
		}}
	client, conn := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	host := &Session{conn: conn, State: &sessionData{room: room, match: true, dedi: true}}
	lobby.matches.join(room.Number, &Session{conn: conn, State: &sessionData{room: room, match: true}})
	done := make(chan error, 1)
	go func() {
		defer conn.Close()
		body := make([]byte, deathReportBytes)
		body[0], body[1], body[2] = 2, 3, 1
		done <- lobby.death(host, Message{ID: rmiRequestDeath, Body: body})
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	users := room.Members()
	if users[0].Score.Assists != 1 || users[1].Score.Kills != 50 || users[2].Score.Deaths != 1 || freeForAllWinner(users) != 2 {
		t.Fatalf("free for all results = %+v", users)
	}
	if room.InMatch() {
		t.Fatal("room continued after a player reached 50 kills")
	}
	messages := readPlainMessages(t, raw)
	if len(messages) == 0 || messages[len(messages)-1].ID != rmiNotifyGameEnd {
		t.Fatalf("host did not send game end, got %v", messages)
	}
	var liveScores [3][4]uint16
	for _, msg := range messages {
		if msg.ID != rmiNotifyGameUserInfo {
			continue
		}
		seat := msg.Body[0]
		counters := msg.Body[len(msg.Body)-10 : len(msg.Body)-2]
		for i := range liveScores[seat-1] {
			liveScores[seat-1][i] = binary.LittleEndian.Uint16(counters[i*2:])
		}
	}
	if want := [3][4]uint16{{48, 0, 0, 1}, {50, 0, 0, 0}, {0, 1, 0, 0}}; liveScores != want {
		t.Fatalf("live free for all scores = %v, want %v", liveScores, want)
	}
	users[0].Score.Kills = users[1].Score.Kills
	if winner := freeForAllWinner(users); winner != 0 {
		t.Fatalf("tie winner = %d, want draw", winner)
	}
}

func TestTDMReportsLiveAndFinalScores(t *testing.T) {
	catalog := loadCatalog(t)
	for _, tc := range []struct {
		name   string
		deaths [][]byte
		score  []byte
	}{
		{"team 2 wins", [][]byte{{2, 1, 0}}, []byte{0, 1, 2, 2}},
		{"draw", [][]byte{{2, 1, 0}, {1, 2, 0}}, []byte{1, 1, 3, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &logger.Mock{}
			log.On("Info", mock.Anything).Return()
			lobby := NewLobby(log, catalog, nil, NewRoomRegistry())
			lobby.sessions = NewSessionRegistry()
			room := &Room{Number: 1, MapIndex: 515, RoundLimit: 1, Dedicated: true, Users: []RoomUser{
				{ID: 20, Team: 1, Name: "A"}, {ID: 21, Team: 2, Name: "B"},
			}}
			room.ResetMatch()
			client, conn := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			host := &Session{conn: conn, State: &sessionData{room: room, match: true, dedi: true}}
			// The two roles share the test transport so packet order can be
			// checked, including the stats sent only to the player.
			viewer := &Session{conn: conn, State: &sessionData{room: room, match: true}}
			lobby.matches.join(room.Number, viewer)
			done := make(chan error, 1)
			go func() {
				defer conn.Close()
				for _, seats := range tc.deaths {
					body := make([]byte, deathReportBytes)
					copy(body, seats)
					if err := lobby.death(host, Message{ID: rmiRequestDeath, Body: body}); err != nil {
						done <- err
						return
					}
				}
				done <- lobby.timeOut(host, Message{ID: rmiRequestTimeOut})
			}()
			raw, err := io.ReadAll(client)
			if err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			messages := readPlainMessages(t, raw)
			wantIDs := []uint16{rmiAnswerTimeOutOK, rmiNotifyGameUserList, rmiNotifyUserResultList,
				rmiNotifyUserRewardList, rmiNotifyGameScore, rmiNotifyRoundEnd, rmiNotifyGameEnd}
			const messagesPerDeath = 5
			if len(messages) != messagesPerDeath*len(tc.deaths)+len(wantIDs) {
				t.Fatalf("unexpected messages: %+v", messages)
			}
			for i := range tc.deaths {
				live := messages[messagesPerDeath*i : messagesPerDeath*(i+1)]
				if live[2].ID != rmiNotifyGameUserInfo || live[3].ID != rmiNotifyGameUserInfo {
					t.Fatalf("live stats after kill %d = %+v", i+1, live)
				}
				got := live[4]
				if got.ID != rmiNotifyTeamScore || !bytes.Equal(got.Body, []byte{byte(i), 1}) {
					t.Fatalf("live team score after kill %d = %+v", i+1, got)
				}
			}
			final := messages[messagesPerDeath*len(tc.deaths):]
			for i, id := range wantIDs {
				if final[i].ID != id {
					t.Fatalf("result message %d = %#x, want %#x", i, final[i].ID, id)
				}
			}
			if !bytes.Equal(final[4].Body[:4], tc.score) || !bytes.Equal(final[6].Body, []byte{0}) {
				t.Fatalf("final score %v, game-end flag %v", final[4].Body, final[6].Body)
			}
			users := room.Members()
			if users[1].Score.Kills != 1 || users[0].Score.Deaths != 1 ||
				!bytes.Equal(final[1].Body, gameUserList(users, nil)) {
				t.Fatalf("result user stats = %v, seats = %+v", final[1].Body, users)
			}
		})
	}
}

func TestPvEMissionSendsScoreBeforeNormalGameEnd(t *testing.T) {
	gameCatalog := loadCatalog(t)
	for _, tc := range []struct {
		name    string
		mapID   uint32
		round   uint8
		outcome byte
		score   []byte
		rank    uint8
		report  uint8
	}{
		{"Subway Panic easy", 704, 4, 1, []byte{1, 0, 1, 1, 36, 1}, 4, 0},
		{"Subway Panic normal", 705, 4, 1, []byte{1, 0, 1, 1, 36, 1}, 4, 0},
		{"Subway Panic hard", 706, 4, 1, []byte{1, 0, 1, 1, 36, 1}, 4, 0},
		{"Tunnel easy", 729, 7, 1, []byte{1, 0, 1, 1, 36, 1}, 4, 0},
		{"Tunnel normal", 730, 7, 1, []byte{1, 0, 1, 1, 36, 1}, 4, 0},
		{"Tunnel hard", 731, 7, 1, []byte{1, 0, 1, 1, 36, 1}, 4, 0},
		{"failure after checkpoint", 704, 2, 2, []byte{0, 1, 2, 2, 36, 1}, 1, 0},
		{"reported rank", 704, 4, 1, []byte{1, 0, 1, 1, 36, 1}, 6, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &logger.Mock{}
			log.On("Info", mock.Anything).Return()
			lobby := NewLobby(log, gameCatalog, nil, NewRoomRegistry())
			lobby.sessions = NewSessionRegistry()
			room := &Room{Number: 1, MapIndex: tc.mapID, HostUser: 1, RoundLimit: gameCatalog.Maps[tc.mapID].RoundDefault,
				Users: []RoomUser{{ID: 1, Team: 1, Level: 4}}}
			room.ResetMatch()
			room.startedAt = time.Now().Add(-292 * time.Second)
			room.Users[0].Score = Score{Kills: 38, Deaths: 2}
			client, conn := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			host := &Session{conn: conn, State: &sessionData{room: room, roomUser: 1, match: true}}
			lobby.matches.join(room.Number, host)
			done := make(chan error, 1)
			go func() {
				defer conn.Close()
				for round := uint8(1); round < tc.round; round++ {
					checkpoint := Message{ID: rmiRequestPVEMission, Body: []byte{1}}
					// Loki can report a second end event before it begins the next round.
					for _, msg := range []Message{checkpoint, checkpoint} {
						if err := lobby.pveMission(host, msg); err != nil {
							done <- err
							return
						}
					}
					if err := lobby.beginRound(host, Message{ID: rmiRequestBeginRound}); err != nil {
						done <- err
						return
					}
				}
				if tc.report != 0 {
					report := []byte{tc.report, 0, 0, 0, 0, 0, 0, 0, 0}
					if err := lobby.pveRank(host, Message{ID: rmiRequestPveRank, Body: report}); err != nil {
						done <- err
						return
					}
				}
				done <- lobby.pveMission(host, Message{ID: rmiRequestPVEMission, Body: []byte{tc.outcome}})
			}()
			raw, err := io.ReadAll(client)
			if err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			messages := readPlainMessages(t, raw)
			wantCheckpoint := []uint16{rmiAnswerPVEMissionOK, rmiNotifyRoundEnd, rmiAnswerPVEMissionOK, rmiAnswerBeginRoundOK, rmiNotifyRoundBegin}
			for round := uint8(1); round < tc.round; round++ {
				if len(messages) < len(wantCheckpoint) {
					t.Fatalf("missing checkpoint %d messages: %v", round, messages)
				}
				for i, id := range wantCheckpoint {
					if messages[i].ID != id {
						t.Fatalf("checkpoint %d message %d = %#x, want %#x", round, i, messages[i].ID, id)
					}
				}
				if got := messages[len(wantCheckpoint)-1].Body; !bytes.Equal(got, []byte{round + 1}) {
					t.Fatalf("checkpoint %d starts round %v", round, got)
				}
				messages = messages[len(wantCheckpoint):]
			}
			users := room.Members()
			want := []Message{
				{ID: rmiNotifyGameUserList, Body: gameUserList(users, lobby.gradeOfUser)},
				{ID: rmiNotifyUserResultList, Body: userResultList(users)},
				{ID: rmiNotifyUserRewardList, Body: []byte{1, 1, 0, 0, 0, 0, 0, 0, 0, 0}},
				{ID: rmiNotifyGameScore, Body: tc.score},
				{ID: rmiNotifyUserPveScore, Body: []byte{1, tc.rank, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}},
				{ID: rmiNotifyRoundEnd},
				{ID: rmiNotifyGameEnd, Body: []byte{0}},
			}
			if len(messages) < len(want) {
				t.Fatalf("incomplete match result: %v", messages)
			}
			for i, got := range messages[len(messages)-len(want):] {
				if got.ID != want[i].ID || !bytes.Equal(got.Body, want[i].Body) {
					t.Errorf("result message %d = %+v, want %+v", i, got, want[i])
				}
			}
		})
	}
}

func TestRecordAssist(t *testing.T) {
	room := &Room{MaxUsers: 4}
	killer, _ := room.AddUser(RoomUser{Name: "A", Team: 1})
	victim, _ := room.AddUser(RoomUser{Name: "B", Team: 2})
	helper, _ := room.AddUser(RoomUser{Name: "C", Team: 1})

	room.RecordDeath(killer.ID, victim.ID, helper.ID)

	seats := room.Members()
	if seats[2].Score.Assists != 1 {
		t.Fatalf("helper has %+v, want one assist", seats[2].Score)
	}
	if seats[0].Score.Kills != 1 || seats[1].Score.Deaths != 1 {
		t.Fatalf("kill/death went astray: %+v %+v", seats[0].Score, seats[1].Score)
	}
}

// 0x9249 is the whole report: ZNetwork's reader takes u8 u8 u8, the u32
// weapon (sub_100156A0) and u8 u8 u8.
func TestNotifyDeathRow(t *testing.T) {
	report := []byte{7, 3, 2, 0x05, 0xbd, 0x6f, 0x01, 9, 8, 6}

	row := notifyDeathRow(report)

	want := report
	if len(row) != len(want) {
		t.Fatalf("NotifyDeath is %d bytes, want %d", len(row), len(want))
	}
	for i := range want {
		if row[i] != want[i] {
			t.Fatalf("byte %d is %d, want %d", i, row[i], want[i])
		}
	}
}

// A Free for All match that reaches its time limit goes to its sole leader;
// with the lead tied it plays on until one player leads alone.
func TestFreeForAllTimeLimitAndSuddenDeath(t *testing.T) {
	items := loadCatalog(t)
	const airport = 9213
	newMatch := func(kills ...uint16) (*Lobby, *Room, func()) {
		log := &logger.Mock{}
		log.On("Info", mock.Anything).Return()
		lobby := NewLobby(log, items, nil, NewRoomRegistry())
		lobby.sessions = NewSessionRegistry()
		var timeUp func()
		lobby.after = func(d time.Duration, f func()) {
			if d != freeForAllTimeLimit {
				t.Fatalf("clock armed for %v, want %v", d, freeForAllTimeLimit)
			}
			timeUp = f
		}
		room := &Room{Number: 1, MapIndex: airport, RoundLimit: 1, Dedicated: true}
		for i := range kills {
			room.Users = append(room.Users, RoomUser{ID: uint32(21 + i), Team: 1, Name: string(rune('a' + i))})
		}
		room.ResetMatch()
		for i, k := range kills {
			room.Users[i].Score.Kills = k
		}
		room.NextRound()
		lobby.startFreeForAllClock(room)
		lobby.startFreeForAllClock(room) // a repeated round begin must not arm a second clock
		if timeUp == nil {
			t.Fatal("the time limit was not armed")
		}
		return lobby, room, timeUp
	}
	kill := func(lobby *Lobby, room *Room, killer, victim byte) {
		body := make([]byte, deathReportBytes)
		body[0], body[1] = killer, victim
		client, conn := net.Pipe()
		go func() { _, _ = io.Copy(io.Discard, client) }()
		defer client.Close()
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		host := &Session{conn: conn, State: &sessionData{room: room, match: true, dedi: true}}
		if err := lobby.death(host, Message{ID: rmiRequestDeath, Body: body}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("sole leader wins on time", func(t *testing.T) {
		_, room, timeUp := newMatch(3, 5, 1)
		timeUp()
		if room.InMatch() || room.SuddenDeath() {
			t.Fatal("match with a sole leader did not end at the time limit")
		}
	})
	t.Run("tie plays on until someone leads alone", func(t *testing.T) {
		lobby, room, timeUp := newMatch(5, 5, 4)
		timeUp()
		if !room.InMatch() || !room.SuddenDeath() {
			t.Fatal("tied match did not go to sudden death")
		}
		kill(lobby, room, 3, 1) // third place catches up: three-way tie, still on
		if !room.InMatch() {
			t.Fatal("sudden death ended while the lead was still tied")
		}
		kill(lobby, room, 2, 2) // a suicide breaks nothing
		if !room.InMatch() {
			t.Fatal("sudden death ended on a suicide")
		}
		kill(lobby, room, 2, 3)
		if room.InMatch() || freeForAllWinner(room.Members()) != 2 {
			t.Fatalf("sudden death did not end for the new leader: %+v", room.Members())
		}
	})
	t.Run("kills before the limit do not end a tied match", func(t *testing.T) {
		lobby, room, _ := newMatch(5, 5)
		kill(lobby, room, 1, 2)
		if !room.InMatch() {
			t.Fatal("match ended on a lead before the time limit")
		}
	})
	t.Run("a stale clock leaves the next match alone", func(t *testing.T) {
		_, room, timeUp := newMatch(3, 5)
		time.Sleep(2 * time.Millisecond)
		room.ResetMatch()
		room.Users[0].Score.Kills = 2
		timeUp()
		if !room.InMatch() {
			t.Fatal("the previous match's clock ended a new match")
		}
	})
	t.Run("the match server's own limit ends an unbroken tie as a draw", func(t *testing.T) {
		lobby, room, timeUp := newMatch(5, 5)
		timeUp()
		lobby.endRound(room, "time")
		if room.InMatch() || freeForAllWinner(room.Members()) != 0 {
			t.Fatal("the backstop did not end the tied match as a draw")
		}
	})
	t.Run("a lone player is not held in sudden death", func(t *testing.T) {
		_, room, timeUp := newMatch(0)
		timeUp()
		if room.InMatch() {
			t.Fatal("a one-player match went to sudden death")
		}
	})
}
