package proudnet

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/services"
)

// Chat commands. The stock client's GM senders (Send_GM_KICK_USER,
// Send_GM_NOTICE_MESSAGE, Send_GM_BAN_USER, ...) are empty stubs and its
// room UI has no kick button, so leader and GM tools are typed into ordinary
// chat. A line starting with "/" is a command: it is never broadcast, and the
// answer goes back to the speaker only, as a server notice line.
//
//	everyone      /help  /challenges  /rename <name> (uses a Nickname Change item)
//	room leader   /kick <name>          (removes the player from the room)
//	GM            /kick <name>          (anywhere: drops them from the server)
//	              /notice <text>  /mute <name> [off]
//	              /ban <name> <days> <reason>   (days -1 = permanent)  /ban <name> off
//	              /bans [name]  who is banned, time served and time left
//	              /give <name> <itemIndex>  /point <name> <n>  /cash <name> <n>
//	              /giveall <name> weapons|characters
//	              /exp <name> <n>  /where <name>  /gm list
//	owner         /gm add <name>  /gm remove <name>
//
// Owners are the GM_STEAM_IDS (and GM_NAMES) in the server's environment. They
// can add and remove other GMs in game; those are saved to GM_FILE.
type Commands struct {
	lobby      *Lobby
	chat       *Chat
	moderation *Moderation
	gms        *gmRoster
	friends    *Friends
}

func (c *Commands) UseFriends(friends *Friends) { c.friends = friends }

// rmiSendKickRoom (empty) makes the client leave its room by itself: its stub
// sends RoomC2S::RequestLeave 0x8CA3, which leaveRoom handles.
const rmiSendKickRoom uint16 = 0x7578

func NewCommands(lobby *Lobby, chat *Chat, moderation *Moderation, gmNames, gmSteamIDs []string) *Commands {
	c := &Commands{lobby: lobby, chat: chat, moderation: moderation, gms: newGMRoster(gmNames, gmSteamIDs)}
	if chat != nil {
		chat.commands = c
	}
	return c
}

func (c *Commands) IsGM(player models.Player) bool {
	return c.gms.isGM(player.SteamID, player.Name)
}

// Grade is the account grade sent in NotifyUserGrade.
func (c *Commands) Grade(player models.Player) uint8 {
	if c.IsGM(player) {
		return userGradeManager
	}
	return userGradeNormal
}

// UseGMFile loads the in-game-added GMs from path and saves changes there.
func (c *Commands) UseGMFile(path string) error {
	return c.gms.load(path)
}

// commandCaller is who typed a command: a player in game, or the admin
// panel's console (session nil, owner rights).
type commandCaller struct {
	session *Session
	player  models.Player
	gm      bool
	owner   bool
	say     func(string)
}

func (k commandCaller) console() bool { return k.session == nil }

// run handles a command line and reports whether it was one.
func (c *Commands) run(session *Session, player models.Player, text string) bool {
	if !strings.HasPrefix(text, "/") {
		return false
	}
	return c.exec(commandCaller{
		session: session,
		player:  player,
		gm:      c.IsGM(player),
		owner:   c.gms.isOwner(player.SteamID),
		say:     func(line string) { c.tell(session, line) },
	}, text)
}

// Console runs a command line for the admin panel with owner rights and
// returns the answer lines. by names the panel user in the audit log. The
// leading "/" is optional.
func (c *Commands) Console(by, text string) []string {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		text = "/" + text
	}
	var lines []string
	c.exec(commandCaller{
		player: models.Player{Name: by},
		gm:     true,
		owner:  true,
		say:    func(line string) { lines = append(lines, line) },
	}, text)
	if len(lines) == 0 {
		lines = []string{"(no answer)"}
	}
	return lines
}

