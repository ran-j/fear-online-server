package proudnet

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-service-template/pkg/logger"
)

// PlayerDirectory keeps two spreadsheet files for whoever runs the server:
//
//	players.csv  one row per Steam account: character name, earlier names,
//	             Steam profile link, first and last login, login count
//	logins.csv   one line per login attempt, oldest first
//
// They live in a folder on the server PC only; nothing is served over the
// network. players.csv is rewritten as a whole, so it is also the store this
// directory reloads on start. If a file is open in Excel (which locks it), the
// write is retried on the next event.
type PlayerDirectory struct {
	mu      sync.Mutex
	dir     string
	logger  logger.Interface
	rows    map[string]*directoryRow
	pending [][]string // login lines not yet written
	dirty   bool
	now     func() time.Time
}

type directoryRow struct {
	SteamID   string
	Name      string
	Previous  []string
	FirstSeen string
	LastSeen  string
	Logins    int
	Status    string
}

var directoryHeader = []string{"Steam ID", "Character name", "Previous names", "Steam profile", "First login", "Last login", "Logins", "Status"}
var loginHeader = []string{"Time", "Steam ID", "Character name", "Result"}

const directoryTime = "2006-01-02 15:04:05"

// utf8BOM makes Excel read non-English names correctly.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

func NewPlayerDirectory(dir string, log logger.Interface) (*PlayerDirectory, error) {
	d := &PlayerDirectory{dir: dir, logger: log, rows: map[string]*directoryRow{}, now: time.Now}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return d, d.load()
}

func (d *PlayerDirectory) playersPath() string { return filepath.Join(d.dir, "players.csv") }
func (d *PlayerDirectory) loginsPath() string  { return filepath.Join(d.dir, "logins.csv") }

func (d *PlayerDirectory) load() error {
	data, err := os.ReadFile(d.playersPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, utf8BOM))).ReadAll()
	if err != nil {
		return fmt.Errorf("read %s: %w", d.playersPath(), err)
	}
	for i, rec := range records {
		if i == 0 || len(rec) < len(directoryHeader) {
			continue
		}
		logins, _ := strconv.Atoi(rec[6])
		row := &directoryRow{
			SteamID: rec[0], Name: unguardCell(rec[1]),
			FirstSeen: rec[4], LastSeen: rec[5], Logins: logins, Status: rec[7],
		}
		for _, name := range strings.Split(rec[2], "; ") {
			if name = unguardCell(name); name != "" {
				row.Previous = append(row.Previous, name)
			}
		}
		d.rows[row.SteamID] = row
	}
	return nil
}

// Login records a login attempt; result is "ok" or why it was refused.
func (d *PlayerDirectory) Login(steamID, name, result string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	at := d.now().Format(directoryTime)
	row := d.row(steamID, at)
	d.rename(row, name)
	row.LastSeen = at
	if result == "ok" {
		row.Logins++
		row.Status = "active"
	} else {
		row.Status = result
	}
	d.dirty = true
	d.pending = append(d.pending, []string{at, steamID, guardCell(name), result})
	d.flush()
}

// Renamed records a character name change.
func (d *PlayerDirectory) Renamed(steamID, name string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rename(d.row(steamID, d.now().Format(directoryTime)), name)
	d.dirty = true
	d.flush()
}

func (d *PlayerDirectory) row(steamID, at string) *directoryRow {
	row, ok := d.rows[steamID]
	if !ok {
		row = &directoryRow{SteamID: steamID, FirstSeen: at}
		d.rows[steamID] = row
	}
	return row
}

func (d *PlayerDirectory) rename(row *directoryRow, name string) {
	if name == "" || name == row.Name {
		return
	}
	if row.Name != "" {
		row.Previous = append(row.Previous, row.Name)
	}
	row.Name = name
}

// flush writes whatever is outstanding. Failures (usually the file is open in
// Excel) are logged and retried on the next event.
func (d *PlayerDirectory) flush() {
	if len(d.pending) > 0 {
		if err := d.appendLogins(); err != nil {
			d.warn("logins.csv", err)
		} else {
			d.pending = nil
		}
	}
	if d.dirty {
		if err := d.writePlayers(); err != nil {
			d.warn("players.csv", err)
		} else {
			d.dirty = false
		}
	}
}

func (d *PlayerDirectory) warn(file string, err error) {
	if d.logger != nil {
		d.logger.Info(fmt.Sprintf("player directory: %s not written (open in another program?), will retry: %v", file, err))
	}
}

func (d *PlayerDirectory) appendLogins() error {
	path := d.loginsPath()
	_, statErr := os.Stat(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if errors.Is(statErr, os.ErrNotExist) {
		if _, err := f.Write(utf8BOM); err != nil {
			return err
		}
		if err := w.Write(loginHeader); err != nil {
			return err
		}
	}
	if err := w.WriteAll(d.pending); err != nil {
		return err
	}
	return f.Sync()
}

func (d *PlayerDirectory) writePlayers() error {
	rows := make([]*directoryRow, 0, len(d.rows))
	for _, row := range d.rows {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].LastSeen > rows[j].LastSeen })

	var buf bytes.Buffer
	buf.Write(utf8BOM)
	w := csv.NewWriter(&buf)
	_ = w.Write(directoryHeader)
	for _, row := range rows {
		previous := make([]string, len(row.Previous))
		for i, name := range row.Previous {
			previous[i] = guardCell(name)
		}
		_ = w.Write([]string{
			row.SteamID, guardCell(row.Name), strings.Join(previous, "; "),
			"https://steamcommunity.com/profiles/" + row.SteamID,
			row.FirstSeen, row.LastSeen, strconv.Itoa(row.Logins), row.Status,
		})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}
	tmp := d.playersPath() + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, d.playersPath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// guardCell stops a player-chosen name from running as a spreadsheet formula
// when the file is opened in Excel.
func guardCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func unguardCell(s string) string {
	if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@\t\r", rune(s[1])) {
		return s[1:]
	}
	return s
}
