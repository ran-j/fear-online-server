package services

import (
	"context"
	"errors"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
)

var (
	ErrMissionUnknown    = errors.New("mission not in catalog")
	ErrMissionCleared    = errors.New("mission already cleared")
	ErrCapsuleUnknown    = errors.New("capsule not in catalog")
	ErrCapsuleEmpty      = errors.New("capsule has no reward table")
	ErrAttendanceClaimed = errors.New("attendance already paid today")
	ErrNoAttendanceEvent = errors.New("no attendance event")
	ErrItemNotResellable = errors.New("item cannot be resold")
	ErrItemNotRepairable = errors.New("item cannot be repaired")
	ErrNothingToRepair   = errors.New("item is at full durability")
	ErrItemInUse         = errors.New("item is equipped")
)

// Match pay. The client data has no exp / point formula (every RewardItem.csv
// row pays 0 exp and 0 point; those rows only drop items), so the server pays
// a flat amount for playing plus per-action bonuses, and more for a win.
const (
	MatchBaseExp       = 120
	MatchExpPerKill    = 12
	MatchExpPerAssist  = 4
	MatchBasePoint     = 80
	MatchPointPerKill  = 6
	MatchMaxKillPay    = 60 // kills beyond this pay nothing extra
	MatchWinPercent    = 150
	MatchDrawPercent   = 120
	PvECompletePercent = 200
	RankedPercent      = 125
	MaxContributionPay = 3000 // PvE contribution beyond this pays nothing extra
)

const (
	MatchLose uint8 = iota
	MatchWin
	MatchDraw
)

// Grant collects what a reward put into a player's account, so the caller can
// tell the client about each change.
type Grant struct {
	New       []models.InventoryItem // items that took a new serial
	Changed   []models.InventoryItem // stacks or rentals that grew
	Exp       uint64
	Point     uint64
	LevelFrom uint32
	LevelTo   uint32
	FirstItem uint32 // ItemIndex of the first item granted, 0 if none

	// Boost is the booster bonus a match's pay included.
	Boost Boost
	// Event reports that an event bonus was paid.
	Event bool

	Challenges []ChallengeClear // challenge phases this grant completed
}

func (g Grant) LeveledUp() bool { return g.LevelTo > g.LevelFrom }

var (
	rngMu sync.Mutex
	rng   = rand.New(rand.NewSource(time.Now().UnixNano()))
)

// Roll returns 1..n. Tests replace it to make draws deterministic.
var Roll = func(n int) int {
	if n <= 0 {
		return 1
	}
	rngMu.Lock()
	defer rngMu.Unlock()
	return rng.Intn(n) + 1
}

func (s *PlayerService) load(ctx context.Context, steamID string) (models.Player, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	if !found {
		return models.Player{}, ErrPlayerNotFound
	}
	return player, nil
}

// grantItem adds one unit of itemIndex, recording the change in g. Unknown
// items are skipped rather than failing the whole reward.
func (s *PlayerService) grantItem(player *models.Player, itemIndex uint32, now time.Time, g *Grant) {
	def, ok := s.catalog.Items[itemIndex]
	if !ok || itemIndex == 0 {
		return
	}
	item, isNew := addToInventory(player, def, s.catalog.StackIndex(itemIndex), now)
	if isNew && item.Serial == 0 {
		return // inventory full
	}
	if g.FirstItem == 0 {
		g.FirstItem = itemIndex
	}
	if isNew {
		g.New = append(g.New, item)
		return
	}
	// A stack that grew: if this reward already created it, the new-item
	// record just carries the bigger count.
	for _, list := range [][]models.InventoryItem{g.New, g.Changed} {
		for i := range list {
			if list[i].Serial == item.Serial {
				list[i] = item
				return
			}
		}
	}
	g.Changed = append(g.Changed, item)
}