func (c *Commands) exec(k commandCaller, text string) bool {
	fields := strings.Fields(text[1:])
	if len(fields) == 0 {
		return true
	}
	verb, args := strings.ToLower(fields[0]), fields[1:]
	session, player, gm := k.session, k.player, k.gm
	reply := func(format string, a ...interface{}) { k.say(fmt.Sprintf(format, a...)) }
	if k.console() {
		switch verb {
		case "rename", "nick", "name", "challenges", "challenge":
			reply("/%s is for players in game.", verb)
			return true
		}
	}

	switch verb {
	case "help", "?":
		reply("Commands: /challenges, /rename <name> (uses a Nickname Change), /kick <name> (room leader), /exit (in a match: get off a turret you are stuck on)")
		reply("Gun Game and King of the Hill are modes on the Create Room screen; the room options can switch mode without leaving the room.")
		reply("King of the Hill: hold the blue zone alone for 1 point a second, first team to 250 wins. The zone moves every minute.")
		if gm {
			reply("GM: /notice <text>, /kick <name>, /mute <name> [off], /ban <name> <days|-1> <reason>, /ban <name> off, /bans [name], /give <name> <item>, /point|/cash|/exp <name> <n>, /where <name>, /gm list")
			reply("GM: /giveall <name> weapons|characters (permanent gear)")
		}
		if k.owner {
			reply("Owner: /gm add <name>, /gm remove <name>")
		}
	case "rename", "nick", "name":
		if len(args) < 1 {
			reply("Usage: /rename <new name>  (uses one Nickname Change item)")
			return true
		}
		reply("%s", c.rename(session, player, gm, args[0]))
	case "challenges", "challenge":
		for _, line := range challengeReport(c.lobby.players.Challenges(player)) {
			reply("%s", line)
		}
	case "exit", "unstuck", "stuck", "out":
		reply("%s", c.turretExit(k, args))
	case "kick":
		if len(args) < 1 {
			reply("Usage: /kick <name>")
			return true
		}
		reply("%s", c.kick(session, player, gm, args[0]))
	case "notice":
		if !gm {
			return k.denied()
		}
		n := c.chat.Announce(strings.TrimSpace(strings.TrimPrefix(text[1:], fields[0])))
		reply("Notice sent to %d players.", n)
	case "mute":
		if !gm {
			return k.denied()
		}
		if len(args) < 1 {
			reply("Usage: /mute <name> [off]")
			return true
		}
		on := !(len(args) > 1 && strings.EqualFold(args[1], "off"))
		if err := c.moderation.Mute(args[0], on); err != nil {
			reply("mute %s failed: %v", args[0], err)
			return true
		}
		reply("mute %s: %t", args[0], on)
	case "ban":
		if !gm {
			return k.denied()
		}
		reply("%s", c.ban(k, args))
	case "bans":
		if !gm {
			return k.denied()
		}
		for _, line := range c.bans(args) {
			reply("%s", line)
		}
	case "give", "point", "cash", "exp":
		if !gm {
			return k.denied()
		}
		reply("%s", c.give(verb, args))
	case "giveall":
		if !gm {
			return k.denied()
		}
		reply("%s", c.giveAll(args))
	case "where":
		if !gm {
			return k.denied()
		}
		if len(args) < 1 {
			reply("Usage: /where <name>")
			return true
		}
		reply("%s", c.where(args[0]))
	case "gm":
		if !gm {
			return k.denied()
		}
		reply("%s", c.gm(k, args))
	default:
		reply("Unknown command /%s. Type /help.", verb)
	}
	return true
}

const banUsage = "Usage: /ban <name> <days> <reason>  (days -1 = permanent), or /ban <name> off"

// maxBanDays caps a timed ban; longer than this, use -1.
const maxBanDays = 3650

// parseBan reads "/ban <name> <days> <reason...>". The days may also come
// last ("/ban <name> <reason...> <days>"). days -1 is permanent.
func parseBan(args []string) (name string, days int, reason string, err error) {
	if len(args) < 2 {
		return "", 0, "", errors.New(banUsage)
	}
	name, rest := args[0], args[1:]
	if d, convErr := strconv.Atoi(rest[0]); convErr == nil {
		days, rest = d, rest[1:]
	} else if d, convErr := strconv.Atoi(rest[len(rest)-1]); convErr == nil {
		days, rest = d, rest[:len(rest)-1]
	} else {
		return "", 0, "", errors.New("Give the ban length in days (-1 for permanent). " + banUsage)
	}
	if days != -1 && (days < 1 || days > maxBanDays) {
		return "", 0, "", fmt.Errorf("The length must be 1 to %d days, or -1 for permanent.", maxBanDays)
	}
	reason = strings.TrimSpace(strings.Join(rest, " "))
	if reason == "" {
		return "", 0, "", errors.New("Give a reason. " + banUsage)
	}
	return name, days, reason, nil
}

