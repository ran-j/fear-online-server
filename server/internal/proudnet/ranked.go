package proudnet

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// Ranked matchmaking. A room leader registers the room with the "match"
// button; the server pairs two registered rooms playing the same mode, moves
// the second room's players into the first as the other team, and starts the
// match. Ranked matches pay RankedPercent.
//
//	0x8CAC RequestMatchJoin   (empty) -> 0x8D30 / 0x8D31 [u32]
//	0x8CAD RequestMatchCancel (empty) -> 0x8D32 / 0x8D33 [u32]
//	0x8CAE RequestMatchStart  (empty) -> 0x8D34 / 0x8D35 [u32]
//	0x8D2D NotifyMatchInfo   [u32 rooms waiting][u32 matches running]
//	0x8D2E NotifyMatchWait   [u32 rooms waiting][u32 matches running][u16 seconds waited]
//	       (sets the client's "registered" flag; the UI shows the counts and timer)
//	0x8D2F NotifyMatchCancel (empty) clears the flag
const (
	rmiRequestMatchJoin    uint16 = 0x8CAC
	rmiRequestMatchCancel  uint16 = 0x8CAD
	rmiRequestRankedStart  uint16 = 0x8CAE
	rmiNotifyMatchInfo     uint16 = 0x8D2D
	rmiNotifyMatchWait     uint16 = 0x8D2E
	rmiNotifyMatchCancel   uint16 = 0x8D2F
	rmiAnswerMatchJoinOK   uint16 = 0x8D30
	rmiAnswerMatchJoinFail uint16 = 0x8D31
	rmiAnswerMatchCancelOK uint16 = 0x8D32
	rmiAnswerRankedStartOK uint16 = 0x8D34

	rankedTick     = 5 * time.Second
	rankedMaxUsers = 16
)

type rankedQueue struct {
	mu      sync.Mutex
	waiting map[uint16]time.Time
	once    sync.Once
}

func newRankedQueue() *rankedQueue {
	return &rankedQueue{waiting: make(map[uint16]time.Time)}
}

func (q *rankedQueue) add(room uint16) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.waiting[room]; ok {
		return false
	}
	q.waiting[room] = time.Now()
	return true
}

func (q *rankedQueue) remove(room uint16) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.waiting[room]
	delete(q.waiting, room)
	return ok
}

func (q *rankedQueue) has(room uint16) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.waiting[room]
	return ok
}

// snapshot lists waiting rooms, longest-waiting first.
func (q *rankedQueue) snapshot() []rankedEntry {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]rankedEntry, 0, len(q.waiting))
	for room, since := range q.waiting {
		out = append(out, rankedEntry{room: room, since: since})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].since.Before(out[j].since) })
	return out
}

type rankedEntry struct {
	room  uint16
	since time.Time
}

func (l *Lobby) registerRanked(server *Server) {
	server.Handle(rmiRequestMatchJoin, l.rankedJoin)
	server.Handle(rmiRequestMatchCancel, l.rankedCancel)
	server.Handle(rmiRequestRankedStart, l.rankedStart)
}

func (l *Lobby) rankedJoin(session *Session, _ Message) error {
	room := sessionRoom(session)
	refuse := func(why string) error {
		l.logger.Info("ranked: join refused, " + why)
		if room != nil {
			_ = session.SendPlain(Message{ID: rmiNotifyChat, Body: noticeRow("Ranked match: " + why)})
		}
		return session.SendPlain(Message{ID: rmiAnswerMatchJoinFail, Body: appendUint32(nil, reasonCannotJoin)})
	}
	switch {
	case room == nil:
		return refuse("not in a room")
	case sessionRoomUser(session) != room.LeaderID:
		return refuse("only the room leader can register")
	case l.matches.isLive(room.Number):
		return refuse("a match is already running")
	case l.isPvE(room):
		return refuse("PvE maps are not ranked")
	}
	l.queue.add(room.Number)
	l.queue.once.Do(func() { go l.rankedLoop() })
	l.logger.Info(fmt.Sprintf("ranked: room %d registered (%s)", room.Number, room.MapName))
	if err := session.SendPlain(Message{ID: rmiAnswerMatchJoinOK}); err != nil {
		return err
	}
	l.broadcastRoom(room, Message{ID: rmiNotifyMatchWait, Body: l.matchWaitRow(0)})
	l.broadcastRoom(room, Message{ID: rmiNotifyChat, Body: noticeRow("Searching for an opponent room...")})
	l.matchmake()
	return nil
}

func (l *Lobby) rankedCancel(session *Session, _ Message) error {
	if room := sessionRoom(session); room != nil {
		l.cancelRanked(room, "the leader cancelled")
	}
	return session.SendPlain(Message{ID: rmiAnswerMatchCancelOK})
}

// rankedStart is the client's "start now" while registered: try to pair at
// once.
func (l *Lobby) rankedStart(session *Session, _ Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerRankedStartOK}); err != nil {
		return err
	}
	l.matchmake()
	return nil
}

