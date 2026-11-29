package proudnet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"
)

// Wire formats below were read out of ZNetwork's proxies (client -> server)
// and stubs (server -> client); see docs/ZNETWORK_RMI_IDS.md for the id list.
const (
	// Character / profile tabs. Every Login* request has an empty body.
	rmiRequestCreateCharacter uint16 = 0x7596 // [str name]
	rmiRequestChangeName      uint16 = 0x7597 // [str name]
	rmiRequestSearchName      uint16 = 0x7598 // [str name]
	rmiRequestGuideClear      uint16 = 0x7599
	rmiRequestLoginLevel      uint16 = 0x759A
	rmiRequestLoginPVP        uint16 = 0x759B
	rmiRequestLoginPVE        uint16 = 0x759C
	rmiRequestLoginHit        uint16 = 0x759D
	rmiRequestLoginRank       uint16 = 0x759E

	rmiAnswerCreateCharacterOK   uint16 = 0x75C9
	rmiAnswerCreateCharacterFail uint16 = 0x75CA // [u32]
	rmiAnswerChangeNameOK        uint16 = 0x75CB // [str name]
	rmiAnswerChangeNameFail      uint16 = 0x75CC // [u32]
	rmiNotifyHit                 uint16 = 0x75CF // [u32 head][u32 arms][u32 body][u32 legs][u32 miss]
	rmiSendSearchUserInfo        uint16 = 0x75D1 // NotifyCharacter row + [u8 online]
	rmiAnswerSearchUserOK        uint16 = 0x75D3
	rmiAnswerSearchUserFail      uint16 = 0x75D4 // [u32]
	rmiNotifyUserSilence         uint16 = 0x75D7 // [u8]
	rmiAnswerGuideClearOK        uint16 = 0x75D9
	rmiAnswerLoginLevelOK        uint16 = 0x75DF
	rmiAnswerLoginPVPOK          uint16 = 0x75E1
	rmiAnswerLoginPVEOK          uint16 = 0x75E3
	rmiAnswerLoginHitOK          uint16 = 0x75E5
	rmiAnswerLoginRankOK         uint16 = 0x75E7 // [u32 rank][u32 players]
	rmiAnswerLoginRankFail       uint16 = 0x75E8 // [u32]

	// Currency refresh.
	rmiRequestGetPoint  uint16 = 0x75FA
	rmiAnswerGetPointOK uint16 = 0x762D // [u64]
	rmiRequestGetCash   uint16 = 0x765E
	rmiAnswerGetCashOK  uint16 = 0x7691 // [u64]

	// Buying CP ("AP") in the shop's Steam window. The client's
	// Steam.SendBuyAP(amount) sends RequestSteamInitTxn [u32 amount], shows a
	// "waiting for Steam" box and would wait for Steam's overlay; the box
	// closes on AnswerSteamFinalizeTxnSuccess (the client ignores its u32,
	// refreshes and calls the menu's OnFinalizeBuyAP). There is no Steam
	// billing behind this server, so the request is simply granted.
	rmiRequestSteamInitTxn       uint16 = 0x7661 // [u32 amount]
	rmiRequestSteamFinalizeTxn   uint16 = 0x7662 // [u8 authorized]
	rmiAnswerSteamFinalizeTxnOK  uint16 = 0x769A // [u32]
	rmiAnswerSteamFinalizeTxnBad uint16 = 0x769B // [u32 reason]

	// maxCPPerPurchase caps one request; the shop's packages are far smaller.
	maxCPPerPurchase = 100000

	// Missions and tutorial (module login 0x7725 -> 0x7757).
	rmiMissionRequestLogin    uint16 = 0x7725
	rmiRequestMissionStart    uint16 = 0x7726 // [u32 mission]
	rmiRequestMissionClear    uint16 = 0x7727 // [u32 mission][u8]
	rmiRequestTutorialOpen    uint16 = 0x7728
	rmiRequestTutorialClose   uint16 = 0x7729
	rmiRequestTutorialClear   uint16 = 0x772A
	rmiMissionAnswerLogin     uint16 = 0x7757
	rmiSendMissionDailyList   uint16 = 0x7759 // [count]{u32}
	rmiSendMissionList        uint16 = 0x775A // [count]{u32}
	rmiAnswerMissionStartOK   uint16 = 0x775C // [u32]
	rmiAnswerMissionStartFail uint16 = 0x775D // [u32 mission][u32 reason]
	rmiAnswerMissionClearOK   uint16 = 0x775E // [u32 mission][u8]
	rmiAnswerMissionClearFail uint16 = 0x775F // [u32 mission][u32 reason]
	rmiSendTutorialInfo       uint16 = 0x7760 // [u8 step]
	rmiAnswerTutorialOpenOK   uint16 = 0x7761
	rmiAnswerTutorialCloseOK  uint16 = 0x7763 // [u8]
	rmiAnswerTutorialClearOK  uint16 = 0x7765
	rmiNotifyAttendance       uint16 = 0x7767 // [u16 days][u8 paid today]

	// Quests (module login 0x7789 -> 0x77BB).
	rmiQuestRequestLogin    uint16 = 0x7789
	rmiRequestQuestClear    uint16 = 0x778A // [u32 quest][u8 step]
	rmiQuestAnswerLogin     uint16 = 0x77BB
	rmiAnswerQuestClearOK   uint16 = 0x77BD // [u32][u8]
	rmiAnswerQuestClearFail uint16 = 0x77BE // [u32]
	rmiSendQuestList        uint16 = 0x77BF // [count]{u32 u8}

	// Item actions. Each request is [u16 serial].
	rmiRequestUseItem           uint16 = 0x985D
	rmiRequestRepairItem        uint16 = 0x985E
	rmiRequestResellItem        uint16 = 0x985F
	rmiRequestDeleteExpireItem  uint16 = 0x9865
	rmiRequestDeleteItem        uint16 = 0x9866
	rmiAnswerUseItemOK          uint16 = 0x98C5 // [u16]
	rmiAnswerUseItemFail        uint16 = 0x98C6
	rmiAnswerRepairItemOK       uint16 = 0x98C7 // [u16]
	rmiAnswerRepairItemFail     uint16 = 0x98C8
	rmiAnswerResellItemOK       uint16 = 0x98C9 // [u16]
	rmiAnswerResellItemFail     uint16 = 0x98CA
	rmiAnswerDeleteExpireItemOK uint16 = 0x98D5
	rmiAnswerDeleteItemOK       uint16 = 0x98D7 // [u16]
	rmiAnswerDeleteItemFail     uint16 = 0x98D8

	// Capsules.
	rmiRequestCapsuleBuy     uint16 = 0xA7FB // [u32 capsule][u16]
	rmiAnswerCapsuleBuyOK    uint16 = 0xA82F // [u32 CapsuleReward.csv RewardIndex][u8 grade]
	rmiAnswerCapsuleBuyFail  uint16 = 0xA830 // [u32]
	rmiNotifyBestCapsuleOpen uint16 = 0x94E6 // [str name][u32 item][u8 grade]
	bestCapsuleGrade                = 1

	minNameLength = 2
	maxNameLength = 16
)

