package proudnet

import (
	"fmt"
	"strings"

	"go-service-template/internal/services"
)

// 0xA419 RequestChangeClanName [str name] -> 0xA624, or 0xA625 [u32]; every
//
//	member then gets 0xA626 NotifyClanName [str name].
//
// 0xA415 RequestSearchMaster   [str name] -> 0xA61C (same list as clan search)
//
//	or 0xA61D [u32].
//
// 0xA428 RequestLoginClanRecord (empty)    -> 0xA651.
const (
	rmiAnswerChangeClanNameOK   uint16 = 0xA624
	rmiAnswerChangeClanNameFail uint16 = 0xA625
	rmiNotifyClanName           uint16 = 0xA626
	rmiAnswerSearchMasterOK     uint16 = 0xA61C
	rmiAnswerSearchMasterFail   uint16 = 0xA61D
	rmiAnswerLoginClanRecordOK  uint16 = 0xA651
)

func (c *Clan) registerRename(server *Server) {
	server.Handle(rmiRequestChangeClanName, c.rename)
	server.Handle(rmiRequestSearchClanMaster, c.searchMaster)
	server.Handle(rmiRequestLoginClanRecord, func(session *Session, _ Message) error {
		return session.SendPlain(Message{ID: rmiAnswerLoginClanRecordOK})
	})
}

func (c *Clan) rename(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("clan rename before authentication")
	}
	name, _, err := ReadProudString(msg.Body, 0)
	if err != nil {
		return failWith(session, rmiAnswerChangeClanNameFail, err)
	}
	name = strings.TrimSpace(name)
	if c.words != nil && !c.words.NicknameAllowed(name) {
		c.logger.Info(fmt.Sprintf("clan: rename to %q refused, banned word", name))
		return session.SendPlain(Message{ID: rmiAnswerChangeClanNameFail, Body: appendUint32(nil, reasonInvalidClanName)})
	}
	if _, owns := c.players.FindConsumable(player, services.FunctionClanNameChange); !owns {
		c.logger.Info(fmt.Sprintf("clan: %s has no Clan Name Change item", player.Name))
		return session.SendPlain(Message{ID: rmiAnswerChangeClanNameFail, Body: appendUint32(nil, reasonNotCarrying)})
	}
	ctx, cancel := context5s()
	defer cancel()
	clan, err := c.clans.Rename(ctx, player, name)
	if err != nil {
		c.logger.Info(fmt.Sprintf("clan: %s rename to %q refused: %v", player.Name, name, err))
		return failWith(session, rmiAnswerChangeClanNameFail, err)
	}
	c.logger.Info(fmt.Sprintf("clan: %q is now %q", player.ClanName, clan.Name))
	for _, member := range clan.Members {
		for _, s := range c.sessions.Sessions(member.SteamID) {
			if p, ok := resolvePlayer(s); ok {
				p.ClanName = clan.Name
				updatePlayer(s, p)
			}
		}
	}
	if err := session.SendPlain(Message{ID: rmiAnswerChangeClanNameOK}); err != nil {
		return err
	}
	c.broadcast(clan, Message{ID: rmiNotifyClanName, Body: WriteProudString(nil, clan.Name)})
	return c.spendConsumable(session, player, services.FunctionClanNameChange)
}

func (c *Clan) searchMaster(session *Session, msg Message) error {
	name, _, err := ReadProudString(msg.Body, 0)
	if err != nil {
		return failWith(session, rmiAnswerSearchMasterFail, err)
	}
	ctx, cancel := context5s()
	defer cancel()
	clans, err := c.clans.SearchByMaster(ctx, name)
	if err != nil {
		return failWith(session, rmiAnswerSearchMasterFail, err)
	}
	return session.SendPlain(Message{ID: rmiAnswerSearchMasterOK, Body: clanInfoList(clans)})
}