// cancelRanked takes a room out of the queue and clears its players'
// "searching" state.
func (l *Lobby) cancelRanked(room *Room, why string) {
	if !l.queue.remove(room.Number) {
		return
	}
	l.logger.Info(fmt.Sprintf("ranked: room %d left the queue (%s)", room.Number, why))
	l.broadcastRoom(room, Message{ID: rmiNotifyMatchCancel})
}

func (l *Lobby) matchWaitRow(waited time.Duration) []byte {
	waiting, running := l.rankedCounts()
	body := appendUint32(appendUint32(nil, waiting), running)
	secs := waited / time.Second
	if secs > 0xFFFF {
		secs = 0xFFFF
	}
	return appendUint16(body, uint16(secs))
}

func (l *Lobby) rankedCounts() (uint32, uint32) {
	waiting := uint32(len(l.queue.snapshot()))
	running := uint32(0)
	for _, room := range l.rooms.List() {
		if room.IsRanked() && l.matches.isLive(room.Number) {
			running++
		}
	}
	return waiting, running
}

func (l *Lobby) rankedLoop() {
	ticker := time.NewTicker(rankedTick)
	defer ticker.Stop()
	for range ticker.C {
		safely(l.logger, "ranked queue", func() {
			l.matchmake()
			for _, entry := range l.queue.snapshot() {
				if room, ok := l.rooms.Find(entry.room); ok {
					l.broadcastRoom(room, Message{ID: rmiNotifyMatchWait, Body: l.matchWaitRow(time.Since(entry.since))})
				} else {
					l.queue.remove(entry.room)
				}
			}
		})
	}
}

func (l *Lobby) mapMode(room *Room) int {
	if l.catalog == nil {
		return 0
	}
	return l.catalog.Maps[room.MapIndex].MapMode
}

// matchmake starts every pair rankedPairs finds.
func (l *Lobby) matchmake() {
	for _, pair := range l.rankedPairs() {
		l.queue.remove(pair[0].Number)
		l.queue.remove(pair[1].Number)
		l.startRanked(pair[0], pair[1])
	}
}

// rankedPairs pairs the longest-waiting rooms that play the same mode and fit
// together; the first room of a pair hosts. Rooms that closed leave the queue.
func (l *Lobby) rankedPairs() [][2]*Room {
	entries := l.queue.snapshot()
	used := map[uint16]bool{}
	var pairs [][2]*Room
	for i, a := range entries {
		if used[a.room] {
			continue
		}
		host, ok := l.rooms.Find(a.room)
		if !ok {
			l.queue.remove(a.room)
			continue
		}
		for _, b := range entries[i+1:] {
			if used[b.room] {
				continue
			}
			guest, ok := l.rooms.Find(b.room)
			if !ok {
				continue
			}
			if l.mapMode(host) != l.mapMode(guest) || len(host.Members())+len(guest.Members()) > rankedMaxUsers {
				continue
			}
			used[a.room], used[b.room] = true, true
			pairs = append(pairs, [2]*Room{host, guest})
			break
		}
	}
	return pairs
}

// startRanked moves guest's players into host as team 2 (host's own players
// become team 1), closes guest and starts the match in host.
func (l *Lobby) startRanked(host, guest *Room) {
	l.logger.Info(fmt.Sprintf("ranked: room %d meets room %d on %s", host.Number, guest.Number, host.MapName))
	for _, u := range host.Members() {
		host.forceTeam(u.ID, 1)
	}
	total := len(host.Members()) + len(guest.Members())
	host.mu.Lock()
	if int(host.MaxUsers) < total {
		host.MaxUsers = uint8(total)
	}
	host.mu.Unlock()

	for _, s := range l.sessions.InRoom(guest.Number) {
		player, ok := resolvePlayer(s)
		if !ok {
			continue
		}
		guest.RemoveUser(sessionRoomUser(s))
		setSessionRoom(s, nil)
		_ = s.SendPlain(Message{ID: rmiNotifyMatchCancel})
		if !l.seatPlayer(s, player, host, 2) {
			l.logger.Error(fmt.Sprintf("ranked: no seat for %s in room %d", player.Name, host.Number))
		}
	}
	l.rooms.Close(guest.Number)

	l.broadcastRoom(host, Message{ID: rmiNotifyMatchCancel})
	l.broadcastRoom(host, Message{ID: rmiSendRoomUserList, Body: roomUserList(host.Members())})
	l.broadcastRoom(host, Message{ID: rmiNotifyTeamList, Body: teamList(host.Members())})
	l.broadcastRoom(host, Message{ID: rmiNotifyChat, Body: noticeRow("Ranked opponent found. The match is starting.")})

	host.SetRanked(true)
	for _, s := range l.sessions.InRoom(host.Number) {
		if sessionRoomUser(s) == host.LeaderID {
			if err := l.beginMatch(s, host); err != nil {
				l.logger.Error(fmt.Sprintf("ranked: start room %d: %v", host.Number, err))
			}
			return
		}
	}
	l.logger.Error(fmt.Sprintf("ranked: room %d has no leader session to host", host.Number))
}

// forceTeam moves a seat to a team without the balance check.
func (r *Room) forceTeam(id uint32, team uint8) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.Users {
		if r.Users[i].ID == id {
			r.Users[i].Team = team
		}
	}
}