type Progression struct {
	players   *services.PlayerService
	clans     *services.ClanService
	catalog   *catalog.Catalog
	logger    logger.Interface
	sessions  *SessionRegistry
	today     func() int
	directory *PlayerDirectory
	events    *Events
	friends   *Friends
}

func (p *Progression) UseFriends(friends *Friends) { p.friends = friends }

// UsePlayerDirectory records name changes in the player directory files.
func (p *Progression) UsePlayerDirectory(d *PlayerDirectory) { p.directory = d }

// UseClans lets renames reach the player's clan roster.
func (p *Progression) UseClans(clans *services.ClanService) { p.clans = clans }

func NewProgression(players *services.PlayerService, gameCatalog *catalog.Catalog, logger logger.Interface) *Progression {
	if players != nil {
		characterRank = func(player models.Player) (uint32, int32) {
			ctx, cancel := context5s()
			defer cancel()
			rank, _, err := players.Rank(ctx, player)
			if err != nil {
				return 0, 0
			}
			return rank, players.RankChange(ctx, player, rank)
		}
	}
	return &Progression{players: players, catalog: gameCatalog, logger: logger, today: todayDate}
}

func todayDate() int {
	y, m, d := time.Now().Date()
	return y*10000 + int(m)*100 + d
}

// UseEvents makes the mission login carry the running events.
func (p *Progression) UseEvents(e *Events) { p.events = e }

func (p *Progression) Register(server *Server) {
	p.sessions = server.Sessions()
	for id, h := range map[uint16]Handler{
		rmiRequestCreateCharacter:  p.createCharacter,
		rmiRequestChangeName:       p.changeName,
		rmiRequestSearchName:       p.searchName,
		rmiRequestGuideClear:       p.guideClear,
		rmiRequestLoginLevel:       p.loginLevel,
		rmiRequestLoginPVP:         p.loginPvP,
		rmiRequestLoginPVE:         p.loginPvE,
		rmiRequestLoginHit:         p.loginHit,
		rmiRequestLoginRank:        p.loginRank,
		rmiRequestGetPoint:         p.getPoint,
		rmiRequestGetCash:          p.getCash,
		rmiRequestSteamInitTxn:     p.buyCP,
		rmiRequestSteamFinalizeTxn: p.finalizeCP,
		rmiMissionRequestLogin:     p.missionLogin,
		rmiRequestMissionStart:     p.missionStart,
		rmiRequestMissionClear:     p.missionClear,
		rmiRequestTutorialOpen:     p.tutorialOpen,
		rmiRequestTutorialClose:    p.tutorialClose,
		rmiRequestTutorialClear:    p.tutorialClear,
		rmiQuestRequestLogin:       p.questLogin,
		rmiMedalRequestLogin:       p.medalLogin,
		rmiRequestQuestClear:       p.questClear,
		rmiRequestUseItem:          p.useItem,
		rmiRequestRepairItem:       p.repairItem,
		rmiRequestResellItem:       p.resellItem,
		rmiRequestDeleteItem:       p.deleteItem,
		rmiRequestDeleteExpireItem: p.deleteExpired,
		rmiRequestCapsuleBuy:       p.capsuleBuy,
		rmiRequestRecipeOpenNew:    p.openNew(0, rmiAnswerRecipeOpenNewOK),
		rmiRequestPerkOpenNew:      p.openNew(1, rmiAnswerPerkOpenNewOK),
	} {
		server.Handle(id, h)
	}
}