// applyExp adds exp, resolves the new level from ClassInfo.csv and pays every
// level crossed: its PointValue and its reward items.
func (s *PlayerService) applyExp(player *models.Player, exp uint64, now time.Time, g *Grant) {
	g.LevelFrom = uint32(effectiveLevel(*player))
	player.Exp += exp
	g.Exp += exp
	g.LevelTo = g.LevelFrom
	class, ok := s.catalog.ClassFor(player.Exp)
	if !ok || uint32(class.ClassLevel) <= g.LevelFrom {
		return
	}
	for _, row := range s.catalog.Classes {
		level := uint32(row.ClassLevel)
		if level <= g.LevelFrom || level > uint32(class.ClassLevel) || row.ExpMin > player.Exp {
			continue
		}
		player.Point += row.PointValue
		g.Point += row.PointValue
		for _, item := range row.RewardItemIndex {
			s.grantItem(player, item, now, g)
		}
	}
	player.Level = uint32(class.ClassLevel)
	g.LevelTo = player.Level
}

// rollRewardTable draws once per RewardType group of a RewardItem.csv index:
// a roll in 1..RandomMax lands in one row's [Min, Max] range.
func (s *PlayerService) rollRewardTable(player *models.Player, index uint32, now time.Time, g *Grant) {
	rows := s.catalog.Rewards[index]
	groups := map[int][]catalog.RewardItem{}
	order := []int{}
	for _, row := range rows {
		if _, seen := groups[row.RewardType]; !seen {
			order = append(order, row.RewardType)
		}
		groups[row.RewardType] = append(groups[row.RewardType], row)
	}
	for _, kind := range order {
		group := groups[kind]
		roll := Roll(group[0].RandomMax)
		for _, row := range group {
			if roll < row.Min || roll > row.Max {
				continue
			}
			s.grantItem(player, row.RewardItem, now, g)
			if row.RewardExp > 0 {
				s.applyExp(player, row.RewardExp, now, g)
			}
			player.Point += row.RewardPoint
			g.Point += row.RewardPoint
			break
		}
	}
}

// MatchOutcome is one player's end of a match.
type MatchOutcome struct {
	MapIndex uint32
	Result   uint8 // MatchLose, MatchWin, MatchDraw
	Kills    uint16
	Deaths   uint16
	Assists  uint16
	// Headshots are the kills that were headshots.
	Headshots uint16
	PvE       bool

	// AIKills and Contribution are PvE only: enemies killed, and the
	// PveAiInfo.csv contribution points they were worth.
	AIKills      uint16
	Contribution uint32

	// Ranked marks a match made by the ranked queue; it pays RankedPercent.
	Ranked bool

	// Team is the player's room team: it picks the character whose worn
	// gear boosts count (see MatchBoost).
	Team uint8

	// EventExp / EventPoint are the running events' bonus percents for this
	// match (map / mode), added to the base pay like boosters.
	EventExp, EventPoint uint32

	// FixedExp, when set, is the match's base experience instead of the
	// usual base plus kills and assists (Gun Game pays by final place).
	FixedExp uint64
}

func MatchPay(o MatchOutcome) (exp, point uint64) {
	kills := uint64(o.Kills)
	if kills > MatchMaxKillPay {
		kills = MatchMaxKillPay
	}
	exp = MatchBaseExp + kills*MatchExpPerKill + uint64(o.Assists)*MatchExpPerAssist
	point = MatchBasePoint + kills*MatchPointPerKill
	percent := uint64(100)
	switch {
	case o.PvE && o.Result == MatchWin:
		percent = PvECompletePercent
	case o.Result == MatchWin:
		percent = MatchWinPercent
	case o.Result == MatchDraw:
		percent = MatchDrawPercent
	}
	if o.PvE {
		contribution := uint64(o.Contribution)
		if contribution > MaxContributionPay {
			contribution = MaxContributionPay
		}
		exp += contribution
		point += contribution / 2
	}
	if o.Ranked {
		percent = percent * RankedPercent / 100
	}
	if o.FixedExp > 0 {
		return o.FixedExp, point * percent / 100
	}
	return exp * percent / 100, point * percent / 100
}

