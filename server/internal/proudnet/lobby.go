package proudnet

import (
	"fmt"
	"strings"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"
)

const (
	rmiRequestLobbyJoin  uint16 = 0x8AAD
	rmiAnswerLobbyJoin   uint16 = 0x8B11
	rmiNotifyOpenMapList uint16 = 0x8D2B

	rmiRequestLobbyLeave uint16 = 0x8AAE
	rmiAnswerLobbyLeave  uint16 = 0x8B13

	rmiRequestLobbyList uint16 = 0x8AAF
	rmiAnswerLobbyList  uint16 = 0x8B15
	rmiSendLobbyList    uint16 = 0x8B17

	rmiRequestRoomJoin uint16 = 0x8CA2

	rmiRequestRoomList        uint16 = 0x8AB0
	rmiRequestRefreshRoomList uint16 = 0x8AB3
	rmiAnswerRoomList         uint16 = 0x8B18
	rmiSendRoomList           uint16 = 0x8B1A

	rmiRequestClanRoomList uint16 = 0x8AB1
	rmiAnswerClanRoomList  uint16 = 0x8B22
	rmiSendClanRoomList    uint16 = 0x8B24

	rmiRequestLobbyUserList uint16 = 0x8AB2
	rmiAnswerLobbyUserList  uint16 = 0x8B28
	rmiSendLobbyUserList    uint16 = 0x8B2A
)

type Lobby struct {
	logger  logger.Interface
	catalog *catalog.Catalog
	players *services.PlayerService
	clans   *services.ClanService
	// eventPickup is the item an in-match event pickup grants (0 = none).
	eventPickup uint32
	// eventDrop is the event item matches drop (NotifyInGameItem).
	eventDrop EventDrop
	// hits records a RequestHitCount report (Progression.recordHitCount).
	hits       Handler
	rooms      *RoomRegistry
	sessions   *SessionRegistry
	gameHost   string
	gamePort   uint16
	tickets    *matchTickets
	matches    *matchSessions
	welcome    string
	audit      *auditLog
	queue      *rankedQueue
	pveTickets bool
	dedis      *DediPool
	// after schedules delayed work (time.AfterFunc; tests replace it).
	after   func(time.Duration, func())
	gradeOf func(models.Player) uint8
	events  *Events
}

// UseDedicated hands new matches to free dedicated servers in pool.
// UseGrades sets how a player's account grade (GM = manager) is decided for
// their match row.
func (l *Lobby) UseGrades(f func(models.Player) uint8) { l.gradeOf = f }

// UseEvents makes match pay include the running events' bonuses.
func (l *Lobby) UseEvents(e *Events) { l.events = e }

func (l *Lobby) UseDedicated(pool *DediPool) {
	l.dedis = pool
	if pool != nil {
		pool.onLost = l.dediLost
	}
}

// dediLost: the dedicated server hosting room's match went away (crashed,
// lost its connection or disconnected) before the match ended. Nobody can
// carry the match on, so it is broken off like a listen host leaving.
func (l *Lobby) dediLost(room *Room, server *Session) {
	l.matches.forget(server) // the players are told; the dead server is not
	if room.Dedicated && room.InMatch() {
		l.breakMatch(room, "its dedicated server went away")
	}
}

// UseHitRecords has hit count reports saved to the player's record.
func (l *Lobby) UseHitRecords(p *Progression) { l.hits = p.recordHitCount }

// UseClans lets matches count toward clan records.
func (l *Lobby) UseClans(clans *services.ClanService) { l.clans = clans }

func NewLobby(logger logger.Interface, gameCatalog *catalog.Catalog, players *services.PlayerService, rooms *RoomRegistry) *Lobby {
	return &Lobby{
		eventDrop: DefaultEventDrop, logger: logger, catalog: gameCatalog, players: players, rooms: rooms, tickets: newMatchTickets(), matches: newMatchSessions(), queue: newRankedQueue()}
}