// fail answers a failure id with the generic reason (a malformed or
// out-of-order request); failWith gives an error's own reason.
func fail(session *Session, id uint16) error {
	return session.SendPlain(Message{ID: id, Body: appendUint32(nil, reasonBadState)})
}

// ---------------------------------------------------------------- character

func validName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n >= minNameLength && n <= maxNameLength && !strings.ContainsAny(name, " \t\r\n")
}

// rename applies a new character name after the length, banned-word and
// uniqueness checks.
func (p *Progression) rename(session *Session, body []byte) (models.Player, error) {
	player, ok := resolvePlayer(session)
	if !ok {
		return models.Player{}, fmt.Errorf("rename before authentication")
	}
	name, _, err := ReadProudString(body, 0)
	if err != nil {
		return models.Player{}, err
	}
	name = strings.TrimSpace(name)
	if !validName(name) {
		return models.Player{}, services.ErrNameNotAllowed
	}
	ctx, cancel := context5s()
	defer cancel()
	if other, taken, err := p.players.FindByName(ctx, name); err != nil {
		return models.Player{}, err
	} else if taken && other.SteamID != player.SteamID {
		return models.Player{}, errNameTaken
	}
	renamed, err := p.players.Rename(ctx, player.SteamID, name)
	if errors.Is(err, services.ErrNameTaken) {
		return models.Player{}, errNameTaken // lost a race for the same name
	}
	if err != nil {
		return models.Player{}, err
	}
	updatePlayer(session, renamed)
	if p.clans != nil {
		if err := p.clans.RenameMember(ctx, renamed, renamed.Name); err != nil {
			p.logger.Error(fmt.Sprintf("profile: clan roster for %s: %v", renamed.Name, err))
		}
	}
	p.logger.Info(fmt.Sprintf("profile: %s is now %s", player.Name, renamed.Name))
	if renamed.Name != player.Name {
		p.friends.PlayerRenamed(renamed)
	}
	return renamed, nil
}

var errNameTaken = errors.New("name already taken")

func (p *Progression) createCharacter(session *Session, msg Message) error {
	player, err := p.rename(session, msg.Body)
	if err != nil {
		p.logger.Info(fmt.Sprintf("profile: character name refused: %v", err))
		return failWith(session, rmiAnswerCreateCharacterFail, err)
	}
	if err := session.SendPlain(Message{ID: rmiAnswerCreateCharacterOK}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiNotifyCharacter, Body: notifyCharacter(player)})
}

// changeName renames an existing character. It costs one Nickname Change
// item, used up only once the new name is accepted.
func (p *Progression) changeName(session *Session, msg Message) error {
	current, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("rename before authentication")
	}
	if _, owns := p.players.FindConsumable(current, services.FunctionNicknameChange); !owns {
		p.logger.Info(fmt.Sprintf("profile: %s has no Nickname Change item", current.Name))
		return session.SendPlain(Message{ID: rmiAnswerChangeNameFail, Body: appendUint32(nil, reasonNotCarrying)})
	}
	player, err := p.rename(session, msg.Body)
	if err != nil {
		p.logger.Info(fmt.Sprintf("profile: rename refused: %v", err))
		return failWith(session, rmiAnswerChangeNameFail, err)
	}
	p.directory.Renamed(player.SteamID, player.Name)
	if err := session.SendPlain(Message{ID: rmiAnswerChangeNameOK, Body: WriteProudString(nil, player.Name)}); err != nil {
		return err
	}
	return p.spendNicknameChange(session, player)
}

func (p *Progression) spendNicknameChange(session *Session, player models.Player) error {
	ctx, cancel := context5s()
	defer cancel()
	updated, spent, err := p.players.SpendConsumable(ctx, player.SteamID, services.FunctionNicknameChange)
	if err != nil {
		p.logger.Error(fmt.Sprintf("profile: spend nickname change for %s: %v", player.Name, err))
		return nil
	}
	updatePlayer(session, updated)
	if spent.UsedUp {
		return session.SendPlain(Message{ID: rmiSendDeleteItem, Body: appendUint16(nil, spent.Serial)})
	}
	return session.SendPlain(Message{ID: rmiSendItemValue, Body: itemValueRow(spent.Remaining)})
}

