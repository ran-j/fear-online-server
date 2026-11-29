package proudnet

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// gmRoster is who may use GM commands. Owners come from GM_STEAM_IDS (and
// GM_NAMES) in the environment and cannot be changed in game; they add and
// remove the other GMs with /gm, and those are saved to a JSON file so they
// survive a restart.
type gmRoster struct {
	mu     sync.Mutex
	owners map[string]bool   // steam id
	names  map[string]bool   // lowercase character name (GM_NAMES)
	added  map[string]string // steam id -> character name when added
	path   string
}

var errGMOwner = errors.New("that player is an owner (set in the server's .env)")

func newGMRoster(names, steamIDs []string) *gmRoster {
	r := &gmRoster{owners: map[string]bool{}, names: map[string]bool{}, added: map[string]string{}}
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			r.names[strings.ToLower(n)] = true
		}
	}
	for _, id := range steamIDs {
		if id = strings.TrimSpace(id); id != "" {
			r.owners[id] = true
		}
	}
	return r
}

// load reads the saved GMs. A missing file is an empty list.
func (r *gmRoster) load(path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.path = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved struct {
		GMs map[string]string `json:"gms"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	for id, name := range saved.GMs {
		r.added[id] = name
	}
	return nil
}

func (r *gmRoster) save() error {
	if r.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(struct {
		GMs map[string]string `json:"gms"`
	}{r.added}, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(r.path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

func (r *gmRoster) isOwner(steamID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.owners[steamID]
}

func (r *gmRoster) isGM(steamID, name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, added := r.added[steamID]
	return r.owners[steamID] || added || r.names[strings.ToLower(name)]
}

// add reports whether the player was not a GM before.
func (r *gmRoster) add(steamID, name string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owners[steamID] {
		return false, nil
	}
	if _, ok := r.added[steamID]; ok {
		return false, nil
	}
	r.added[steamID] = name
	if err := r.save(); err != nil {
		delete(r.added, steamID)
		return false, err
	}
	return true, nil
}

// remove reports whether the player was an added GM.
func (r *gmRoster) remove(steamID string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owners[steamID] {
		return false, errGMOwner
	}
	name, ok := r.added[steamID]
	if !ok {
		return false, nil
	}
	delete(r.added, steamID)
	if err := r.save(); err != nil {
		r.added[steamID] = name
		return false, err
	}
	return true, nil
}

// list names the added GMs, sorted, plus how many owners there are.
func (r *gmRoster) list() ([]string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.added))
	for _, name := range r.added {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, len(r.owners)
}
