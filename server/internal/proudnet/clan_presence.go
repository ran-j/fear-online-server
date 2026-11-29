package proudnet

import (
	"fmt"

	"go-service-template/internal/models"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"
)

// Clan presence events, sent to a player's online clanmates. The u16 is the
// player's MemberID in the clan.
//
//	0xA646 NotifyLogIn       [u16]
//	0xA647 NotifyLogOut      [u16]
//	0xA648 NotifyJoinChannel [u16][u8 channel]
//	0xA649 NotifyJoinLobby   [u16][u8 lobby]
//	0xA64A NotifyJoinRoom    [u16][u16 room]
//	0xA64B NotifyGameStart   [u16]
//	0xA64C NotifyGameEnd     [u16]
const (
	rmiClanNotifyLogIn       uint16 = 0xA646
	rmiClanNotifyLogOut      uint16 = 0xA647
	rmiClanNotifyJoinChannel uint16 = 0xA648
	rmiClanNotifyJoinLobby   uint16 = 0xA649
	rmiClanNotifyJoinRoom    uint16 = 0xA64A
	rmiClanNotifyGameStart   uint16 = 0xA64B
	rmiClanNotifyGameEnd     uint16 = 0xA64C
)

type ClanPresence struct {
	clans    *services.ClanService
	sessions *SessionRegistry
	logger   logger.Interface
}

func NewClanPresence(clans *services.ClanService, logger logger.Interface) *ClanPresence {
	return &ClanPresence{clans: clans, logger: logger}
}

// UseClanPresence turns on clan presence events for this server.
func (s *Server) UseClanPresence(p *ClanPresence) {
	p.sessions = s.sessions
	s.presence = p
}

func presenceOf(session *Session) *ClanPresence {
	if session == nil || session.server == nil {
		return nil
	}
	return session.server.presence
}

// Friend presence events are the same seven, from the friend module, keyed
// by the player's FriendID in each recipient's own friend list:
//
//	0xA06D NotifyLogIn  0xA06E NotifyLogOut  0xA06F NotifyJoinChannel [u16][u8]
//	0xA070 NotifyJoinLobby [u16][u8]  0xA071 NotifyJoinRoom [u16][u16]
//	0xA072 NotifyGameStart  0xA073 NotifyGameEnd
var friendPresenceID = map[uint16]uint16{
	rmiClanNotifyLogIn:       0xA06D,
	rmiClanNotifyLogOut:      0xA06E,
	rmiClanNotifyJoinChannel: 0xA06F,
	rmiClanNotifyJoinLobby:   0xA070,
	rmiClanNotifyJoinRoom:    0xA071,
	rmiClanNotifyGameStart:   0xA072,
	rmiClanNotifyGameEnd:     0xA073,
}

// announceToFriends tells the player's online friends about a presence change.
func (p *ClanPresence) announceToFriends(player models.Player, id uint16, extra []byte) {
	friendID, ok := friendPresenceID[id]
	if !ok || p.sessions == nil {
		return
	}
	for _, friend := range player.Friends {
		for _, s := range p.sessions.Sessions(friend.SteamID) {
			if sessionInMatch(s) || sessionIsDedi(s) {
				continue
			}
			them, ok := resolvePlayer(s)
			if !ok {
				continue
			}
			for _, entry := range them.Friends {
				if entry.SteamID != player.SteamID {
					continue
				}
				body := append(appendUint16(nil, entry.FriendID), extra...)
				if err := s.SendPlain(Message{ID: friendID, Body: body}); err != nil && p.logger != nil {
					p.logger.Error(fmt.Sprintf("friend presence: push 0x%04x to %s: %v", friendID, them.Name, err))
				}
			}
		}
	}
}

// announce tells the player's online clanmates and friends about a presence
// change.
func (p *ClanPresence) announce(player models.Player, id uint16, extra []byte) {
	if p == nil {
		return
	}
	p.announceToFriends(player, id, extra)
	if p.clans == nil || player.ClanName == "" {
		return
	}
	ctx, cancel := context5s()
	defer cancel()
	clan, found, err := p.clans.Find(ctx, player.ClanName)
	if err != nil || !found {
		return
	}
	me, ok := clan.Member(player.SteamID)
	if !ok {
		return
	}
	body := append(appendUint16(nil, me.MemberID), extra...)
	for _, member := range clan.Members {
		if member.SteamID == player.SteamID {
			continue
		}
		if err := p.sessions.SendPlain(member.SteamID, Message{ID: id, Body: body}); err != nil && p.logger != nil {
			p.logger.Error(fmt.Sprintf("clan presence: push 0x%04x to %s: %v", id, member.Name, err))
		}
	}
}

// clanPresence sends one presence event for whoever owns session.
func clanPresence(session *Session, id uint16, extra ...byte) {
	p := presenceOf(session)
	if p == nil {
		return
	}
	player, ok := resolvePlayer(session)
	if !ok {
		return
	}
	go safely(p.logger, "clan presence", func() { p.announce(player, id, extra) })
}

// Clan member updates after a match, so clanmates' clan pages show the new
// level and record without being reopened:
//
//	0xA611 NotifyMemberLevel     [u16 member][u8 level]
//	0xA612 NotifyMemberPvPRecord [u16 member][6 x u32 win lose draw kill death headshot]
const (
	rmiNotifyMemberLevel      uint16 = 0xA611
	rmiNotifyMemberPvPRecord  uint16 = 0xA612
	rmiNotifyMemberClanRecord uint16 = 0xA613 // [u16 member][6 x u32], the member's clan record
)

// announceRecord sends the player's level and PvP record to the online
// members of their clan, the player included.
func (p *ClanPresence) announceRecord(player models.Player) {
	if p == nil || p.clans == nil || p.sessions == nil || player.ClanName == "" {
		return
	}
	ctx, cancel := context5s()
	defer cancel()
	clan, found, err := p.clans.Find(ctx, player.ClanName)
	if err != nil || !found {
		return
	}
	me, ok := clan.Member(player.SteamID)
	if !ok {
		return
	}
	wire := makeClanMemberWire(me, player, clanMemberPresence{})
	level := append(appendUint16(nil, me.MemberID), wire.Level)
	record := appendClanMemberRecord(appendUint16(nil, me.MemberID), wire.PvP)
	clanRecord := appendClanMemberRecord(appendUint16(nil, me.MemberID), wire.ClanRecord)
	for _, member := range clan.Members {
		for _, msg := range []Message{
			{ID: rmiNotifyMemberLevel, Body: level},
			{ID: rmiNotifyMemberPvPRecord, Body: record},
			{ID: rmiNotifyMemberClanRecord, Body: clanRecord},
		} {
			if err := p.sessions.SendPlain(member.SteamID, msg); err != nil && p.logger != nil {
				p.logger.Error(fmt.Sprintf("clan: push 0x%04x to %s: %v", msg.ID, member.Name, err))
			}
		}
	}
}