func (p *Progression) searchName(session *Session, msg Message) error {
	name, _, err := ReadProudString(msg.Body, 0)
	if err != nil {
		return failWith(session, rmiAnswerSearchUserFail, err)
	}
	ctx, cancel := context5s()
	defer cancel()
	found, ok, err := p.players.FindByName(ctx, strings.TrimSpace(name))
	if err != nil || !ok {
		return session.SendPlain(Message{ID: rmiAnswerSearchUserFail, Body: appendUint32(nil, reasonUserNotFound)})
	}
	info := append(notifyCharacter(found), boolByte(p.sessions.IsOnline(found.SteamID)))
	outs := []Message{
		{ID: rmiSendSearchUserInfo, Body: info},
		{ID: rmiSendSearchUserMedalList, Body: medalList(found.Progress.Medals)},
		{ID: rmiSendSearchUserQuestList, Body: questList(found.Progress.Quests)},
		{ID: rmiSendSearchUserMapList, Body: mapQuestList(found)},
	}
	if p.clans != nil && found.ClanName != "" {
		if clan, ok, err := p.clans.Find(ctx, found.ClanName); err == nil && ok {
			rank, _, change, _ := p.clans.Rank(ctx, clan)
			outs = append(outs, Message{ID: rmiSendSearchUserClan, Body: searchUserClan(clan, rank, change)})
		}
	}
	for _, out := range outs {
		if err := session.SendPlain(out); err != nil {
			return err
		}
	}
	return session.SendPlain(Message{ID: rmiAnswerSearchUserOK})
}

func (p *Progression) guideClear(session *Session, _ Message) error {
	if player, ok := resolvePlayer(session); ok {
		ctx, cancel := context5s()
		defer cancel()
		if updated, err := p.players.SetTutorial(ctx, player.SteamID, 0, true); err == nil {
			updatePlayer(session, updated)
		}
	}
	return session.SendPlain(Message{ID: rmiAnswerGuideClearOK})
}

// RequestOpenNew [u8] (RecipeC2S 0x99EA, PerkC2S 0x9AB2) is sent by the
// menu's Menu.ChangeNewValue(index, bNew) when the forge (index 0,
// Send_RECIPE_OPEN_NEW) or perk (index 1, Send_PERK_OPEN_NEW) NEW badge
// changes. The client registers no callback for AnswerOpenNewSuccess
// (0x9A4F / 0x9B17 go to the stub's default handler), so answering is safe.
// The value comes back in the next login's NotifyOption.
const (
	rmiRequestRecipeOpenNew  uint16 = 0x99EA
	rmiAnswerRecipeOpenNewOK uint16 = 0x9A4F
	rmiRequestPerkOpenNew    uint16 = 0x9AB2
	rmiAnswerPerkOpenNewOK   uint16 = 0x9B17
)

func (p *Progression) openNew(which int, answer uint16) Handler {
	return func(session *Session, msg Message) error {
		if player, ok := resolvePlayer(session); ok && len(msg.Body) >= 1 {
			ctx, cancel := context5s()
			defer cancel()
			if updated, err := p.players.SetNewBadge(ctx, player.SteamID, which, boolByte(msg.Body[0] != 0)); err == nil {
				updatePlayer(session, updated)
			}
		}
		return session.SendPlain(Message{ID: answer})
	}
}

func (p *Progression) loginLevel(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("profile before authentication")
	}
	if err := session.SendPlain(Message{ID: rmiNotifyCharacter, Body: notifyCharacter(player)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerLoginLevelOK})
}

func (p *Progression) loginPvP(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("profile before authentication")
	}
	if err := session.SendPlain(Message{ID: rmiNotifyRecord, Body: notifyRecord(player)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerLoginPVPOK})
}

func (p *Progression) loginPvE(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("profile before authentication")
	}
	if err := session.SendPlain(Message{ID: rmiNotifyRecord, Body: notifyRecord(player)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerLoginPVEOK})
}

func hitRow(h models.HitRecord) []byte {
	body := appendUint32(nil, h.Head)
	body = appendUint32(body, h.Arms)
	body = appendUint32(body, h.Body)
	body = appendUint32(body, h.Legs)
	return appendUint32(body, h.Miss)
}

func (p *Progression) loginHit(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("profile before authentication")
	}
	if err := session.SendPlain(Message{ID: rmiNotifyHit, Body: hitRow(player.Records.Hit)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerLoginHitOK})
}

// loginRank answers the profile's rank: position by total exp among every
// account on this server.
func (p *Progression) loginRank(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("rank before authentication")
	}
	ctx, cancel := context5s()
	defer cancel()
	fresh, err := p.players.Reload(ctx, player.SteamID)
	if err != nil {
		return failWith(session, rmiAnswerLoginRankFail, err)
	}
	rank, total, err := p.players.Rank(ctx, fresh)
	if err != nil {
		p.logger.Error(fmt.Sprintf("profile: rank of %s: %v", player.Name, err))
		return failWith(session, rmiAnswerLoginRankFail, err)
	}
	return session.SendPlain(Message{ID: rmiAnswerLoginRankOK, Body: appendUint32(appendUint32(nil, rank), total)})
}

func (p *Progression) getPoint(session *Session, _ Message) error {
	player, ok := p.fresh(session)
	if !ok {
		return fmt.Errorf("point before authentication")
	}
	return session.SendPlain(Message{ID: rmiAnswerGetPointOK, Body: uint64LE(player.Point)})
}

