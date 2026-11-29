package proudnet

import (
	"encoding/binary"
	"fmt"
)

// Clan page text boxes and room invitations to clan members.
//
//	0xA41A RequestUpdateNotice [str] -> 0xA627 OK / 0xA628 [u32]; members get 0xA629 NotifyNotice [str]
//	0xA41B RequestUpdateIntro  [str] -> 0xA62A OK / 0xA62B [u32]; members get 0xA62C NotifyIntro [str]
//	0xA426 RequestInviteRoom   [u16 member id] -> 0xA643 [u16] / 0xA644 [u32];
//	       the member gets 0xA645 SendInviteRoom [u16 inviter's member id][Room::Invite]
//
// The notice and introduction are also part of every clan info row.
const (
	rmiRequestClanUpdateNotice uint16 = 0xA41A
	rmiRequestClanUpdateIntro  uint16 = 0xA41B
	rmiAnswerClanNoticeOK      uint16 = 0xA627
	rmiAnswerClanNoticeFail    uint16 = 0xA628
	rmiNotifyClanNotice        uint16 = 0xA629
	rmiAnswerClanIntroOK       uint16 = 0xA62A
	rmiAnswerClanIntroFail     uint16 = 0xA62B
	rmiNotifyClanIntro         uint16 = 0xA62C

	rmiRequestClanInviteRoom uint16 = 0xA426
	rmiAnswerClanInviteOK    uint16 = 0xA643
	rmiAnswerClanInviteFail  uint16 = 0xA644
	rmiSendClanInviteRoom    uint16 = 0xA645
)

// 0xA411 RequestLogin -> 0xA605 AnswerLoginSuccess [u8 inClan]. ZNetwork reads
// the byte: 1 makes the client ask for its clan record (0xA428) next, 0 skips
// to the next step of the login chain. An empty body cannot be unmarshalled,
// so the answer used to be dropped.
const (
	rmiRequestClanLogin  uint16 = 0xA411
	rmiAnswerClanLoginOK uint16 = 0xA605
)

func (c *Clan) clanLogin(session *Session, _ Message) error {
	player, _ := resolvePlayer(session)
	return session.SendPlain(Message{ID: rmiAnswerClanLoginOK, Body: []byte{boolByte(player.ClanName != "")}})
}

func (c *Clan) registerExtras(server *Server) {
	server.Handle(rmiRequestClanLogin, c.clanLogin)
	server.Handle(rmiRequestClanUpdateNotice, func(s *Session, m Message) error {
		return c.updateText(s, m, "notice", rmiAnswerClanNoticeOK, rmiAnswerClanNoticeFail, rmiNotifyClanNotice)
	})
	server.Handle(rmiRequestClanUpdateIntro, func(s *Session, m Message) error {
		return c.updateText(s, m, "intro", rmiAnswerClanIntroOK, rmiAnswerClanIntroFail, rmiNotifyClanIntro)
	})
	server.Handle(rmiRequestClanInviteRoom, c.inviteToRoom)
}

func (c *Clan) updateText(session *Session, msg Message, field string, ok, fail, notify uint16) error {
	player, authed := resolvePlayer(session)
	if !authed {
		return fmt.Errorf("clan %s before authentication", field)
	}
	text, _, err := ReadProudString(msg.Body, 0)
	if err != nil {
		return failWith(session, fail, err)
	}
	if c.words != nil {
		text = c.words.Mask(text) // same banned-word masking as chat
	}
	ctx, cancel := c.context()
	defer cancel()
	clan, err := c.clans.UpdateText(ctx, player, field, text)
	if err != nil {
		c.logger.Info(fmt.Sprintf("clan: %s %s refused: %v", player.Name, field, err))
		return failWith(session, fail, err)
	}
	c.logger.Info(fmt.Sprintf("clan: %s updated %q %s", player.Name, clan.Name, field))
	if err := session.SendPlain(Message{ID: ok}); err != nil {
		return err
	}
	c.broadcast(clan, Message{ID: notify, Body: WriteProudString(nil, text)})
	return nil
}

func (c *Clan) inviteToRoom(session *Session, msg Message) error {
	refuse := func(why string, reason uint32) error {
		player, _ := resolvePlayer(session)
		c.logger.Info(fmt.Sprintf("clan: %s room invite refused: %s", player.Name, why))
		return session.SendPlain(Message{ID: rmiAnswerClanInviteFail, Body: appendUint32(nil, reason)})
	}
	player, authed := resolvePlayer(session)
	if !authed || len(msg.Body) < 2 {
		return refuse("bad request", reasonBadState)
	}
	memberID := binary.LittleEndian.Uint16(msg.Body)
	room := sessionRoom(session)
	if room == nil {
		return refuse("not in a room", reasonNotInGame)
	}
	ctx, cancel := c.context()
	defer cancel()
	clan, found, err := c.clans.Find(ctx, player.ClanName)
	if err != nil || !found {
		return refuse("not in a clan", reasonClanNotFound)
	}
	inviter, isMember := clan.Member(player.SteamID)
	if !isMember {
		return refuse("not a member", reasonNotClanMember)
	}
	var target string
	for _, member := range clan.Members {
		if member.MemberID == memberID {
			target = member.SteamID
		}
	}
	if target == "" || target == player.SteamID {
		return refuse("no such member", reasonInviteNoMember)
	}
	if !c.sessions.IsOnline(target) {
		return refuse("member offline", reasonInviteOffline)
	}
	c.logger.Info(fmt.Sprintf("clan: %s invited member %d to room %d", player.Name, memberID, room.Number))
	if err := session.SendPlain(Message{ID: rmiAnswerClanInviteOK, Body: appendUint16(nil, memberID)}); err != nil {
		return err
	}
	c.sendTo(target, Message{ID: rmiSendClanInviteRoom, Body: append(appendUint16(nil, inviter.MemberID), roomInvite(room)...)})
	return nil
}