// FinishMatch pays a player for a match: exp and points, the map's item-drop
// table for the result, level-ups, and the PvP / PvE record.
func (s *PlayerService) FinishMatch(ctx context.Context, steamID string, o MatchOutcome) (models.Player, Grant, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, Grant{}, err
	}
	now := time.Now().UTC()
	g := Grant{LevelFrom: uint32(effectiveLevel(player))}
	g.LevelTo = g.LevelFrom

	baseExp, basePoint := MatchPay(o)
	g.Boost = s.MatchBoost(player, player.CharacterSerialForTeam(o.Team), now)
	exp, point := g.Boost.apply(baseExp, basePoint, o.Headshots)
	if o.EventExp > 0 || o.EventPoint > 0 {
		exp += baseExp * uint64(o.EventExp) / 100
		point += basePoint * uint64(o.EventPoint) / 100
		g.Event = true
	}
	player.Point += point
	g.Point += point
	s.applyExp(&player, exp, now, &g)

	if info, ok := s.catalog.Maps[o.MapIndex]; ok {
		table := info.LoseRewardIndex
		switch o.Result {
		case MatchWin:
			table = info.WinRewardItem
		case MatchDraw:
			table = info.DrawRewardIndex
		}
		if table != 0 {
			s.rollRewardTable(&player, table, now, &g)
		}
	}

	mode := 0
	if info, ok := s.catalog.Maps[o.MapIndex]; ok {
		mode = info.MapMode
	}
	s.advanceChallenges(&player, o, mode, now, &g)

	m := player.Records.MapRecord(o.MapIndex, o.PvE)
	switch {
	case o.Result == MatchWin:
		m.Win++
	case o.Result == MatchDraw && !o.PvE:
		m.Draw++
	default:
		m.Lose++
	}
	m.Death += uint32(o.Deaths)
	if o.PvE {
		m.Kill += uint32(o.AIKills)
	} else {
		m.Kill += uint32(o.Kills)
		m.Headshot += uint32(o.Headshots)
	}

	if o.PvE {
		player.Records.PvE.Games++
		if o.Result == MatchWin {
			player.Records.PvE.Complete++
		}
		player.Records.PvE.Death += uint32(o.Deaths)
	} else {
		r := &player.Records.PvP
		r.Games++
		switch o.Result {
		case MatchWin:
			r.Win++
		case MatchDraw:
			r.Draw++
		default:
			r.Lose++
		}
		r.Kill += uint32(o.Kills)
		r.Death += uint32(o.Deaths)
		r.Headshot += uint32(o.Headshots)
	}

	if err := s.players.SaveProgression(ctx, player); err != nil {
		return models.Player{}, Grant{}, err
	}
	return player, g, nil
}

// StartMission records that the player took a mission on.
func (s *PlayerService) StartMission(ctx context.Context, steamID string, index uint32) (models.Player, error) {
	if _, ok := s.catalog.Missions[index]; !ok {
		return models.Player{}, ErrMissionUnknown
	}
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	if player.Progress.MissionCleared(index) {
		return models.Player{}, ErrMissionCleared
	}
	if !player.Progress.MissionStarted(index) {
		player.Progress.StartedMissions = append(player.Progress.StartedMissions, index)
		if err := s.players.SaveProgression(ctx, player); err != nil {
			return models.Player{}, err
		}
	}
	return player, nil
}

// ClearMission pays a mission's reward items once. The client tracks the
// mission's action count itself and claims when it is done.
func (s *PlayerService) ClearMission(ctx context.Context, steamID string, index uint32) (models.Player, Grant, error) {
	mission, ok := s.catalog.Missions[index]
	if !ok {
		return models.Player{}, Grant{}, ErrMissionUnknown
	}
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, Grant{}, err
	}
	if player.Progress.MissionCleared(index) {
		return models.Player{}, Grant{}, ErrMissionCleared
	}
	now := time.Now().UTC()
	g := Grant{LevelFrom: uint32(effectiveLevel(player))}
	g.LevelTo = g.LevelFrom
	for _, item := range mission.RewardItems {
		s.grantItem(&player, item, now, &g)
	}
	player.Progress.ClearedMissions = append(player.Progress.ClearedMissions, index)
	kept := player.Progress.StartedMissions[:0]
	for _, started := range player.Progress.StartedMissions {
		if started != index {
			kept = append(kept, started)
		}
	}
	player.Progress.StartedMissions = kept
	if err := s.players.SaveProgression(ctx, player); err != nil {
		return models.Player{}, Grant{}, err
	}
	return player, g, nil
}