// buyCP grants the CP the player asked for and reports the purchase done.
func (p *Progression) buyCP(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("cp purchase before authentication")
	}
	if len(msg.Body) < 4 {
		return session.SendPlain(Message{ID: rmiAnswerSteamFinalizeTxnBad, Body: appendUint32(nil, reasonBadState)})
	}
	amount := binary.LittleEndian.Uint32(msg.Body[:4])
	if amount == 0 || amount > maxCPPerPurchase {
		p.logger.Info(fmt.Sprintf("cp: %s asked for %d CP, refused", player.Name, amount))
		return session.SendPlain(Message{ID: rmiAnswerSteamFinalizeTxnBad, Body: appendUint32(nil, reasonCannotPurchase)})
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, err := p.players.GiveCurrency(ctx, player.SteamID, 0, uint64(amount))
	if err != nil {
		p.logger.Error(fmt.Sprintf("cp: credit %d to %s: %v", amount, player.Name, err))
		return failWith(session, rmiAnswerSteamFinalizeTxnBad, err)
	}
	updatePlayer(session, updated)
	p.logger.Info(fmt.Sprintf("cp: %s bought %d CP, now %d", player.Name, amount, updated.Cash))
	if err := session.SendPlain(Message{ID: rmiSendCash, Body: uint64LE(updated.Cash)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerSteamFinalizeTxnOK, Body: appendUint32(nil, amount)})
}

// finalizeCP answers a late Steam finalize; the CP was already granted.
func (p *Progression) finalizeCP(session *Session, _ Message) error {
	return session.SendPlain(Message{ID: rmiAnswerSteamFinalizeTxnOK, Body: appendUint32(nil, 0)})
}

func (p *Progression) getCash(session *Session, _ Message) error {
	player, ok := p.fresh(session)
	if !ok {
		return fmt.Errorf("cash before authentication")
	}
	return session.SendPlain(Message{ID: rmiAnswerGetCashOK, Body: uint64LE(player.Cash)})
}

// fresh re-reads the account so balances changed by another connection (a
// match reward, say) are current.
func (p *Progression) fresh(session *Session) (models.Player, bool) {
	player, ok := resolvePlayer(session)
	if !ok {
		return models.Player{}, false
	}
	ctx, cancel := context5s()
	defer cancel()
	if reloaded, err := p.players.Reload(ctx, player.SteamID); err == nil {
		updatePlayer(session, reloaded)
		return reloaded, true
	}
	return player, true
}

// ----------------------------------------------------------------- missions

func u32List(values []uint32) []byte {
	body := EncodeVarInt(len(values))
	for _, v := range values {
		body = appendUint32(body, v)
	}
	return body
}

// missionLogin sends the missions in progress and pays the day's attendance.
func (p *Progression) missionLogin(session *Session, _ Message) error {
	player, ok := p.fresh(session)
	if !ok {
		return fmt.Errorf("mission login before authentication")
	}
	// SendTutorialInfo [u8] sets the client's "tutorial cleared" flag (user
	// +441, g_bMonolithMultiplayerClearTutorial; ZNetwork sub_10032640). Only
	// AnswerTutorialClearSuccess sets it otherwise, so without this every
	// login offers the tutorial again on the channel page.
	pushes := []Message{
		{ID: rmiMissionAnswerLogin},
	}
	pushes = append(pushes, p.events.eventMessages(time.Now())...)
	pushes = append(pushes, []Message{
		{ID: rmiSendTutorialInfo, Body: []byte{boolByte(player.Progress.TutorialStep >= tutorialCleared)}},
		{ID: rmiSendMissionDailyList, Body: u32List(nil)},
		{ID: rmiSendMissionList, Body: u32List(player.Progress.StartedMissions)},
	}...)
	for _, msg := range pushes {
		if err := session.SendPlain(msg); err != nil {
			return err
		}
	}
	return p.attendance(session, player)
}

// attendance pays today's reward on the first login of the day and tells the
// client how many days have been counted.
func (p *Progression) attendance(session *Session, player models.Player) error {
	ctx, cancel := context5s()
	defer cancel()
	paid := false
	updated, grant, err := p.players.ClaimAttendance(ctx, player.SteamID, p.today())
	switch {
	case err == nil:
		paid = true
		updatePlayer(session, updated)
		p.logger.Info(fmt.Sprintf("attendance: %s day %d paid", updated.Name, updated.Progress.AttendanceCount))
		if err := pushGrant(session, updated, grant, p.players.ItemFunctionType); err != nil {
			return err
		}
	case errors.Is(err, services.ErrAttendanceClaimed), errors.Is(err, services.ErrNoAttendanceEvent):
		updated = player
	default:
		p.logger.Error(fmt.Sprintf("attendance: %s: %v", player.Name, err))
		updated = player
	}
	row := append(appendUint16(nil, updated.Progress.AttendanceCount), boolByte(paid))
	return session.SendPlain(Message{ID: rmiNotifyAttendance, Body: row})
}

