package proudnet

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"go-service-template/pkg/logger"
)

// Event buffs: timed EXP / point bonuses for every match, one game mode or
// one map. The client keeps them from MissionS2C messages:
//
//	0x7768 NotifyEventBuffList [scalar n][Event::Buff]...
//	       Event::Buff = [u32 id][u8 type][u8 mode][u16 map][u8 kind]
//	                     [u16 ratio %][u8 unused]
//	       (ZNetwork reader sub_100C9750, store sub_10032BD0: kind 1 = EXP,
//	       2 = point, 3 = both get the ratio)
//	0x7769 NotifyClearEventBuff (empty): forget them all
//
// The menu copies them into g_anMonolithMultiplayerEvent* when it returns to
// the lobby (Multiplayer.RoomJoin_PostGameLeave) and shows "EXP +x%
// Point +y%" on rooms, modes and maps an event covers
// (_MapTableMgr.GetEventMapInfoByModeIndex / ByMapIndex, IsAllEvent). Its
// types are Enum.ETCEnum EventType_All 1, EventType_Mode 2, EventType_Map 3.
// Match pay adds the bonus, and the results screen lights bIsEventTime.
const (
	rmiNotifyEventBuffList  uint16 = 0x7768
	rmiNotifyClearEventBuff uint16 = 0x7769

	eventTypeAll  uint8 = 1
	eventTypeMode uint8 = 2
	eventTypeMap  uint8 = 3

	eventKindExp   uint8 = 1
	eventKindPoint uint8 = 2
	eventKindBoth  uint8 = 3

	maxEventPercent = 1000
)

