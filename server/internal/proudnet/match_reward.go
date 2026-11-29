package proudnet

import (
	"fmt"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/services"
)

// 0x9222 NotifyUserRewardList: varint(count) then per seat
// Game::UserReward [u8 seat][u16 exp][u16 point][u32 item].
const rmiNotifyUserRewardList uint16 = 0x9222

// payMatch pays every seated player for the match that just ended and returns
// the reward list the results screen shows.
func (l *Lobby) payMatch(room *Room, users []RoomUser, winner byte) ([]byte, map[uint32]resultExtras) {
	extras := map[uint32]resultExtras{}
	pve := l.isPvE(room)
	mode := l.mapMode(room)
	runAway := mode == mapModeRunaway
	freeForAll := individualMode(mode)
	eventExp, eventPoint, _ := l.events.Bonus(room.MapIndex, uint8(mode), time.Now())

	var ladderExp map[uint32]uint64
	if room.GunGame() {
		ladderExp = gunGameExp(room, users)
	}

	body := EncodeVarInt(len(users))
	for index, user := range users {
		outcome := services.MatchOutcome{
			MapIndex:  room.MapIndex,
			Kills:     user.Score.Kills,
			Deaths:    user.Score.Deaths,
			Assists:   user.Score.Assists,
			Headshots: user.Score.Headshots,
			PvE:       pve,
			Ranked:    room.IsRanked(),
			Team:      user.Team,

			EventExp:   eventExp,
			EventPoint: eventPoint,
			FixedExp:   ladderExp[user.ID],
		}
		if pve {
			outcome.AIKills = user.Score.AIKills
			outcome.Contribution = user.Score.Contribution
		}
		switch {
		case pve && room.PvECleared():
			outcome.Result = services.MatchWin
		case pve:
			outcome.Result = services.MatchLose
		case winner == 0:
			outcome.Result = services.MatchDraw
		case freeForAll && int(winner) == index+1:
			outcome.Result = services.MatchWin
		case runAway && winner == pveTeamPlayers:
			// Run Away: every player is on the players' side, whatever
			// room team they sit on.
			outcome.Result = services.MatchWin
		case !runAway && !freeForAll && winner == user.Team:
			outcome.Result = services.MatchWin
		}

		exp, point, item, grant := l.payPlayer(room, user, outcome)
		extra := resultExtras{
			Exp: clampU16(exp), Point: clampU16(point),
			LevelUp: grant.LeveledUp(), Boost: grant.Boost, Event: grant.Event,
		}
		if grant.LevelTo != 0 {
			extra.Level = levelByte(models.Player{Level: grant.LevelTo})
		}
		extras[user.ID] = extra
		body = append(body, uint8(index+1))
		body = appendUint16(body, extra.Exp)
		body = appendUint16(body, extra.Point)
		body = appendUint32(body, item)
	}
	return body, extras
}

func (l *Lobby) payPlayer(room *Room, user RoomUser, outcome services.MatchOutcome) (uint64, uint64, uint32, services.Grant) {
	if user.SteamID == "" || l.players == nil {
		return 0, 0, 0, services.Grant{}
	}
	ctx, cancel := context5s()
	defer cancel()
	player, grant, err := l.players.FinishMatch(ctx, user.SteamID, outcome)
	if err != nil {
		l.logger.Error(fmt.Sprintf("game: pay %s: %v", user.Name, err))
		return 0, 0, 0, services.Grant{}
	}
	if l.clans != nil && !outcome.PvE && player.ClanName != "" {
		if err := l.clans.RecordMatch(ctx, player.ClanName, player.SteamID, clanRecordOf(outcome)); err != nil {
			l.logger.Error(fmt.Sprintf("game: clan record of %s (%s): %v", user.Name, player.ClanName, err))
		}
	}
	l.logger.Info(fmt.Sprintf("game: %s earned %d exp, %d point, item %d (level %d -> %d, boost exp %d%% point %d%% headshot %d%%)",
		user.Name, grant.Exp, grant.Point, grant.FirstItem, grant.LevelFrom, grant.LevelTo, grant.Boost.Exp, grant.Boost.Point, grant.Boost.HeadshotExp))
	for _, session := range l.sessions.Sessions(user.SteamID) {
		updatePlayer(session, player)
		if err := pushGrant(session, player, grant, l.players.ItemFunctionType); err != nil {
			l.logger.Error(fmt.Sprintf("game: reward push to %s: %v", user.Name, err))
		}
		pushChallengeClears(session, player, grant.Challenges)
		if row, ok := mapQuestInfo(player, uint16(room.MapIndex)); ok && !sessionInMatch(session) {
			_ = session.SendPlain(Message{ID: rmiNotifyMapQuestInfo, Body: row})
		}
	}
	for _, c := range grant.Challenges {
		l.logger.Info(fmt.Sprintf("game: %s completed challenge %s (medal %d)", user.Name, c.Name, c.Medal))
	}
	l.audit.log("match_pay", map[string]interface{}{
		"match": l.matches.id(room.Number), "player": user.Name, "steam": user.SteamID,
		"exp": grant.Exp, "point": grant.Point, "item": grant.FirstItem,
		"kills": outcome.Kills, "deaths": outcome.Deaths, "result": outcome.Result,
		"pve": outcome.PvE, "ranked": outcome.Ranked, "challenges": len(grant.Challenges),
	})
	return grant.Exp, grant.Point, grant.FirstItem, grant
}

func clampU16(v uint64) uint16 {
	if v > 0xFFFF {
		return 0xFFFF
	}
	return uint16(v)
}

// clanRecordOf is one PvP match as a clan record entry.
func clanRecordOf(o services.MatchOutcome) models.ClanRecord {
	r := models.ClanRecord{Kill: int32(o.Kills), Death: int32(o.Deaths)}
	switch o.Result {
	case services.MatchWin:
		r.Win = 1
	case services.MatchDraw:
		r.Draw = 1
	default:
		r.Lose = 1
	}
	return r
}