// ban handles /ban. Owners cannot be banned in game, and only an owner can
// ban another GM.
func (c *Commands) ban(k commandCaller, args []string) string {
	caller := k.player
	if len(args) == 2 && strings.EqualFold(args[1], "off") {
		target, err := c.moderation.Unban(args[0])
		if err != nil {
			return fmt.Sprintf("Unban %s failed: %v", args[0], err)
		}
		c.lobby.audit.log("unban", map[string]interface{}{"by": caller.Name, "player": target.Name, "steam": target.SteamID})
		return fmt.Sprintf("%s is no longer banned.", target.Name)
	}
	name, days, reason, err := parseBan(args)
	if err != nil {
		return err.Error()
	}
	target, ok := c.find(name)
	if !ok {
		return fmt.Sprintf("No player named %s.", name)
	}
	switch {
	case target.SteamID == caller.SteamID:
		return "You cannot ban yourself."
	case c.gms.isOwner(target.SteamID):
		return fmt.Sprintf("%s is an owner (set in the server's .env) and cannot be banned in game.", target.Name)
	case c.IsGM(target) && !k.owner:
		return fmt.Sprintf("%s is a GM; only an owner can ban a GM.", target.Name)
	}
	ban := models.Ban{Reason: reason, By: caller.Name, At: time.Now()}
	if days > 0 {
		ban.Until = ban.At.Add(time.Duration(days) * 24 * time.Hour)
	}
	if _, err := c.moderation.BanPlayer(target.Name, ban); err != nil {
		return fmt.Sprintf("Ban %s failed: %v", target.Name, err)
	}
	c.lobby.audit.log("ban", map[string]interface{}{
		"by": caller.Name, "player": target.Name, "steam": target.SteamID,
		"days": days, "reason": reason, "until": ban.Until,
	})
	return fmt.Sprintf("%s is banned %s.", target.Name, ban.Describe())
}

// maxBanLines keeps /bans from flooding the chat box.
const maxBanLines = 12

// bans answers /bans: every ban, or one player's.
func (c *Commands) bans(args []string) []string {
	ctx, cancel := context5s()
	defer cancel()
	list, err := c.lobby.players.Bans(ctx)
	if err != nil {
		return []string{"Could not read the ban list: " + err.Error()}
	}
	now := time.Now()
	if len(args) > 0 {
		for _, p := range list {
			if strings.EqualFold(p.Name, args[0]) {
				return []string{banLine(p, now)}
			}
		}
		return []string{fmt.Sprintf("%s is not banned.", args[0])}
	}
	if len(list) == 0 {
		return []string{"Nobody is banned."}
	}
	sort.Slice(list, func(i, j int) bool { return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name) })
	lines := []string{fmt.Sprintf("%d banned:", len(list))}
	for i, p := range list {
		if i == maxBanLines {
			lines = append(lines, fmt.Sprintf("...and %d more (use /bans <name>).", len(list)-maxBanLines))
			break
		}
		lines = append(lines, banLine(p, now))
	}
	return lines
}