func (p *Progression) missionStart(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok || len(msg.Body) < 4 {
		return session.SendPlain(Message{ID: rmiAnswerMissionStartFail, Body: appendUint32(appendUint32(nil, 0), 1)})
	}
	index := binary.LittleEndian.Uint32(msg.Body)
	ctx, cancel := context5s()
	defer cancel()
	updated, err := p.players.StartMission(ctx, player.SteamID, index)
	if err != nil {
		p.logger.Info(fmt.Sprintf("mission: %s start %d refused: %v", player.Name, index, err))
		return session.SendPlain(Message{ID: rmiAnswerMissionStartFail, Body: appendUint32(appendUint32(nil, index), 1)})
	}
	updatePlayer(session, updated)
	return session.SendPlain(Message{ID: rmiAnswerMissionStartOK, Body: appendUint32(nil, index)})
}

func (p *Progression) missionClear(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok || len(msg.Body) < 4 {
		return session.SendPlain(Message{ID: rmiAnswerMissionClearFail, Body: appendUint32(appendUint32(nil, 0), 1)})
	}
	index := binary.LittleEndian.Uint32(msg.Body)
	flag := byte(0)
	if len(msg.Body) > 4 {
		flag = msg.Body[4]
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, grant, err := p.players.ClearMission(ctx, player.SteamID, index)
	if err != nil {
		p.logger.Info(fmt.Sprintf("mission: %s clear %d refused: %v", player.Name, index, err))
		return session.SendPlain(Message{ID: rmiAnswerMissionClearFail, Body: appendUint32(appendUint32(nil, index), 1)})
	}
	updatePlayer(session, updated)
	p.logger.Info(fmt.Sprintf("mission: %s cleared %d, %d item(s)", player.Name, index, len(grant.New)+len(grant.Changed)))
	if err := pushGrant(session, updated, grant, p.players.ItemFunctionType); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerMissionClearOK, Body: append(appendUint32(nil, index), flag)})
}

func (p *Progression) tutorialStep(session *Session, step uint8) {
	player, ok := resolvePlayer(session)
	if !ok {
		return
	}
	ctx, cancel := context5s()
	defer cancel()
	if updated, err := p.players.SetTutorial(ctx, player.SteamID, step, false); err == nil {
		updatePlayer(session, updated)
	}
}

func (p *Progression) tutorialOpen(session *Session, _ Message) error {
	p.tutorialStep(session, tutorialOpened)
	return session.SendPlain(Message{ID: rmiAnswerTutorialOpenOK})
}

// AnswerTutorialCloseSuccess [u8] is a destination, not the tutorial step
// (ZNetwork sub_100326B0): 2, 4 or 5 set the client's state to 1, 2 or 3
// (channel, lobby, room) and run its return callback; any other value leaves
// it where it is. The tutorial is only started from the channel page (its
// cb_StartTutorial sets the return menu to ZPAGE_CHANNEL), so it goes back
// there.
const tutorialBackToChannel byte = 2

func (p *Progression) tutorialClose(session *Session, _ Message) error {
	return session.SendPlain(Message{ID: rmiAnswerTutorialCloseOK, Body: []byte{tutorialBackToChannel}})
}

// Tutorial steps kept in Progress.TutorialStep.
const (
	tutorialOpened  uint8 = 1
	tutorialCleared uint8 = 2
)

func (p *Progression) tutorialClear(session *Session, _ Message) error {
	p.tutorialStep(session, tutorialCleared)
	return session.SendPlain(Message{ID: rmiAnswerTutorialClearOK})
}

// ------------------------------------------------------------------- quests

func questList(quests []models.QuestState) []byte {
	body := EncodeVarInt(len(quests))
	for _, q := range quests {
		body = append(appendUint32(body, q.QuestID), q.Step)
	}
	return body
}

func (p *Progression) questLogin(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("quest login before authentication")
	}
	if err := session.SendPlain(Message{ID: rmiQuestAnswerLogin}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiSendQuestList, Body: questList(player.Progress.Quests)})
}

func (p *Progression) questClear(session *Session, msg Message) error {
	// The stock client never sends this, and it registers no callback for
	// either answer: 0x77BD / 0x77BE would make its stub call a null
	// pointer. Challenge phases are paid from match results instead, so a
	// claim is only logged.
	p.logger.Info(fmt.Sprintf("quest: unexpected RequestQuestClear body=%x (challenges are server-counted)", msg.Body))
	return nil
}

// ------------------------------------------------------------- item actions

func serialOf(msg Message) (uint16, bool) {
	if len(msg.Body) < 2 {
		return 0, false
	}
	return binary.LittleEndian.Uint16(msg.Body), true
}

