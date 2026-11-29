package proudnet

import (
	"bytes"
	"testing"
)

// The stock ZNetwork stub reads four bytes after the address; a short row
// leaves the client's "dial the host" flag as stack garbage.
func TestNotifyHostServerRowCarriesFourFlags(t *testing.T) {
	addr := appendUint16(WriteProudString(nil, "10.0.0.5"), lithTechPort)

	cases := []struct {
		isHost, intrude bool
		want            []byte
	}{
		{true, false, []byte{1, 0, 0, 0}},
		{false, false, []byte{0, 0, 0, 0}},
		{false, true, []byte{0, 1, 1, 0}},
	}
	for _, c := range cases {
		row := notifyHostServerRow("10.0.0.5", lithTechPort, c.isHost, c.intrude)
		if !bytes.HasPrefix(row, addr) {
			t.Fatalf("row does not start with the address: % x", row)
		}
		if got := row[len(addr):]; !bytes.Equal(got, c.want) {
			t.Errorf("isHost=%v intrude=%v: flags % x, want % x", c.isHost, c.intrude, got, c.want)
		}
	}
}

func TestMatchSnapshotCarriesPerkFlagAndFullInGameItem(t *testing.T) {
	room := &Room{MapIndex: 704, PerkUse: true}
	info := matchMapInfo(room)
	if len(info) != 6 || info[5] != 1 {
		t.Fatalf("map info %x: want 6 bytes ending in the perk flag", info)
	}
	room.PerkUse = false
	if info := matchMapInfo(room); info[5] != 0 {
		t.Fatalf("perk flag set with perks off: %x", info)
	}
	if got := len((&Lobby{eventDrop: DefaultEventDrop}).inGameItemRow()); got != 7 {
		t.Fatalf("in-game item row is %d bytes, the client reads 7", got)
	}
}
