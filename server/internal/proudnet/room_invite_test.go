package proudnet

import (
	"encoding/binary"
	"testing"

	"go-service-template/internal/models"
)

func TestInviteUserRowLayout(t *testing.T) {
	player := models.Player{SteamID: "76561198000200001", Name: "Raven", ClanName: "raven", Level: 5}
	row := appendInviteUser(nil, player)
	if got := binary.LittleEndian.Uint32(row); got != steamAccountID(player.SteamID) || got != 39934273 {
		t.Fatalf("invite id %d", got)
	}
	name, n, err := ReadProudString(row, 4)
	if err != nil || name != "Raven" {
		t.Fatalf("name %q %v", name, err)
	}
	clan, n2, err := ReadProudString(row, n)
	if err != nil || clan != "raven" {
		t.Fatalf("clan %q %v", clan, err)
	}
	if len(row) != n2+8+2 || row[n2+8] != 1 {
		t.Fatalf("tail %x: want 4 x u16 mark then isClan=1 and level", row[n2:])
	}
}