// SetQuest records a quest step the client reports.
func (s *PlayerService) SetQuest(ctx context.Context, steamID string, quest uint32, step uint8) (models.Player, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	player.Progress.SetQuest(quest, step)
	return player, s.players.SaveProgression(ctx, player)
}

// SetTutorial records tutorial progress (step) or the guide being cleared.
func (s *PlayerService) SetTutorial(ctx context.Context, steamID string, step uint8, guide bool) (models.Player, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	if step > player.Progress.TutorialStep {
		player.Progress.TutorialStep = step
	}
	if guide {
		player.Progress.GuideCleared = true
	}
	return player, s.players.SaveProgression(ctx, player)
}

// SetNewBadge stores one of the menu's NEW badge flags (0 forge, 1 perks).
func (s *PlayerService) SetNewBadge(ctx context.Context, steamID string, which int, value uint8) (models.Player, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	switch which {
	case 0:
		player.Progress.NewCraft = value
	case 1:
		player.Progress.NewPerk = value
	default:
		return player, nil
	}
	return player, s.players.SaveProgression(ctx, player)
}

// capsuleWeights is each row's draw weight after SetCapsuleOdds: rows rarer
// than rareBelow of the table are scaled by rareScale. Weights are multiplied
// by 100 first so a scaled-down row keeps a non-zero chance.
func (s *PlayerService) capsuleWeights(table []catalog.CapsuleReward) []int {
	total := 0
	for _, row := range table {
		total += row.Count
	}
	weights := make([]int, len(table))
	for i, row := range table {
		w := row.Count * 100
		if s.rareScale != 1 && total > 0 && float64(row.Count)/float64(total) < s.rareBelow {
			w = int(float64(w) * s.rareScale)
			if w < 1 && row.Count > 0 {
				w = 1
			}
		}
		weights[i] = w
	}
	return weights
}

// CapsuleOdds lists a capsule's rows with their chance (0..1) after scaling.
func (s *PlayerService) CapsuleOdds(capsuleIndex uint32) ([]catalog.CapsuleReward, []float64) {
	capsule, ok := s.catalog.Capsules[capsuleIndex]
	if !ok {
		return nil, nil
	}
	table := s.catalog.CapsuleRewards[capsule.RewardIndex]
	weights := s.capsuleWeights(table)
	total := 0
	for _, w := range weights {
		total += w
	}
	odds := make([]float64, len(table))
	for i, w := range weights {
		if total > 0 {
			odds[i] = float64(w) / float64(total)
		}
	}
	return table, odds
}

// CapsuleResult is one capsule draw.
type CapsuleResult struct {
	Player models.Player
	Grant  Grant
	Grade  int
	// RewardIndex is the CapsuleReward.csv table drawn from; with Grade it
	// names the row the client's reward popup shows.
	RewardIndex uint32
	Wallet      models.Wallet
	Spent       *models.SpentItem // set when the capsule was an inventory item
}