// Event is one entry of the events file.
type Event struct {
	Name string `json:"name,omitempty"`
	Type string `json:"type"` // "all", "mode" or "map"
	// Mode is the MapInfo MapMode, for "mode": 1 Team Control Point,
	// 2 Demolition, 3 Knife, 4 Run Away, 5 Team Deathmatch, 6 Ghost, 7 PvE,
	// 8 Rag (the menu's mode index, fed by g_anMonolithMultiplayerMapTableMapMode).
	Mode  uint8  `json:"mode,omitempty"`
	Map   uint16 `json:"map,omitempty"` // MapInfo index, for "map"
	Exp   uint16 `json:"exp,omitempty"` // EXP bonus in percent
	Point uint16 `json:"point,omitempty"`
	// Start / End (RFC 3339) bound the event; empty means open-ended.
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`

	typ        uint8
	start, end time.Time
}

func (e *Event) parse() error {
	switch strings.ToLower(e.Type) {
	case "all", "":
		e.typ = eventTypeAll
	case "mode":
		e.typ = eventTypeMode
	case "map":
		e.typ = eventTypeMap
	default:
		return fmt.Errorf("event %q: unknown type %q (all, mode, map)", e.Name, e.Type)
	}
	if e.Exp > maxEventPercent || e.Point > maxEventPercent {
		return fmt.Errorf("event %q: bonus above %d%%", e.Name, maxEventPercent)
	}
	if e.Exp == 0 && e.Point == 0 {
		return fmt.Errorf("event %q: no exp or point bonus", e.Name)
	}
	for _, f := range []struct {
		raw string
		out *time.Time
	}{{e.Start, &e.start}, {e.End, &e.end}} {
		if f.raw == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, f.raw)
		if err != nil {
			return fmt.Errorf("event %q: bad time %q: %v", e.Name, f.raw, err)
		}
		*f.out = t
	}
	return nil
}

func (e Event) activeAt(now time.Time) bool {
	return (e.start.IsZero() || !now.Before(e.start)) && (e.end.IsZero() || now.Before(e.end))
}

func (e Event) covers(mapIndex uint32, mode uint8) bool {
	switch e.typ {
	case eventTypeMode:
		return e.Mode == mode
	case eventTypeMap:
		return uint32(e.Map) == mapIndex
	}
	return true
}

// Events holds the configured events, reloading the file when it changes.
type Events struct {
	mu      sync.Mutex
	path    string
	modTime time.Time
	list    []Event
	logger  logger.Interface
	// lastActive is the active set last told to players (event ids).
	lastActive string
}

// NewEvents loads path (a missing file means no events).
func NewEvents(path string, log logger.Interface) (*Events, error) {
	e := &Events{path: path, logger: log}
	_, err := e.reload()
	return e, err
}

// reload re-reads the file when it changed; it reports whether it did.
func (e *Events) reload() (bool, error) {
	if e == nil || e.path == "" {
		return false, nil
	}
	info, err := os.Stat(e.path)
	if os.IsNotExist(err) {
		e.mu.Lock()
		changed := len(e.list) > 0
		e.list, e.modTime = nil, time.Time{}
		e.mu.Unlock()
		return changed, nil
	}
	if err != nil {
		return false, err
	}
	e.mu.Lock()
	same := info.ModTime().Equal(e.modTime)
	e.mu.Unlock()
	if same {
		return false, nil
	}
	raw, err := os.ReadFile(e.path)
	if err != nil {
		return false, err
	}
	var list []Event
	if err := json.Unmarshal(raw, &list); err != nil {
		return false, fmt.Errorf("%s: %v", e.path, err)
	}
	for i := range list {
		if err := list[i].parse(); err != nil {
			return false, fmt.Errorf("%s: %v", e.path, err)
		}
	}
	e.mu.Lock()
	e.list, e.modTime = list, info.ModTime()
	e.mu.Unlock()
	return true, nil
}

// Active is the events running at now, with their wire ids (1-based
// position in the file, so an event keeps its id while the file is edited
// below it).
func (e *Events) Active(now time.Time) []activeEvent {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []activeEvent
	for i, ev := range e.list {
		if ev.activeAt(now) {
			out = append(out, activeEvent{id: uint32(i + 1), Event: ev})
		}
	}
	return out
}

type activeEvent struct {
	id uint32
	Event
}

// Bonus is the event EXP / point percent for a match on mapIndex in mode,
// and whether any event applies.
func (e *Events) Bonus(mapIndex uint32, mode uint8, now time.Time) (exp, point uint32, any bool) {
	if e == nil {
		return 0, 0, false
	}
	for _, ev := range e.Active(now) {
		if ev.covers(mapIndex, mode) {
			exp += uint32(ev.Exp)
			point += uint32(ev.Point)
			any = true
		}
	}
	if exp > maxEventPercent {
		exp = maxEventPercent
	}
	if point > maxEventPercent {
		point = maxEventPercent
	}
	return exp, point, any
}

// buffList builds NotifyEventBuffList. One row carries one ratio: an event
// with equal EXP and point bonuses is one "both" row, otherwise one row each
// (the menu shows the first row that matches a map or mode).
func buffList(active []activeEvent) []byte {
	var rows []byte
	n := 0
	add := func(ev activeEvent, kind uint8, ratio uint16) {
		rows = appendUint32(rows, ev.id)
		rows = append(rows, ev.typ, ev.Mode)
		rows = appendUint16(rows, ev.Map)
		rows = append(rows, kind)
		rows = appendUint16(rows, ratio)
		rows = append(rows, 0)
		n++
	}
	for _, ev := range active {
		switch {
		case ev.Exp > 0 && ev.Exp == ev.Point:
			add(ev, eventKindBoth, ev.Exp)
		default:
			if ev.Exp > 0 {
				add(ev, eventKindExp, ev.Exp)
			}
			if ev.Point > 0 {
				add(ev, eventKindPoint, ev.Point)
			}
		}
	}
	return append(EncodeVarInt(n), rows...)
}

// eventMessages is what a client is told about the running events: a clear,
// then the list.
func (e *Events) eventMessages(now time.Time) []Message {
	if e == nil {
		return nil
	}
	return []Message{
		{ID: rmiNotifyClearEventBuff},
		{ID: rmiNotifyEventBuffList, Body: buffList(e.Active(now))},
	}
}

// activeKey identifies the running set, to notice starts and ends.
func activeKey(active []activeEvent) string {
	ids := make([]string, 0, len(active))
	for _, ev := range active {
		ids = append(ids, fmt.Sprintf("%d:%d:%d:%d:%d:%d", ev.id, ev.typ, ev.Mode, ev.Map, ev.Exp, ev.Point))
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// Watch reloads the file and, when the running set changes (an event starts
// or ends, or the file was edited), tells every online player.
func (e *Events) Watch(sessions *SessionRegistry, interval time.Duration) {
	if e == nil {
		return
	}
	key := activeKey(e.Active(time.Now())) // Active takes e.mu itself
	e.mu.Lock()
	e.lastActive = key
	e.mu.Unlock()
	go func() {
		for range time.Tick(interval) {
			safely(e.logger, "events watch", func() { e.tick(sessions, time.Now()) })
		}
	}()
}

func (e *Events) tick(sessions *SessionRegistry, now time.Time) {
	if _, err := e.reload(); err != nil && e.logger != nil {
		e.logger.Error("events: " + err.Error())
	}
	active := e.Active(now)
	key := activeKey(active)
	e.mu.Lock()
	changed := key != e.lastActive
	e.lastActive = key
	e.mu.Unlock()
	if !changed {
		return
	}
	if e.logger != nil {
		e.logger.Info(fmt.Sprintf("events: %d running, telling everyone online", len(active)))
	}
	msgs := e.eventMessages(now)
	for _, steamID := range sessions.Online() {
		for _, s := range sessions.Sessions(steamID) {
			if sessionInMatch(s) {
				continue
			}
			for _, m := range msgs {
				_ = s.SendPlain(m)
			}
		}
	}
}
