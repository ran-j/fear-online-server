package proudnet

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"time"
)

// Admin panel support. The panel runs on the server PC and reaches the
// lobby's loopback-only /admin/* endpoints; these build what it shows.

// AdminPlayer is one online player.
type AdminPlayer struct {
	Name    string `json:"name"`
	SteamID string `json:"steamId"`
	Level   uint32 `json:"level"`
	Room    uint16 `json:"room,omitempty"`
	InMatch bool   `json:"inMatch"`
	GM      bool   `json:"gm"`
	Muted   bool   `json:"muted"`
}

// AdminRoom is one open room.
type AdminRoom struct {
	Number    uint16   `json:"number"`
	Title     string   `json:"title"`
	Map       string   `json:"map"`
	Players   []string `json:"players"`
	Max       uint8    `json:"max"`
	InMatch   bool     `json:"inMatch"`
	Dedicated bool     `json:"dedicated"`
	Locked    bool     `json:"locked"`
}

// AdminWorker is one connected dedicated match server.
type AdminWorker struct {
	ID   uint32 `json:"id"`
	Port uint16 `json:"port"`
	Room uint16 `json:"room,omitempty"`
	Busy bool   `json:"busy"`
}

// AdminStatus is the lobby's state for the admin panel.
type AdminStatus struct {
	At      time.Time     `json:"at"`
	Players []AdminPlayer `json:"players"`
	Rooms   []AdminRoom   `json:"rooms"`
	Workers []AdminWorker `json:"workers"`
}

// Status reports who is online, the open rooms and the match servers.
func (c *Commands) Status() AdminStatus {
	l := c.lobby
	out := AdminStatus{At: time.Now().UTC(), Players: []AdminPlayer{}, Rooms: []AdminRoom{}, Workers: []AdminWorker{}}
	for _, steamID := range l.sessions.Online() {
		var p AdminPlayer
		seen := false
		for _, s := range l.sessions.Sessions(steamID) {
			if sessionIsDedi(s) {
				continue
			}
			player, ok := resolvePlayer(s)
			if !ok {
				continue
			}
			if !seen {
				seen = true
				p = AdminPlayer{Name: player.Name, SteamID: steamID, Level: player.Level, GM: c.IsGM(player), Muted: player.Silenced}
			}
			if room := sessionRoom(s); room != nil {
				p.Room = room.Number
				if l.matches.isLive(room.Number) {
					p.InMatch = true
				}
			}
			if sessionInMatch(s) {
				p.InMatch = true
			}
		}
		if seen {
			out.Players = append(out.Players, p)
		}
	}
	sort.Slice(out.Players, func(i, j int) bool {
		return strings.ToLower(out.Players[i].Name) < strings.ToLower(out.Players[j].Name)
	})
	if l.rooms != nil {
		for _, room := range l.rooms.List() {
			r := AdminRoom{Players: []string{}}
			room.mu.RLock()
			r.Number, r.Title, r.Map, r.Max = room.Number, room.Title, room.MapName, room.MaxUsers
			r.Dedicated, r.Locked = room.Dedicated, room.Password != ""
			for _, u := range room.Users {
				r.Players = append(r.Players, u.Name)
			}
			room.mu.RUnlock()
			r.InMatch = l.matches.isLive(room.Number)
			out.Rooms = append(out.Rooms, r)
		}
	}
	out.Workers = l.dedis.adminList()
	return out
}

// adminList lists the connected dedicated servers.
func (p *DediPool) adminList() []AdminWorker {
	out := []AdminWorker{}
	if p == nil {
		return out
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, d := range p.servers {
		w := AdminWorker{ID: d.id, Port: d.port, Busy: d.room != nil}
		if d.room != nil && !d.released {
			w.Room = d.room.Number
		}
		out = append(out, w)
	}
	return out
}

// sessionRoomOrNil is sessionRoom that also takes no session (the admin
// panel's console).
func sessionRoomOrNil(session *Session) *Room {
	if session == nil {
		return nil
	}
	return sessionRoom(session)
}

// UseReportsFile keeps player reports at path (default reports.jsonl in the
// working directory, which a new lobby image does not keep).
func (m *Moderation) UseReportsFile(path string) {
	if path != "" {
		m.path = path
	}
}

// RecentReports is the last n player reports, newest first.
func (m *Moderation) RecentReports(n int) []report {
	m.mu.Lock()
	data, err := os.ReadFile(m.path)
	m.mu.Unlock()
	out := []report{}
	if err != nil {
		return out
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		var r report
		if json.Unmarshal([]byte(lines[i]), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}