// OpenCapsule charges for a capsule (its point / cash price, or one unit of its
// ticket item) and draws one row of its CapsuleReward table by weight.
func (s *PlayerService) OpenCapsule(ctx context.Context, steamID string, capsuleIndex uint32) (CapsuleResult, error) {
	capsule, ok := s.catalog.Capsules[capsuleIndex]
	if !ok {
		return CapsuleResult{}, ErrCapsuleUnknown
	}
	table := s.catalog.CapsuleRewards[capsule.RewardIndex]
	weights := s.capsuleWeights(table)
	total := 0
	for _, w := range weights {
		total += w
	}
	if total == 0 {
		return CapsuleResult{}, ErrCapsuleEmpty
	}
	player, err := s.load(ctx, steamID)
	if err != nil {
		return CapsuleResult{}, err
	}

	res := CapsuleResult{RewardIndex: capsule.RewardIndex}
	switch {
	case capsule.ItemIndex != 0:
		// The cost item may be named by a shop row (X-Mas capsules ask for
		// 10 x 48500302, a Christmas Doll pack), while owned copies are kept
		// under the family's base row, so look under both.
		item, found := player.ItemByIndex(capsule.ItemIndex)
		if !found {
			item, found = player.ItemByIndex(s.catalog.StackIndex(capsule.ItemIndex))
		}
		if !found {
			return CapsuleResult{}, ErrItemNotOwned
		}
		need := uint32(1)
		if capsule.Count > 1 {
			need = uint32(capsule.Count)
		}
		spent, ok := player.SpendUnits(item.Serial, need)
		if !ok {
			return CapsuleResult{}, ErrItemNotOwned
		}
		res.Spent = &spent
	case capsule.Cash > 0:
		if player.Cash < capsule.Cash {
			return CapsuleResult{}, ErrInsufficientFunds
		}
		player.Cash -= capsule.Cash
		res.Wallet = models.WalletCash
	case capsule.Point > 0:
		if player.Point < capsule.Point {
			return CapsuleResult{}, ErrInsufficientFunds
		}
		player.Point -= capsule.Point
		res.Wallet = models.WalletPoint
	}

	now := time.Now().UTC()
	g := Grant{LevelFrom: uint32(effectiveLevel(player))}
	g.LevelTo = g.LevelFrom
	roll := Roll(total)
	for i, row := range table {
		if roll > weights[i] {
			roll -= weights[i]
			continue
		}
		res.Grade = row.Grade
		for _, item := range row.Items {
			s.grantItem(&player, item, now, &g)
		}
		player.Point += row.RewardPoint
		g.Point += row.RewardPoint
		break
	}
	if err := s.players.SaveProgression(ctx, player); err != nil {
		return CapsuleResult{}, err
	}
	res.Player, res.Grant = player, g
	return res, nil
}

// ClaimAttendance pays the day's attendance reward once per calendar day
// (server time). date is yyyymmdd.
func (s *PlayerService) ClaimAttendance(ctx context.Context, steamID string, date int) (models.Player, Grant, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, Grant{}, err
	}
	if player.Progress.AttendanceDay == date {
		return player, Grant{}, ErrAttendanceClaimed
	}
	day, ok := s.catalog.AttendanceDay(date, int(player.Progress.AttendanceCount)+1)
	if !ok {
		return player, Grant{}, ErrNoAttendanceEvent
	}
	now := time.Now().UTC()
	g := Grant{LevelFrom: uint32(effectiveLevel(player))}
	g.LevelTo = g.LevelFrom
	s.grantItem(&player, day.RewardItem, now, &g)
	player.Point += day.RewardPoint
	g.Point += day.RewardPoint
	if day.RewardExp > 0 {
		s.applyExp(&player, day.RewardExp, now, &g)
	}
	player.Progress.AttendanceDay = date
	player.Progress.AttendanceCount++
	if err := s.players.SaveProgression(ctx, player); err != nil {
		return models.Player{}, Grant{}, err
	}
	return player, g, nil
}

// UseItem spends one unit of a consumable.
func (s *PlayerService) UseItem(ctx context.Context, steamID string, serial uint16) (models.Player, models.SpentItem, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, models.SpentItem{}, err
	}
	if item, ok := player.Item(serial); ok {
		if def, known := s.catalog.Items[item.ItemIndex]; known && spentElsewhere[def.FunctionIndex] {
			return models.Player{}, models.SpentItem{}, ErrItemUsedElsewhere
		}
	}
	item, _ := player.Item(serial)
	spent, ok := player.SpendUnit(serial)
	if !ok {
		return models.Player{}, models.SpentItem{}, ErrItemNotOwned
	}
	if def, known := s.catalog.Items[item.ItemIndex]; known {
		applyUseEffect(&player, def.FunctionIndex, def.RecordName)
	}
	return player, spent, s.players.SaveProgression(ctx, player)
}