// banLine is one ban: how long it has run, how long is left, why and by whom.
func banLine(p models.Player, now time.Time) string {
	ban, active := p.ActiveBan(now)
	if p.BanInfo == nil {
		return fmt.Sprintf("%s: permanent (banned before reasons were recorded)", p.Name)
	}
	served := "served " + shortDuration(now.Sub(ban.At))
	by := ""
	if ban.By != "" {
		by = ", by " + ban.By
	}
	switch {
	case !active:
		return fmt.Sprintf("%s: ended, lifts within minutes (%s) - %s%s", p.Name, served, p.BanInfo.Reason, by)
	case ban.Permanent():
		return fmt.Sprintf("%s: permanent, %s - %s%s", p.Name, served, ban.Reason, by)
	default:
		total := shortDuration(ban.Until.Sub(ban.At))
		return fmt.Sprintf("%s: %s left of %s, %s - %s%s", p.Name, shortDuration(ban.Until.Sub(now)), total, served, ban.Reason, by)
	}
}

// shortDuration writes a span as "3d 4h", "5h 12m" or "40m".
func shortDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	days := int(d / (24 * time.Hour))
	hours := int(d % (24 * time.Hour) / time.Hour)
	minutes := int(d % time.Hour / time.Minute)
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

// StartBanExpiry lifts timed bans once they run out: now, then every
// interval. A player whose ban ended is also let in at their next login even
// between checks.
func (c *Commands) StartBanExpiry(interval time.Duration) {
	go func() {
		c.liftExpiredBans()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			c.liftExpiredBans()
		}
	}()
}

func (c *Commands) liftExpiredBans() {
	ctx, cancel := context5s()
	defer cancel()
	now := time.Now()
	lifted, err := c.lobby.players.LiftExpiredBans(ctx, now)
	if err != nil {
		c.lobby.logger.Error("bans: lift expired bans: " + err.Error())
	}
	for _, p := range lifted {
		served := ""
		if p.BanInfo != nil {
			served = shortDuration(p.BanInfo.Until.Sub(p.BanInfo.At))
		}
		c.lobby.logger.Info(fmt.Sprintf("bans: %s (%s) served their ban (%s) and may log in again", p.Name, p.SteamID, served))
		fields := map[string]interface{}{"player": p.Name, "steam": p.SteamID, "served": served}
		if p.BanInfo != nil {
			fields["reason"], fields["by"] = p.BanInfo.Reason, p.BanInfo.By
		}
		c.lobby.audit.log("ban_expired", fields)
	}
}

// gm manages the GM list: anyone who is a GM can list it, only owners change it.
func (c *Commands) gm(k commandCaller, args []string) string {
	caller := k.player
	sub := ""
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "", "list":
		names, owners := c.gms.list()
		if len(names) == 0 {
			return fmt.Sprintf("GMs: %d owner(s) from the server config, none added in game.", owners)
		}
		return fmt.Sprintf("GMs: %d owner(s) from the server config, plus %s.", owners, strings.Join(names, ", "))
	case "add", "remove":
	default:
		return "Usage: /gm list | /gm add <name> | /gm remove <name>"
	}
	if !k.owner {
		return "Only an owner (set in the server's .env) can add or remove GMs."
	}
	if len(args) < 2 {
		return fmt.Sprintf("Usage: /gm %s <name>", sub)
	}
	target, ok := c.find(args[1])
	if !ok {
		return fmt.Sprintf("No player named %s.", args[1])
	}
	var changed bool
	var err error
	if sub == "add" {
		changed, err = c.gms.add(target.SteamID, target.Name)
	} else {
		changed, err = c.gms.remove(target.SteamID)
	}
	if err != nil {
		return fmt.Sprintf("Could not %s %s: %v", sub, target.Name, err)
	}
	if !changed {
		if sub == "add" {
			return fmt.Sprintf("%s is already a GM.", target.Name)
		}
		return fmt.Sprintf("%s is not a GM added in game.", target.Name)
	}
	c.lobby.audit.log("gm_"+sub, map[string]interface{}{"by": caller.Name, "player": target.Name, "steam": target.SteamID})
	c.lobby.logger.Info(fmt.Sprintf("gm: %s %s GM %s", caller.Name, map[bool]string{true: "made", false: "removed"}[sub == "add"], target.Name))
	news := "You are now a GM. Type /help for the commands."
	if sub == "remove" {
		news = "You are no longer a GM."
	}
	grade := c.Grade(target)
	c.pushTo(target.SteamID, func(s *Session) {
		c.tell(s, news)
		s.SendPlain(Message{ID: rmiNotifyUserGrade, Body: []byte{grade}})
	})
	if sub == "add" {
		return fmt.Sprintf("%s is now a GM.", target.Name)
	}
	return fmt.Sprintf("%s is no longer a GM.", target.Name)
}

