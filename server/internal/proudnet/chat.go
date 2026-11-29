package proudnet

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"
)

// The general chat block. Every request ends with a bool the client reads from a
// UI toggle; the notify carries the speaker plus a type byte.
//
//	0x9471 RequestAll    [ProudString text][u8 flag]            -> 0x94DA / 0x94DB [u32]
//	0x9472 RequestClan   [ProudString text][u8 flag]            -> 0x94DC / 0x94DD [u32]
//	0x9473 RequestUser   [ProudString to][ProudString text][u8]  -> 0x94DE / 0x94DF [u32]
//	0x94D5 NotifyChat    [ProudString speaker][ProudString text][u8 type][u8 flag]
const (
	rmiRequestChatClan uint16 = 0x9472

	rmiAnswerChatAllOK    uint16 = 0x94DA
	rmiAnswerChatAllFail  uint16 = 0x94DB
	rmiAnswerChatClanOK   uint16 = 0x94DC
	rmiAnswerChatClanFail uint16 = 0x94DD
	rmiAnswerChatUserOK   uint16 = 0x94DE
	rmiAnswerChatUserFail uint16 = 0x94DF

	rmiNotifyChat   uint16 = 0x94D5
	rmiNotifyNotice uint16 = 0x94D6 // [str] "[GM]" chat line + notice banner

	// In-match chat travels on the match connection (ChatGameC2S):
	// 0x9539 RequestGameAll / 0x953A RequestGameTeam [str text][u8 flag]
	// -> 0x959F / 0x95A1, broadcast 0x959D / 0x959E [str speaker][str text][u8 type][u8 flag].
	// 0x9539 is also ReportC2S::SendReport on the lobby connection.
	rmiRequestGameChatAll  uint16 = 0x9539
	rmiRequestGameChatTeam uint16 = 0x953A
	rmiNotifyGameChatAll   uint16 = 0x959D
	rmiNotifyGameChatTeam  uint16 = 0x959E
	rmiAnswerGameChatAll   uint16 = 0x959F
	rmiAnswerGameChatTeam  uint16 = 0x95A1

	// The type byte of a chat row is the client's Enum.ChatType (mp.gfx):
	// it picks the line's tag, colour and filter tab. A player's line sent as
	// type 0 is drawn as a system message, with "System" for its speaker.
	// chatTypeDefault (system) is for the server's own in-match lines.
	chatTypeDefault byte = 0
	chatTypeAll     byte = 1
	chatTypeTeam    byte = 2
	chatTypeWhisper byte = 3
	chatTypeClan    byte = 4
	chatTypeGM      byte = 6 // Enum.ChatType.nCHATTYPE_SERVER: notices
)

type Chat struct {
	words    *catalog.WordFilter
	players  *services.PlayerService
	clans    *services.ClanService
	logger   logger.Interface
	sessions *SessionRegistry
	limiter  *chatLimiter
	commands *Commands
	// matchPeers lists the match connections sharing a session's match; set
	// by UseMatches so in-game chat reaches the other players.
	matchPeers func(*Session) []*Session
	// noTeams reports a room whose mode has no teams (Free for All, Gun
	// Game). Its HUD only offers the team chat tab, so there team chat is
	// everybody's chat.
	noTeams func(*Room) bool
}

func NewChat(players *services.PlayerService, clans *services.ClanService, words *catalog.WordFilter, logger logger.Interface) *Chat {
	return &Chat{players: players, clans: clans, words: words, logger: logger, limiter: newChatLimiter(time.Now)}
}

// noticeSpeaker is the name server notices are shown under.
const noticeSpeaker = "[Server]"

func noticeRow(text string) []byte {
	return notifyChatRow(noticeSpeaker, text, chatTypeGM, 0)
}

// Announce pushes a server notice to everyone online as NotifyNotice 0x94D6
// [str]: the client shows it as a "[GM]" chat line and in the notice banner.
// The stock client's own GM notice sender is an empty stub, so notices only
// ever come from the server (admin endpoint or a GM's /notice).
func (c *Chat) Announce(text string) int {
	text = strings.TrimSpace(text)
	if text == "" || c.sessions == nil {
		return 0
	}
	if len(text) > maxChatLength {
		text = text[:maxChatLength]
	}
	c.logger.Info("chat [notice] " + text)
	sent := 0
	for _, steamID := range c.sessions.Online() {
		if err := c.sessions.SendPlain(steamID, Message{ID: rmiNotifyNotice, Body: WriteProudString(nil, text)}); err == nil {
			sent++
		}
	}
	return sent
}

// chatLimiter refuses a speaker who sends more than chatBurst lines inside
// chatWindow, or repeats the same line inside chatRepeatWindow.
const (
	chatBurst        = 5
	chatWindow       = 5 * time.Second
	chatRepeatWindow = 3 * time.Second
)

type chatLimiter struct {
	mu   sync.Mutex
	now  func() time.Time
	seen map[string]*chatHistory
}

type chatHistory struct {
	sent     []time.Time
	lastText string
	lastAt   time.Time
}