// Items whose use changes the account (GameItem FunctionIndex; none is in a
// shop, reward or capsule table, so they come from GMs):
//
//	401  K/D Reset:    PvP kills, deaths and headshots back to 0
//	701  Record Reset: PvP games, wins, losses and draws back to 0
//	1801 Point Item:   the points in its record name (Point_Item_10000)
const (
	functionKDReset     = 401
	functionRecordReset = 701
	functionPointItem   = 1801
)

func applyUseEffect(player *models.Player, function int, record string) {
	switch function {
	case functionKDReset:
		r := &player.Records.PvP
		r.Kill, r.Death, r.Headshot = 0, 0, 0
	case functionRecordReset:
		r := &player.Records.PvP
		r.Games, r.Win, r.Lose, r.Draw = 0, 0, 0, 0
	case functionPointItem:
		if i := strings.LastIndexByte(record, '_'); i >= 0 {
			if n, err := strconv.ParseUint(record[i+1:], 10, 32); err == nil {
				player.Point += n
			}
		}
	}
}

// spentElsewhere are item functions used up by their own flow (the /rename
// command, the clan mark and clan name windows). "Use" from the inventory
// would just burn one without doing anything, so it is refused.
var spentElsewhere = map[int]bool{
	FunctionNicknameChange: true,
	FunctionClanMarkChange: true,
	FunctionClanNameChange: true,
}

// ErrItemUsedElsewhere: the item is applied by its own command or window.
var ErrItemUsedElsewhere = errors.New("item is applied by its own command, not used from the inventory")

// ResellItem removes an item and pays its ResellPoint.
func (s *PlayerService) ResellItem(ctx context.Context, steamID string, serial uint16) (models.Player, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	item, ok := player.Item(serial)
	if !ok {
		return models.Player{}, ErrItemNotOwned
	}
	def, known := s.catalog.Items[item.ItemIndex]
	if !known || !def.IsResell {
		return models.Player{}, ErrItemNotResellable
	}
	if player.InUse(serial) {
		return models.Player{}, ErrItemInUse
	}
	player.RemoveItem(serial)
	player.Point += def.ResellPoint
	return player, s.players.SaveProgression(ctx, player)
}

// DeleteItem throws an item away.
func (s *PlayerService) DeleteItem(ctx context.Context, steamID string, serial uint16) (models.Player, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	if player.InUse(serial) {
		return models.Player{}, ErrItemInUse
	}
	if !player.RemoveItem(serial) {
		return models.Player{}, ErrItemNotOwned
	}
	return player, s.players.SaveProgression(ctx, player)
}

// RepairItem charges an item's RepairPoint. Durability is not simulated, so the
// item itself does not change.
func (s *PlayerService) RepairItem(ctx context.Context, steamID string, serial uint16) (models.Player, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	item, ok := player.Item(serial)
	if !ok {
		return models.Player{}, ErrItemNotOwned
	}
	def, known := s.catalog.Items[item.ItemIndex]
	if !known || def.Durability == 0 {
		return models.Player{}, ErrItemNotRepairable
	}
	// Wear is not simulated, so an item at full durability has nothing to
	// repair (refused instead of charging for nothing).
	if item.Value >= uint32(def.Durability) {
		return models.Player{}, ErrNothingToRepair
	}
	if player.Point < def.RepairPoint {
		return models.Player{}, ErrInsufficientFunds
	}
	player.Point -= def.RepairPoint
	return player, s.players.SaveProgression(ctx, player)
}

// DeleteExpired drops every rental that has run out.
func (s *PlayerService) DeleteExpired(ctx context.Context, steamID string) (models.Player, []uint16, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, nil, err
	}
	removed := player.PurgeExpired(time.Now().UTC())
	if len(removed) == 0 {
		return player, nil, nil
	}
	return player, removed, s.players.SaveProgression(ctx, player)
}

// Rank is the player's 1-based position by exp, and how many players exist.
func (s *PlayerService) Rank(ctx context.Context, player models.Player) (uint32, uint32, error) {
	ahead, total, err := s.players.RankByExp(ctx, player.Exp)
	if err != nil {
		return 0, 0, err
	}
	return uint32(ahead + 1), uint32(total), nil
}