func (k commandCaller) denied() bool {
	k.say("That command is for GMs.")
	return true
}

func (c *Commands) tell(session *Session, line string) {
	id := rmiNotifyChat
	if sessionInMatch(session) {
		id = rmiNotifyGameChatAll
	}
	_ = session.SendPlain(Message{ID: id, Body: noticeRow(line)})
}

func (c *Commands) find(name string) (models.Player, bool) {
	ctx, cancel := context5s()
	defer cancel()
	player, found, err := c.lobby.players.FindByName(ctx, name)
	return player, err == nil && found
}

// kick removes a player from the caller's room (leader or GM), or, for a GM
// whose target is elsewhere, from the server.
func (c *Commands) kick(session *Session, caller models.Player, gm bool, name string) string {
	// The admin panel (session nil) has no room: its kicks drop from the server.
	if room := sessionRoomOrNil(session); room != nil {
		if target, seated := room.MemberByName(name); seated {
			if !gm && sessionRoomUser(session) != room.LeaderID {
				return "Only the room leader can kick."
			}
			if target.SteamID == caller.SteamID {
				return "You cannot kick yourself."
			}
			if c.lobby.matches.isLive(room.Number) {
				return "Wait for the match to end before kicking."
			}
			c.lobby.KickFromRoom(room, target)
			return fmt.Sprintf("%s was kicked from the room.", target.Name)
		}
	}
	if !gm {
		return fmt.Sprintf("%s is not in your room.", name)
	}
	target, ok := c.find(name)
	if !ok {
		return fmt.Sprintf("No player named %s.", name)
	}
	sessions := c.lobby.sessions.Sessions(target.SteamID)
	if len(sessions) == 0 {
		return fmt.Sprintf("%s is not online.", target.Name)
	}
	for _, s := range sessions {
		_ = s.SendPlain(Message{ID: rmiSendKickServer})
		s.Close()
	}
	c.lobby.logger.Info(fmt.Sprintf("gm: %s kicked %s from the server", caller.Name, target.Name))
	return fmt.Sprintf("%s was kicked from the server.", target.Name)
}

func (c *Commands) give(verb string, args []string) string {
	if len(args) < 2 {
		return fmt.Sprintf("Usage: /%s <name> <amount>", verb)
	}
	amount, err := strconv.ParseUint(args[1], 10, 64)
	if err != nil || amount == 0 {
		return "The amount must be a positive number."
	}
	target, ok := c.find(args[0])
	if !ok {
		return fmt.Sprintf("No player named %s.", args[0])
	}
	ctx, cancel := context5s()
	defer cancel()
	players := c.lobby.players
	switch verb {
	case "give":
		if _, known := players.Catalog().Items[uint32(amount)]; !known {
			return fmt.Sprintf("Item %d is not in GameItem.csv.", amount)
		}
		updated, grant, err := players.GrantItems(ctx, target.SteamID, []uint32{uint32(amount)})
		if err != nil {
			return "Give failed: " + err.Error()
		}
		c.pushTo(target.SteamID, func(s *Session) { updatePlayer(s, updated); _ = pushGrant(s, updated, grant, players.ItemFunctionType) })
	case "point", "cash":
		var point, cash uint64
		if verb == "point" {
			point = amount
		} else {
			cash = amount
		}
		updated, err := players.GiveCurrency(ctx, target.SteamID, point, cash)
		if err != nil {
			return "Failed: " + err.Error()
		}
		c.pushTo(target.SteamID, func(s *Session) {
			updatePlayer(s, updated)
			_ = s.SendPlain(Message{ID: rmiSendPoint, Body: uint64LE(updated.Point)})
			_ = s.SendPlain(Message{ID: rmiSendCash, Body: uint64LE(updated.Cash)})
		})
	case "exp":
		updated, grant, err := players.GiveExp(ctx, target.SteamID, amount)
		if err != nil {
			return "Failed: " + err.Error()
		}
		c.pushTo(target.SteamID, func(s *Session) { updatePlayer(s, updated); _ = pushGrant(s, updated, grant, players.ItemFunctionType) })
	}
	c.lobby.audit.log("gm_give", map[string]interface{}{"what": verb, "amount": amount, "to": target.Name})
	return fmt.Sprintf("Gave %s %d to %s.", verb, amount, target.Name)
}

