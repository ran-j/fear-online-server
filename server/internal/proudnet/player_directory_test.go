package proudnet

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readCSV(t *testing.T, path string) [][]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, utf8BOM) {
		t.Errorf("%s has no UTF-8 marker for Excel", path)
	}
	rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, utf8BOM))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestPlayerDirectory(t *testing.T) {
	dir := t.TempDir()
	clock := time.Date(2026, 11, 17, 20, 0, 0, 0, time.Local)
	d, err := NewPlayerDirectory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.now = func() time.Time { return clock }

	d.Login("765", "Player94494", "ok")
	clock = clock.Add(time.Hour)
	d.Renamed("765", "=HYPERLINK(\"x\")")
	d.Login("765", "=HYPERLINK(\"x\")", "ok")
	d.Login("999", "Griefer", "refused: banned")

	players := readCSV(t, filepath.Join(dir, "players.csv"))
	if len(players) != 3 {
		t.Fatalf("players.csv rows %v", players)
	}
	var me []string
	for _, row := range players[1:] {
		if row[0] == "765" {
			me = row
		}
	}
	if me == nil {
		t.Fatal("no row for 765")
	}
	if me[1] != "'=HYPERLINK(\"x\")" {
		t.Errorf("a formula-looking name was written as %q", me[1])
	}
	if me[2] != "Player94494" || me[3] != "https://steamcommunity.com/profiles/765" ||
		me[4] != "2026-11-17 20:00:00" || me[5] != "2026-11-17 21:00:00" || me[6] != "2" || me[7] != "active" {
		t.Errorf("row %q", me)
	}

	logins := readCSV(t, filepath.Join(dir, "logins.csv"))
	if len(logins) != 4 || logins[3][3] != "refused: banned" {
		t.Errorf("logins.csv %v", logins)
	}

	again, err := NewPlayerDirectory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	row := again.rows["765"]
	if row == nil || row.Name != "=HYPERLINK(\"x\")" || row.Logins != 2 || len(row.Previous) != 1 {
		t.Fatalf("reloaded %+v", row)
	}
}