// RankChange records the player's current rank and returns the change since
// the day began (positive = climbed), for the profile's rank arrow.
func (s *PlayerService) RankChange(ctx context.Context, player models.Player, rank uint32) int32 {
	stored, found, err := s.players.Find(ctx, player.SteamID)
	if err != nil || !found {
		return 0
	}
	state := stored.RankState
	change, changed := state.Observe(rank, rankDay())
	if changed {
		_ = s.players.SetRankState(ctx, player.SteamID, state)
	}
	return change
}

func rankDay() int {
	y, m, d := time.Now().Date()
	return y*10000 + int(m)*100 + d
}

func (s *PlayerService) SetSilenced(ctx context.Context, steamID string, silenced bool) error {
	return s.players.SetSilenced(ctx, steamID, silenced)
}

// Bans lists every banned account.
func (s *PlayerService) Bans(ctx context.Context) ([]models.Player, error) {
	return s.players.Banned(ctx)
}

// LiftExpiredBans lifts every timed ban that has run out and returns the
// accounts it freed.
func (s *PlayerService) LiftExpiredBans(ctx context.Context, now time.Time) ([]models.Player, error) {
	banned, err := s.players.Banned(ctx)
	if err != nil {
		return nil, err
	}
	var lifted []models.Player
	for _, player := range banned {
		if !player.BanExpired(now) {
			continue
		}
		ok, err := s.players.LiftExpiredBan(ctx, player.SteamID, now)
		if err != nil {
			return lifted, err
		}
		if ok {
			lifted = append(lifted, player)
		}
	}
	return lifted, nil
}

// SetBan bans an account; nil lifts the ban.
func (s *PlayerService) SetBan(ctx context.Context, steamID string, ban *models.Ban) error {
	return s.players.SetBan(ctx, steamID, ban)
}

func (s *PlayerService) Reload(ctx context.Context, steamID string) (models.Player, error) {
	return s.load(ctx, steamID)
}

var ErrNotGiftable = errors.New("item cannot be gifted")

// ChargeGift takes the store price of a giftable item from the sender.
func (s *PlayerService) ChargeGift(ctx context.Context, steamID string, itemIndex uint32) (models.Player, models.Wallet, error) {
	def, ok := s.catalog.Items[itemIndex]
	if !ok {
		return models.Player{}, models.WalletNone, ErrItemUnknown
	}
	if !def.CanGift || !def.IsSell {
		return models.Player{}, models.WalletNone, ErrNotGiftable
	}
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, models.WalletNone, err
	}
	wallet, price := storePrice(def)
	if player.Balance(wallet) < price {
		return models.Player{}, models.WalletNone, ErrInsufficientFunds
	}
	player.Debit(wallet, price)
	return player, wallet, s.players.SaveProgression(ctx, player)
}

// GrantItems puts items into a player's inventory (a claimed gift, say).
func (s *PlayerService) GrantItems(ctx context.Context, steamID string, items []uint32) (models.Player, Grant, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, Grant{}, err
	}
	now := time.Now().UTC()
	g := Grant{LevelFrom: uint32(effectiveLevel(player))}
	g.LevelTo = g.LevelFrom
	for _, item := range items {
		s.grantItem(&player, item, now, &g)
	}
	return player, g, s.players.SaveProgression(ctx, player)
}