func (c *Commands) giveAll(args []string) string {
	const usage = "Usage: /giveall <name> weapons|characters"
	if len(args) != 2 {
		return usage
	}
	category := strings.ToLower(args[1])
	var group int
	switch category {
	case "weapons":
		group = catalog.ItemGroupWeapon
	case "characters":
		group = catalog.ItemGroupCharacter
	default:
		return usage
	}
	target, ok := c.find(args[0])
	if !ok {
		return fmt.Sprintf("No player named %s.", args[0])
	}
	ctx, cancel := context5s()
	defer cancel()
	players := c.lobby.players
	updated, grant, err := players.GrantMissingPermanentGear(ctx, target.SteamID, group)
	if err != nil {
		return "Give failed: " + err.Error()
	}
	if len(grant.New) == 0 {
		return fmt.Sprintf("%s already owns all permanent %s.", target.Name, category)
	}
	c.pushTo(target.SteamID, func(s *Session) {
		updatePlayer(s, updated)
		_ = pushGrant(s, updated, grant, players.ItemFunctionType)
	})
	c.lobby.audit.log("gm_giveall", map[string]interface{}{"category": category, "count": len(grant.New), "to": target.Name})
	return fmt.Sprintf("Gave %d permanent %s to %s.", len(grant.New), category, target.Name)
}

// turretExit asks the match's dedicated server to take a player off the
// turret they operate: the caller ("/exit" typed in the match), or for a GM
// or the admin panel the named player ("/exit <name>").
func (c *Commands) turretExit(k commandCaller, args []string) string {
	target := k.session
	who := "you"
	if len(args) > 0 {
		if !k.gm {
			return "Type /exit on its own while you are in the match."
		}
		player, ok := c.find(args[0])
		if !ok {
			return fmt.Sprintf("No player named %s.", args[0])
		}
		target, who = nil, player.Name
		for _, s := range c.lobby.sessions.Sessions(player.SteamID) {
			if sessionInMatch(s) {
				target = s
			}
		}
	}
	if target == nil || !sessionInMatch(target) {
		if len(args) > 0 {
			return fmt.Sprintf("%s is not in a match.", who)
		}
		return "/exit works while you are in a match."
	}
	room := sessionRoom(target)
	seat := sessionWireSeat(target)
	if room == nil || seat == 0 || !room.Dedicated {
		return "This match has no dedicated server to ask."
	}
	c.lobby.kothTellDedi(room, dediCmdTurretExit, seat)
	c.lobby.logger.Info(fmt.Sprintf("game: room %d turret exit asked for seat %d (%s)", room.Number, seat, who))
	if len(args) > 0 {
		return fmt.Sprintf("Asked the match server to take %s off the turret.", who)
	}
	return "If you are on a turret, you are being taken off it."
}

func (c *Commands) pushTo(steamID string, fn func(*Session)) {
	for _, s := range c.lobby.sessions.Sessions(steamID) {
		fn(s)
	}
}

func (c *Commands) where(name string) string {
	target, ok := c.find(name)
	if !ok {
		return fmt.Sprintf("No player named %s.", name)
	}
	sessions := c.lobby.sessions.Sessions(target.SteamID)
	if len(sessions) == 0 {
		return fmt.Sprintf("%s is offline.", target.Name)
	}
	for _, s := range sessions {
		if room := sessionRoom(s); room != nil {
			state := "waiting"
			if c.lobby.matches.isLive(room.Number) {
				state = "in a match"
			}
			return fmt.Sprintf("%s is in room %d (%s), %s.", target.Name, room.Number, room.MapName, state)
		}
	}
	return fmt.Sprintf("%s is in the lobby.", target.Name)
}