func newChatLimiter(now func() time.Time) *chatLimiter {
	return &chatLimiter{now: now, seen: make(map[string]*chatHistory)}
}

func (l *chatLimiter) allow(speaker, text string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	h := l.seen[speaker]
	if h == nil {
		h = &chatHistory{}
		l.seen[speaker] = h
	}
	kept := h.sent[:0]
	for _, at := range h.sent {
		if now.Sub(at) < chatWindow {
			kept = append(kept, at)
		}
	}
	h.sent = kept
	if len(h.sent) >= chatBurst {
		return false
	}
	if strings.EqualFold(text, h.lastText) && now.Sub(h.lastAt) < chatRepeatWindow {
		return false
	}
	h.sent = append(h.sent, now)
	h.lastText, h.lastAt = text, now
	return true
}

func (c *Chat) Register(server *Server) {
	c.sessions = server.Sessions()
	server.Handle(rmiRequestChatAll, c.all)
	server.Handle(rmiRequestChatClan, c.clan)
	server.Handle(rmiRequestChatUser, c.whisper)
	server.Handle(rmiRequestGameChatTeam, c.gameTeam)
}

// UseMatches lets in-game chat find the other players of a match.
func (c *Chat) UseMatches(lobby *Lobby) {
	c.matchPeers = func(session *Session) []*Session {
		room := sessionRoom(session)
		if room == nil {
			return nil
		}
		return lobby.matches.in(room.Number)
	}
	c.noTeams = func(room *Room) bool { return individualMode(lobby.mapMode(room)) }
}

// notifyChatRow builds Common::Standard::Chat::Info.
func notifyChatRow(speaker, text string, chatType, flag byte) []byte {
	body := WriteProudString(nil, speaker)
	body = WriteProudString(body, text)
	return append(body, chatType, flag)
}

// all is room chat inside a room and lobby chat outside one. A line starting
// with "/" is a command and goes no further.
func (c *Chat) all(session *Session, msg Message) error {
	player, text, flag, ok := c.parse(session, msg, 0)
	if !ok {
		return c.refuse(session, rmiAnswerChatAllFail, reasonBadState)
	}

	if err := session.SendPlain(Message{ID: rmiAnswerChatAllOK}); err != nil {
		return err
	}
	if c.commands != nil && c.commands.run(session, player, text) {
		c.logger.Info(fmt.Sprintf("chat [command] %s: %s", player.Name, text))
		return nil
	}

	row := Message{ID: rmiNotifyChat, Body: notifyChatRow(player.Name, text, chatTypeAll, flag)}
	if room := sessionRoom(session); room != nil {
		c.logger.Info(fmt.Sprintf("chat [room %d] %s: %s", room.Number, player.Name, text))
		for _, peer := range c.sessions.InRoom(room.Number) {
			_ = peer.SendPlain(row)
		}
		return nil
	}
	c.logger.Info(fmt.Sprintf("chat [lobby] %s: %s", player.Name, text))
	for _, steamID := range c.sessions.Online() {
		for _, peer := range c.sessions.Sessions(steamID) {
			if sessionRoom(peer) == nil {
				_ = peer.SendPlain(row)
			}
		}
	}
	return nil
}

// GameAll is in-match chat to everyone (0x9539 on a match connection).
func (c *Chat) GameAll(session *Session, msg Message) error {
	return c.game(session, msg, false)
}

func (c *Chat) gameTeam(session *Session, msg Message) error {
	return c.game(session, msg, true)
}

func (c *Chat) game(session *Session, msg Message, team bool) error {
	answer, notify := rmiAnswerGameChatAll, rmiNotifyGameChatAll
	if team {
		answer, notify = rmiAnswerGameChatTeam, rmiNotifyGameChatTeam
	}
	player, text, flag, ok := c.parse(session, msg, 0)
	if !ok {
		c.logger.Info(fmt.Sprintf("chat: in-match line 0x%04x refused (no player on the connection, or see above) body=%x", msg.ID, truncateHex(msg.Body)))
		return session.SendPlain(Message{ID: answer + 1, Body: appendUint32(nil, reasonBadState)})
	}
	if err := session.SendPlain(Message{ID: answer}); err != nil {
		return err
	}
	if c.commands != nil && c.commands.run(session, player, text) {
		return nil
	}
	room := sessionRoom(session)
	if room == nil || c.matchPeers == nil {
		c.logger.Info(fmt.Sprintf("chat: in-match line from %s dropped, the connection is in no match", player.Name))
		return nil
	}
	kind := chatTypeAll
	if team && c.noTeams != nil && c.noTeams(room) {
		team, notify = false, rmiNotifyGameChatAll
	}
	if team {
		kind = chatTypeTeam
	}
	myTeam := uint8(0)
	if seat, seated := room.Member(sessionRoomUser(session)); seated {
		myTeam = seat.Team
	}
	c.logger.Info(fmt.Sprintf("chat [match %d team=%t] %s: %s", room.Number, team, player.Name, text))
	row := Message{ID: notify, Body: notifyChatRow(player.Name, text, kind, flag)}
	for _, peer := range c.matchPeers(session) {
		if team {
			if seat, seated := room.Member(sessionRoomUser(peer)); !seated || seat.Team != myTeam {
				continue
			}
		}
		_ = peer.SendPlain(row)
	}
	return nil
}