func (p *Progression) useItem(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	serial, okSerial := serialOf(msg)
	if !ok || !okSerial {
		return fail(session, rmiAnswerUseItemFail)
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, spent, err := p.players.UseItem(ctx, player.SteamID, serial)
	if err != nil {
		p.logger.Info(fmt.Sprintf("items: %s use %d refused: %v", player.Name, serial, err))
		return failWith(session, rmiAnswerUseItemFail, err)
	}
	p.logger.Info(fmt.Sprintf("items: %s used serial %d (used up %t)", player.Name, serial, spent.UsedUp))
	updatePlayer(session, updated)
	if err := pushSpent(session, spent); err != nil {
		return err
	}
	if updated.Point != player.Point {
		_ = session.SendPlain(Message{ID: rmiSendPoint, Body: uint64LE(updated.Point)})
	}
	if updated.Records.PvP != player.Records.PvP {
		_ = session.SendPlain(Message{ID: rmiNotifyRecord, Body: notifyRecord(updated)})
	}
	return session.SendPlain(Message{ID: rmiAnswerUseItemOK, Body: appendUint16(nil, serial)})
}

func (p *Progression) repairItem(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	serial, okSerial := serialOf(msg)
	if !ok || !okSerial {
		return fail(session, rmiAnswerRepairItemFail)
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, err := p.players.RepairItem(ctx, player.SteamID, serial)
	if err != nil {
		return failWith(session, rmiAnswerRepairItemFail, err)
	}
	updatePlayer(session, updated)
	if err := session.SendPlain(Message{ID: rmiSendPoint, Body: uint64LE(updated.Point)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerRepairItemOK, Body: appendUint16(nil, serial)})
}

func (p *Progression) resellItem(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	serial, okSerial := serialOf(msg)
	if !ok || !okSerial {
		return fail(session, rmiAnswerResellItemFail)
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, err := p.players.ResellItem(ctx, player.SteamID, serial)
	if err != nil {
		p.logger.Info(fmt.Sprintf("items: %s resell %d refused: %v", player.Name, serial, err))
		return failWith(session, rmiAnswerResellItemFail, err)
	}
	updatePlayer(session, updated)
	for _, out := range []Message{
		{ID: rmiSendDeleteItem, Body: appendUint16(nil, serial)},
		{ID: rmiSendPoint, Body: uint64LE(updated.Point)},
	} {
		if err := session.SendPlain(out); err != nil {
			return err
		}
	}
	return session.SendPlain(Message{ID: rmiAnswerResellItemOK, Body: appendUint16(nil, serial)})
}

func (p *Progression) deleteItem(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	serial, okSerial := serialOf(msg)
	if !ok || !okSerial {
		return fail(session, rmiAnswerDeleteItemFail)
	}
	ctx, cancel := context5s()
	defer cancel()
	before, _ := player.Item(serial)
	updated, err := p.players.DeleteItem(ctx, player.SteamID, serial)
	if err != nil {
		p.logger.Info(fmt.Sprintf("items: %s delete %d refused: %v", player.Name, serial, err))
		return failWith(session, rmiAnswerDeleteItemFail, err)
	}
	p.logger.Info(fmt.Sprintf("items: %s deleted serial %d (item %d x%d)", player.Name, serial, before.ItemIndex, before.Value))
	updatePlayer(session, updated)
	if err := session.SendPlain(Message{ID: rmiSendDeleteItem, Body: appendUint16(nil, serial)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerDeleteItemOK, Body: appendUint16(nil, serial)})
}

func (p *Progression) deleteExpired(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("delete expired before authentication")
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, removed, err := p.players.DeleteExpired(ctx, player.SteamID)
	if err == nil && len(removed) > 0 {
		p.logger.Info(fmt.Sprintf("items: %s expired serials %v", player.Name, removed))
	}
	if err == nil {
		updatePlayer(session, updated)
		for _, serial := range removed {
			if err := session.SendPlain(Message{ID: rmiSendDeleteItem, Body: appendUint16(nil, serial)}); err != nil {
				return err
			}
		}
	}
	return session.SendPlain(Message{ID: rmiAnswerDeleteExpireItemOK})
}

// ----------------------------------------------------------------- capsules

func (p *Progression) capsuleBuy(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok || len(msg.Body) < 4 {
		return fail(session, rmiAnswerCapsuleBuyFail)
	}
	capsule := binary.LittleEndian.Uint32(msg.Body)
	ctx, cancel := context5s()
	defer cancel()
	res, err := p.players.OpenCapsule(ctx, player.SteamID, capsule)
	if err != nil {
		p.logger.Info(fmt.Sprintf("capsule: %s open %d refused: %v", player.Name, capsule, err))
		return failWith(session, rmiAnswerCapsuleBuyFail, err)
	}
	updatePlayer(session, res.Player)
	p.logger.Info(fmt.Sprintf("capsule: %s opened %d, grade %d item %d", player.Name, capsule, res.Grade, res.Grant.FirstItem))

	switch res.Wallet {
	case models.WalletCash:
		if err := session.SendPlain(Message{ID: rmiSendCash, Body: uint64LE(res.Player.Cash)}); err != nil {
			return err
		}
	}
	if res.Spent != nil {
		if err := pushSpent(session, *res.Spent); err != nil {
			return err
		}
	}
	if err := pushGrant(session, res.Player, res.Grant, p.players.ItemFunctionType); err != nil {
		return err
	}
	// mp.gfx CapsuleBuySucces_AS(nCapsuleRewardIdx, nRewardGrade) finds the
	// reward row by (RewardIndex, Grade) to draw the card popup; an item index
	// here matches no row and the popup never opens.
	if err := session.SendPlain(Message{ID: rmiAnswerCapsuleBuyOK, Body: append(appendUint32(nil, res.RewardIndex), byte(res.Grade))}); err != nil {
		return err
	}
	if res.Grade == bestCapsuleGrade && res.Grant.FirstItem != 0 {
		row := WriteProudString(nil, res.Player.Name)
		row = append(appendUint32(row, res.Grant.FirstItem), byte(res.Grade))
		for _, steamID := range p.sessions.Online() {
			_ = p.sessions.SendPlain(steamID, Message{ID: rmiNotifyBestCapsuleOpen, Body: row})
		}
	}
	return nil
}

// ------------------------------------------------------------------ helpers

// pushSpent tells the client a stack lost a unit or ran out.
func pushSpent(session *Session, spent models.SpentItem) error {
	if spent.UsedUp {
		return session.SendPlain(Message{ID: rmiSendDeleteItem, Body: appendUint16(nil, spent.Serial)})
	}
	return session.SendPlain(Message{ID: rmiSendItemValue, Body: itemValueRow(spent.Remaining)})
}

// pushGrant tells a client about everything a reward changed: new items,
// grown stacks, the point balance and, when exp moved, the character row.
func pushGrant(session *Session, player models.Player, g services.Grant, functionOf func(uint32) byte) error {
	var out []Message
	for _, item := range g.New {
		out = append(out, Message{ID: rmiSendItem, Body: appendItem(nil, item, functionOf(item.ItemIndex))})
	}
	for _, item := range g.Changed {
		out = append(out, Message{ID: rmiSendItemValue, Body: itemValueRow(item)})
	}
	if g.Point > 0 {
		out = append(out, Message{ID: rmiSendPoint, Body: uint64LE(player.Point)})
	}
	if g.Exp > 0 || g.LeveledUp() {
		out = append(out, Message{ID: rmiNotifyCharacter, Body: notifyCharacter(player)})
	}
	for _, msg := range out {
		if err := session.SendPlain(msg); err != nil {
			return err
		}
	}
	return nil
}

// rmiSendSearchUserClan (0x75D2) fills the clan part of a searched player's
// profile (ZNetwork UserInfo handler sub_1001D9F0 stores it, and marks the
// player as in a clan):
//
//	[str clan name][Rank::Rank u32 rank, u32 change][Rank::Rate u32, u8]
//	[Clan::Mark 4 x u16][u8 clan level][u8 member count][u8 max members]
//
// SendSearchUserMapList (0x75DB) is the searched player's per-map record
// list, the same rows as SendMapQuestList.
const (
	rmiSendSearchUserClan    uint16 = 0x75D2
	rmiSendSearchUserMapList uint16 = 0x75DB
)

// searchUserClan builds the row; rank is the clan's position on the wins
// ladder (ClanService.Rank).
func searchUserClan(clan models.Clan, rank uint32, change int32) []byte {
	body := WriteProudString(nil, clan.Name)
	body = appendUint32(body, rank)
	body = appendUint32(body, uint32(change)) // change since the day began; sign picks the arrow
	body = appendUint32(body, 0)
	body = append(body, 0)
	body = appendClanMark(body, clan)
	counts := makeClanMemberCounts(clan)
	return append(body, clanLevel(clan), counts.CurrentTotal, counts.Capacity)
}

// Hit counts. After a match the client sends its five hit counters with
// Send_GAME_HIT_COUNT (GameClient sub_10341B20), which goes out through the
// RoomGameC2S proxy (vtable slot 0x30) as RequestHitCount 0x9028 [5 x u16],
// in the same order NotifyHit 0x75CF sends them back; the profile shows them
// as the head/body/arms/legs split and the shot totals. Answer 0x905B.
const (
	hitCountReportBytes = 10
	// maxHitsPerReport ignores impossible counts (a long match is a few
	// thousand shots).
	maxHitsPerReport = 20000
)

// recordHitCount saves a hit count report; the caller answers it.
func (p *Progression) recordHitCount(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok || len(msg.Body) < hitCountReportBytes {
		return nil
	}
	var hits [5]uint32
	for i := range hits {
		hits[i] = uint32(binary.LittleEndian.Uint16(msg.Body[i*2:]))
	}
	for _, n := range hits[:4] {
		if n > maxHitsPerReport {
			p.logger.Warn(fmt.Sprintf("hits: %s reported %v, ignored", player.Name, hits))
			return nil
		}
	}
	// The fifth counter is the client's running total (last value it was
	// sent + 1). The client keeps it in 16 signed bits: 0x8000 and up is a
	// wrapped total, so the saved one is kept rather than dropping the
	// whole report as before.
	if hits[4] >= 0x8000 {
		hits[4] = 0
	}
	if hits == ([5]uint32{}) {
		return nil
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, err := p.players.AddHits(ctx, player.SteamID, models.HitRecord{
		Head: hits[0], Arms: hits[1], Body: hits[2], Legs: hits[3], Miss: hits[4],
	})
	if err != nil {
		p.logger.Error(fmt.Sprintf("hits: save %s: %v", player.Name, err))
		return nil
	}
	updatePlayer(session, updated)
	return session.SendPlain(Message{ID: rmiNotifyHit, Body: hitRow(updated.Records.Hit)})
}