// KickFromRoom sends a seated player out of a room and keeps them out. The
// client leaves by itself on SendKickRoom; if it has not after a few seconds
// the seat is freed anyway.
func (l *Lobby) KickFromRoom(room *Room, target RoomUser) {
	room.Ban(target.SteamID)
	l.logger.Info(fmt.Sprintf("lobby: room %d kicks %s", room.Number, target.Name))
	var kicked []*Session
	for _, s := range l.sessions.InRoom(room.Number) {
		if sessionRoomUser(s) == target.ID {
			kicked = append(kicked, s)
			_ = s.SendPlain(Message{ID: rmiSendKickRoom})
		}
	}
	l.broadcastRoom(room, Message{ID: rmiNotifyChat, Body: noticeRow(target.Name + " was kicked from the room.")})
	time.AfterFunc(5*time.Second, func() {
		if _, still := room.Member(target.ID); !still {
			return
		}
		for _, s := range kicked {
			if sessionRoom(s) == room {
				_ = l.leaveRoom(s, Message{})
				return
			}
		}
		_, _, empty := room.RemoveUser(target.ID)
		if empty {
			l.rooms.Close(room.Number)
			return
		}
		l.broadcastRoom(room, Message{ID: rmiSendRoomUserList, Body: roomUserList(room.Members())})
	})
}

// rename changes the caller's name. The client has no working rename of its
// own (ZNetwork's Send_HANGAR_NICKNAME_CHANGE is an empty stub), so this is
// how a Nickname Change item gets used. GMs rename without one.
func (c *Commands) rename(session *Session, player models.Player, gm bool, name string) string {
	players := c.lobby.players
	name = strings.TrimSpace(name)
	if !validName(name) {
		return fmt.Sprintf("Names are %d-%d characters with no spaces.", minNameLength, maxNameLength)
	}
	if !gm {
		if _, owns := players.FindConsumable(player, services.FunctionNicknameChange); !owns {
			return "You need a Nickname Change item to rename."
		}
	}
	ctx, cancel := context5s()
	defer cancel()
	if other, taken, err := players.FindByName(ctx, name); err != nil {
		return "Rename failed: " + err.Error()
	} else if taken && other.SteamID != player.SteamID {
		return fmt.Sprintf("%q is already taken.", name)
	}
	renamed, err := players.Rename(ctx, player.SteamID, name)
	switch {
	case errors.Is(err, services.ErrNameTaken):
		return fmt.Sprintf("%q is already taken.", name)
	case errors.Is(err, services.ErrNameNotAllowed):
		return "That name is not allowed."
	case err != nil:
		return "Rename failed: " + err.Error()
	}
	updatePlayer(session, renamed)
	if c.chat != nil && c.chat.clans != nil {
		if err := c.chat.clans.RenameMember(ctx, renamed, renamed.Name); err != nil {
			c.lobby.logger.Error(fmt.Sprintf("rename: clan roster for %s: %v", renamed.Name, err))
		}
	}
	_ = session.SendPlain(Message{ID: rmiNotifyCharacter, Body: notifyCharacter(renamed)})
	if !gm {
		updated, spent, err := players.SpendConsumable(ctx, player.SteamID, services.FunctionNicknameChange)
		if err == nil {
			updatePlayer(session, updated)
			if spent.UsedUp {
				_ = session.SendPlain(Message{ID: rmiSendDeleteItem, Body: appendUint16(nil, spent.Serial)})
			} else {
				_ = session.SendPlain(Message{ID: rmiSendItemValue, Body: itemValueRow(spent.Remaining)})
			}
		}
	}
	if renamed.Name != player.Name {
		c.friends.PlayerRenamed(renamed)
	}
	return fmt.Sprintf("You are now %s. Rejoin the lobby to refresh your room name.", renamed.Name)
}