// GrantMissingPermanentGear grants one owned copy of each permanent item in
// the category. Repeating the grant preserves the existing copies.
func (s *PlayerService) GrantMissingPermanentGear(ctx context.Context, steamID string, group int) (models.Player, Grant, error) {
	indices := make([]uint32, 0)
	for index, item := range s.catalog.Items {
		if item.HighGroup == group && item.UseType == catalog.UseTypePermanent &&
			item.UseTime == 0 && s.catalog.StackIndex(index) == index {
			indices = append(indices, index)
		}
	}
	sort.Slice(indices, func(i, j int) bool { return indices[i] < indices[j] })

	for attempt := 0; attempt < 3; attempt++ {
		player, err := s.load(ctx, steamID)
		if err != nil {
			return models.Player{}, Grant{}, err
		}
		level := uint32(effectiveLevel(player))
		grant := Grant{LevelFrom: level, LevelTo: level}
		owned := make(map[uint32]bool, len(player.Inventory))
		for _, item := range player.Inventory {
			if !item.IsRental() {
				owned[s.catalog.StackIndex(item.ItemIndex)] = true
			}
		}

		player.Inventory = append([]models.InventoryItem(nil), player.Inventory...)
		now := time.Now().UTC()
		for _, index := range indices {
			if owned[index] {
				continue
			}
			before := len(grant.New)
			s.grantItem(&player, index, now, &grant)
			if len(grant.New) == before {
				return models.Player{}, Grant{}, ErrInventoryFull
			}
		}
		if len(grant.New) == 0 {
			return player, grant, nil
		}
		saved, applied, err := s.players.AppendPermanentItems(ctx, steamID, grant.New)
		if err != nil {
			return models.Player{}, Grant{}, err
		}
		if applied {
			return saved, grant, nil
		}
	}
	return models.Player{}, Grant{}, errors.New("inventory changed during the grant, try again")
}

// Catalog exposes the static game data the service works from.
func (s *PlayerService) Catalog() *catalog.Catalog { return s.catalog }

// PvETicketFunction is the FunctionIndex of the "Operation Plan" items
// (43510701-43510705, PVE_Ticket in GameItem.csv) that buy a PvE run.
const PvETicketFunction = 1701

// ErrNoTicket means the player owns no PvE ticket with uses left.
var ErrNoTicket = errors.New("no PvE ticket")

// ticketSerial finds an Operation Plan stack with uses left.
func (s *PlayerService) ticketSerial(player models.Player) (uint16, bool) {
	for _, item := range player.Inventory {
		if def, ok := s.catalog.Items[item.ItemIndex]; ok && def.FunctionIndex == PvETicketFunction && item.Value > 0 {
			return item.Serial, true
		}
	}
	return 0, false
}

// HasPvETicket reports whether a player can pay for a PvE run.
func (s *PlayerService) HasPvETicket(ctx context.Context, steamID string) (bool, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return false, err
	}
	_, ok := s.ticketSerial(player)
	return ok, nil
}

// SpendPvETicket takes one use off a player's Operation Plan.
func (s *PlayerService) SpendPvETicket(ctx context.Context, steamID string) (models.Player, models.SpentItem, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, models.SpentItem{}, err
	}
	serial, ok := s.ticketSerial(player)
	if !ok {
		return models.Player{}, models.SpentItem{}, ErrNoTicket
	}
	spent, _ := player.SpendUnit(serial)
	return player, spent, s.players.SaveProgression(ctx, player)
}

// GiveCurrency adds point and cash to an account (GM tool).
func (s *PlayerService) GiveCurrency(ctx context.Context, steamID string, point, cash uint64) (models.Player, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	player.Point += point
	player.Cash += cash
	return player, s.players.SaveProgression(ctx, player)
}

// GiveExp adds exp, paying any level-ups it crosses (GM tool).
func (s *PlayerService) GiveExp(ctx context.Context, steamID string, exp uint64) (models.Player, Grant, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, Grant{}, err
	}
	g := Grant{LevelFrom: uint32(effectiveLevel(player))}
	g.LevelTo = g.LevelFrom
	s.applyExp(&player, exp, time.Now().UTC(), &g)
	return player, g, s.players.SaveProgression(ctx, player)
}

// AddHits adds one report's body-part hit counters to the player's record.
// The fifth counter is different: the client reports a running total (the
// value it was last sent plus one per report), so a non-zero Miss replaces
// the saved one. Adding it doubled the saved value every match until it
// passed 16 bits, after which every report was rejected.
func (s *PlayerService) AddHits(ctx context.Context, steamID string, add models.HitRecord) (models.Player, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	h := &player.Records.Hit
	h.Head += add.Head
	h.Arms += add.Arms
	h.Body += add.Body
	h.Legs += add.Legs
	if add.Miss != 0 {
		h.Miss = add.Miss
	}
	return player, s.players.SaveProgression(ctx, player)
}
