package proudnet

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"
)

// 0x9539 SendReport [str target][u8 reason][str text]: a player reporting
// another. Reports are appended to reports.jsonl next to the server for an
// admin to read; mute and ban are applied from this machine through
// /admin/mute and /admin/ban.
//
// 0x75D7 NotifyUserSilence [u8] tells a client it is muted.
// 0x7576 SendKickServer (empty) disconnects a client.
const (
	rmiSendReport     uint16 = 0x9539
	rmiSendKickServer uint16 = 0x7576
	reportsFile              = "reports.jsonl"
)

var ErrUnknownPlayer = errors.New("no player with that name")

type Moderation struct {
	players  *services.PlayerService
	logger   logger.Interface
	sessions *SessionRegistry
	mu       sync.Mutex
	path     string
	// gameChat takes 0x9539 when it arrives on a match connection, where it
	// is ChatGameC2S::RequestGameAll rather than a report.
	gameChat Handler
}

// UseGameChat routes in-match 0x9539 to chat.
func (m *Moderation) UseGameChat(h Handler) { m.gameChat = h }

func NewModeration(players *services.PlayerService, logger logger.Interface) *Moderation {
	return &Moderation{players: players, logger: logger, path: reportsFile}
}

func (m *Moderation) Register(server *Server) {
	m.sessions = server.Sessions()
	server.Handle(rmiSendReport, m.report)
}

type report struct {
	At       time.Time `json:"at"`
	Reporter string    `json:"reporter"`
	Target   string    `json:"target"`
	Reason   uint8     `json:"reason"`
	Text     string    `json:"text"`
}

func (m *Moderation) report(session *Session, msg Message) error {
	if sessionInMatch(session) && m.gameChat != nil {
		return m.gameChat(session, msg)
	}
	player, ok := resolvePlayer(session)
	if !ok {
		m.logger.Info(fmt.Sprintf("report: 0x9539 on a connection with no player (an in-match chat line that lost its match?) body=%x", truncateHex(msg.Body)))
		return nil
	}
	target, next, err := ReadProudString(msg.Body, 0)
	if err != nil || next >= len(msg.Body) {
		m.logger.Info(fmt.Sprintf("report: malformed body=%x", msg.Body))
		return nil
	}
	reason := msg.Body[next]
	text, _, _ := ReadProudString(msg.Body, next+1)
	r := report{At: time.Now().UTC(), Reporter: player.Name, Target: strings.TrimSpace(target), Reason: reason, Text: text}
	m.logger.Info(fmt.Sprintf("report: %s reported %s (reason %d): %s", r.Reporter, r.Target, r.Reason, r.Text))

	line, _ := json.Marshal(r)
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := os.OpenFile(m.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		m.logger.Error("report: " + err.Error())
		return nil
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// Mute silences (or unsilences) a player by character name.
func (m *Moderation) Mute(name string, on bool) error {
	ctx, cancel := context5s()
	defer cancel()
	player, found, err := m.players.FindByName(ctx, strings.TrimSpace(name))
	if err != nil {
		return err
	}
	if !found {
		return ErrUnknownPlayer
	}
	if err := m.players.SetSilenced(ctx, player.SteamID, on); err != nil {
		return err
	}
	for _, session := range m.sessions.Sessions(player.SteamID) {
		if cached, ok := resolvePlayer(session); ok {
			cached.Silenced = on
			updatePlayer(session, cached)
		}
		_ = session.SendPlain(Message{ID: rmiNotifyUserSilence, Body: []byte{boolByte(on)}})
	}
	m.logger.Info(fmt.Sprintf("moderation: %s muted=%t", player.Name, on))
	return nil
}

// Ban bans or unbans a player by character name (the /admin/ban endpoint):
// on is a permanent ban.
func (m *Moderation) Ban(name string, on bool) error {
	if !on {
		_, err := m.Unban(name)
		return err
	}
	_, err := m.BanPlayer(name, models.Ban{Reason: "banned from the server PC (/admin/ban)", By: "server PC"})
	return err
}

// BanPlayer bans a player's Steam account (ban.Until zero = permanent) and
// drops them if they are online. ban.At is filled in.
func (m *Moderation) BanPlayer(name string, ban models.Ban) (models.Player, error) {
	ctx, cancel := context5s()
	defer cancel()
	player, found, err := m.players.FindByName(ctx, strings.TrimSpace(name))
	if err != nil {
		return models.Player{}, err
	}
	if !found {
		return models.Player{}, ErrUnknownPlayer
	}
	if ban.At.IsZero() {
		ban.At = time.Now()
	}
	if err := m.players.SetBan(ctx, player.SteamID, &ban); err != nil {
		return models.Player{}, err
	}
	for _, session := range m.sessions.Sessions(player.SteamID) {
		_ = session.SendPlain(banNoticeMessage(ban))
		if err := session.SendPlain(Message{ID: rmiSendKickServer}); err != nil {
			session.Close()
			continue
		}
		time.AfterFunc(kickDeliveryGrace, session.Close)
	}
	m.logger.Info(fmt.Sprintf("moderation: %s (%s) banned %s by %s", player.Name, player.SteamID, ban.Describe(), ban.By))
	return player, nil
}

// NotifyNotice reaches ServerInfo_AS before the client's terminal error
// popup. The marker lets the HUD keep this targeted notice for that popup.
const banNoticePrefix = "[[FEAR-BAN]] "

func banNoticeMessage(ban models.Ban) Message {
	text := banNoticePrefix + "You are permanently banned."
	if !ban.Permanent() {
		text = banNoticePrefix + "You are banned until " + ban.Until.UTC().Format("2006-01-02 15:04 MST") + "."
	}
	if reason := strings.TrimSpace(ban.Reason); reason != "" {
		text += " The reason given is " + reason
	}
	// The native chat handler stores the text in a 200-wide-character
	// buffer, including its terminator.
	remaining := 199
	for i, ch := range text {
		remaining--
		if ch > 0xffff {
			remaining--
		}
		if remaining < 0 || ch == 0 {
			text = text[:i]
			break
		}
	}
	return Message{ID: rmiNotifyNotice, Body: WriteProudString(nil, text)}
}

// Unban lifts a player's ban.
func (m *Moderation) Unban(name string) (models.Player, error) {
	ctx, cancel := context5s()
	defer cancel()
	player, found, err := m.players.FindByName(ctx, strings.TrimSpace(name))
	if err != nil {
		return models.Player{}, err
	}
	if !found {
		return models.Player{}, ErrUnknownPlayer
	}
	if err := m.players.SetBan(ctx, player.SteamID, nil); err != nil {
		return models.Player{}, err
	}
	m.logger.Info(fmt.Sprintf("moderation: %s (%s) unbanned", player.Name, player.SteamID))
	return player, nil
}