func (l *Lobby) Register(server *Server) {
	l.sessions = server.Sessions()
	l.gameHost, l.gamePort = server.host, server.port
	server.OnRelease(l.releaseMatchSession)
	server.Handle(rmiRequestLobbyJoin, l.join)
	server.Handle(rmiRequestLobbyLeave, l.leave)
	server.Handle(rmiRequestLobbyList, l.lobbyList)
	server.Handle(rmiRequestRoomList, l.roomList)
	server.Handle(rmiRequestClanRoomList, l.clanRoomList)
	server.Handle(rmiRequestLobbyUserList, l.userList)
	server.Handle(rmiRequestRoomCreate, l.createRoom)
	server.Handle(rmiRequestRoomLeave, l.leaveRoom)
	server.Handle(rmiRequestRoomReady, l.ready)
	server.Handle(rmiRequestRoomSetting, l.roomSetting)
	server.Handle(rmiRequestTeamChange, l.teamChange)
	server.Handle(rmiRequestQuickJoin, l.quickJoin)
	l.registerGameModes(server)
	l.registerRanked(server)
	l.registerInvites(server)
	go l.lobbyBroadcastLoop()

	server.Handle(rmiRequestRoomJoin, l.joinRoom)
	server.Handle(rmiRequestGameStart, l.gameStart)
	server.Handle(rmiAnswerConnectServer, l.connectServer)
	server.Handle(rmiRequestMatchStart, l.matchStart)
	server.Handle(rmiRequestLoadPercent, l.loadPercent)
	server.Handle(rmiRequestLoadComplete, l.loadComplete)
	server.Handle(rmiRequestTimeStart, l.timeStart)
	server.Handle(rmiRequestBeginRound, l.beginRound)
	server.Handle(rmiRequestCheckRespawn, l.checkRespawn)
	server.Handle(rmiRequestRespawnInstant, l.checkRespawnInstant)
	server.Handle(rmiRequestRespawn, l.respawn)
	server.Handle(rmiRequestDeath, l.death)
	server.Handle(rmiRequestTimeOut, l.timeOut)
	server.Handle(rmiRequestDediUserPing, l.dediUserPing)
	server.Handle(rmiRequestHitCount, l.hitCount)
	server.Handle(rmiRequestRoomGameLeave, l.matchLeave)
	server.Handle(rmiRequestGameLeave, l.matchLeave)
	server.Handle(rmiRequestUserEquip, l.userEquip)
	server.Handle(rmiRequestChangeWeapon, l.changeWeapon)
	server.Handle(rmiRequestRefreshRoomList, l.refreshRoomList)
}

func (l *Lobby) join(session *Session, msg Message) error {
	l.logger.Info(fmt.Sprintf("lobby: join body=%x", msg.Body))
	if err := session.SendPlain(Message{ID: rmiAnswerLobbyJoin, Body: []byte{1}}); err != nil {
		return err
	}
	clanPresence(session, rmiClanNotifyJoinLobby, 1)
	if err := session.SendPlain(Message{ID: rmiNotifyOpenMapList, Body: l.openMapList()}); err != nil {
		return err
	}
	if err := session.SendPlain(Message{ID: rmiNotifyModeMapList, Body: modeMapList(l.modeMapCounts())}); err != nil {
		return err
	}
	if l.welcome == "" {
		return nil
	}
	return session.SendPlain(Message{ID: rmiNotifyChat, Body: noticeRow(l.welcome)})
}

// SetWelcomeNotice sets the server notice shown to everyone entering the lobby.
func (l *Lobby) SetWelcomeNotice(text string) {
	l.welcome = strings.TrimSpace(text)
}

func (l *Lobby) leave(session *Session, _ Message) error {
	return session.SendPlain(Message{ID: rmiAnswerLobbyLeave})
}

func (l *Lobby) lobbyList(session *Session, _ Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerLobbyList}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiSendLobbyList, Body: empty})
}

func (l *Lobby) roomList(session *Session, _ Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerRoomList}); err != nil {
		return err
	}

	rooms := l.rooms.List()
	body := EncodeVarInt(len(rooms))
	for _, room := range rooms {
		body = append(body, roomInfo(room)...)
	}
	l.logger.Info(fmt.Sprintf("lobby: advertising %d open room(s)", len(rooms)))
	return session.SendPlain(Message{ID: rmiSendRoomList, Body: body})
}

func (l *Lobby) clanRoomList(session *Session, _ Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerClanRoomList}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiSendClanRoomList, Body: empty})
}

func (l *Lobby) openMapList() []byte {
	maps := l.catalog.OpenMaps()
	l.logger.Info(fmt.Sprintf("lobby: advertising %d open map(s)", len(maps)))

	body := EncodeVarInt(len(maps))
	for _, info := range maps {
		body = appendUint16(body, uint16(info.MapIndex))
		body = append(body, 1) // isOpen
	}
	return body
}