// clan is the chat block's own route into clan chat, separate from 0xA427.
func (c *Chat) clan(session *Session, msg Message) error {
	player, text, flag, ok := c.parse(session, msg, 0)
	if !ok {
		return c.refuse(session, rmiAnswerChatClanFail, reasonBadState)
	}
	if player.ClanName == "" {
		return c.refuse(session, rmiAnswerChatClanFail, reasonNotClanMember)
	}

	ctx, cancel := context5s()
	defer cancel()
	clan, found, err := c.clans.Find(ctx, player.ClanName)
	if err != nil || !found {
		return c.refuse(session, rmiAnswerChatClanFail, reasonClanNotFound)
	}

	if err := session.SendPlain(Message{ID: rmiAnswerChatClanOK}); err != nil {
		return err
	}
	c.logger.Info(fmt.Sprintf("chat [%s] %s: %s", clan.Name, player.Name, text))

	row := notifyChatRow(player.Name, text, chatTypeClan, flag)
	for _, member := range clan.Members {
		c.push(member.SteamID, Message{ID: rmiNotifyChat, Body: row})
	}
	return nil
}

func (c *Chat) whisper(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("whisper before authentication")
	}
	target, next, err := ReadProudString(msg.Body, 0)
	if err != nil {
		c.logger.Info(fmt.Sprintf("chat: malformed whisper body=%x: %v", msg.Body, err))
		return c.refuse(session, rmiAnswerChatUserFail, reasonBadState)
	}
	text, flag, ok := readChatLine(msg.Body, next)
	if !ok {
		return c.refuse(session, rmiAnswerChatUserFail, reasonBadState)
	}
	if player.Silenced || !c.limiter.allow(player.SteamID, text) {
		c.logger.Info(fmt.Sprintf("chat: %s whisper dropped (muted or too fast)", player.Name))
		return c.refuse(session, rmiAnswerChatUserFail, reasonBadState)
	}
	text = c.words.Mask(text)

	ctx, cancel := context5s()
	defer cancel()
	recipient, found, err := c.players.FindByName(ctx, strings.TrimSpace(target))
	if err != nil || !found || !c.sessions.IsOnline(recipient.SteamID) {
		c.logger.Info(fmt.Sprintf("chat: %s whispered %q, who is not around", player.Name, target))
		return c.refuse(session, rmiAnswerChatUserFail, reasonUserNotFound)
	}

	if err := session.SendPlain(Message{ID: rmiAnswerChatUserOK}); err != nil {
		return err
	}
	c.logger.Info(fmt.Sprintf("chat [whisper] %s -> %s: %s", player.Name, recipient.Name, text))

	row := notifyChatRow(player.Name, text, chatTypeWhisper, flag)
	c.push(recipient.SteamID, Message{ID: rmiNotifyChat, Body: row})
	return session.SendPlain(Message{ID: rmiNotifyChat, Body: row})
}

// parse reads the shared [ProudString text][u8 flag] tail every chat request
// ends with.
func (c *Chat) parse(session *Session, msg Message, offset int) (models.Player, string, byte, bool) {
	player, ok := resolvePlayer(session)
	if !ok {
		return models.Player{}, "", 0, false
	}
	text, flag, ok := readChatLine(msg.Body, offset)
	if !ok {
		c.logger.Info(fmt.Sprintf("chat: malformed body=%x", msg.Body))
		return models.Player{}, "", 0, false
	}
	if player.Silenced {
		c.logger.Info(fmt.Sprintf("chat: %s is muted, line dropped", player.Name))
		return models.Player{}, "", 0, false
	}
	if !c.limiter.allow(player.SteamID, text) {
		c.logger.Info(fmt.Sprintf("chat: %s is sending too fast, line dropped", player.Name))
		return models.Player{}, "", 0, false
	}
	return player, c.words.Mask(text), flag, true
}

func readChatLine(body []byte, offset int) (string, byte, bool) {
	text, next, err := ReadProudString(body, offset)
	if err != nil {
		return "", 0, false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", 0, false
	}
	if len(text) > maxChatLength {
		text = text[:maxChatLength]
	}

	flag := byte(0)
	if next < len(body) {
		flag = body[next]
	}
	return text, flag, true
}

func (c *Chat) refuse(session *Session, id uint16, reason uint32) error {
	return session.SendPlain(Message{ID: id, Body: appendUint32(nil, reason)})
}

func (c *Chat) push(steamID string, msg Message) {
	if err := c.sessions.SendPlain(steamID, msg); err != nil {
		c.logger.Error(fmt.Sprintf("chat: push to %s: %v", steamID, err))
	}
}
