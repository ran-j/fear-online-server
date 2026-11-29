package proudnet

import "fmt"

// PvE tickets. When enabled (PVE_TICKETS=1), starting a PvE map costs every
// player one use of an "Operation Plan" (PVE_Ticket, FunctionIndex 1701).
// The start is refused, naming who has none, if anyone lacks one. The
// client's own ticket counter fields are never written by this build, so the
// count shows as the item's stack in the inventory.

// UsePvETickets turns the ticket requirement on or off.
func (l *Lobby) UsePvETickets(on bool) { l.pveTickets = on }

// SetAuditLog sets where match and payout records are appended ("" = off).
func (l *Lobby) SetAuditLog(path string) { l.audit = newAuditLog(path) }

func (l *Lobby) isPvE(room *Room) bool {
	if l.catalog == nil {
		return false
	}
	info, ok := l.catalog.Maps[room.MapIndex]
	return ok && info.PlayPvE && !info.PlayNormal
}

func (l *Lobby) usesScenarioRoster(room *Room) bool {
	return l.isPvE(room) || l.mapMode(room) == mapModeRunaway
}

// singleRoster: wait rooms that list one team only. The scenario room does,
// and so does the Soul King room (its player panel has no second list, and
// OutGame.WaitRoom.PlayerListPanel shows team 1 there): a player seated on
// team 2 was in the room but not on anybody's screen.
func (l *Lobby) singleRoster(room *Room) bool {
	return l.usesScenarioRoster(room) || l.mapMode(room) == mapModeGhost
}

// chargePvETickets takes a ticket from every seated player of a PvE room and
// returns the names of those who had none (charging nobody in that case).
func (l *Lobby) chargePvETickets(room *Room) []string {
	if !l.pveTickets || !l.isPvE(room) || l.players == nil {
		return nil
	}
	ctx, cancel := context5s()
	defer cancel()
	users := room.Members()
	var missing []string
	for _, u := range users {
		if ok, err := l.players.HasPvETicket(ctx, u.SteamID); err != nil || !ok {
			missing = append(missing, u.Name)
		}
	}
	if len(missing) > 0 {
		return missing
	}
	for _, u := range users {
		player, spent, err := l.players.SpendPvETicket(ctx, u.SteamID)
		if err != nil {
			l.logger.Error(fmt.Sprintf("lobby: charge PvE ticket of %s: %v", u.Name, err))
			continue
		}
		for _, session := range l.sessions.Sessions(u.SteamID) {
			updatePlayer(session, player)
			_ = pushSpent(session, spent)
		}
	}
	return nil
}
