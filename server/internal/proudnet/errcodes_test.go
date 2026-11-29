package proudnet

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"testing"

	"go-service-template/internal/models"
	"go-service-template/internal/services"
)

// Every reason the server sends must be a Z_Error key the English Loki.strdb
// has, or the client shows the generic message. The list was dumped from the
// game's string database (scratchpad z_errors.json) into testdata.
func TestEveryReasonHasAMessage(t *testing.T) {
	raw, err := os.ReadFile("testdata/z_errors.json")
	if err != nil {
		t.Skip("no testdata/z_errors.json")
	}
	var texts map[string]string
	if err := json.Unmarshal(raw, &texts); err != nil {
		t.Fatal(err)
	}
	for _, e := range errorReasons {
		if _, ok := texts[fmt.Sprint(e.reason)]; !ok {
			t.Errorf("%v -> %d has no Z_Error text", e.err, e.reason)
		}
	}
	for _, r := range []uint32{reasonWrongRoomNumber, reasonCannotJoin, reasonRoomFull, reasonWrongPassword, reasonNoRoom,
		reasonNotHost, reasonHostFailed, reasonNoOperationPlan, reasonNotWaiting, reasonNotInGame, reasonNoRoomFound,
		reasonNotEnoughPoints, reasonMaterialFirst, reasonMaterialFirst + 50} {
		if _, ok := texts[fmt.Sprint(r)]; !ok {
			t.Errorf("reason %d has no Z_Error text", r)
		}
	}
}

func TestCraftNamesTheMissingMaterial(t *testing.T) {
	recipe := uint32(92000102) // needs 49500301 x1, 49501201 x5, 49501801 x5
	items := NewItems(services.NewPlayerService(nil, loadCatalog(t), 0, 0), nil)
	player := models.Player{Inventory: []models.InventoryItem{{ItemIndex: 49500301, Value: 1}, {ItemIndex: 49501201, Value: 2}}}
	client, conn := net.Pipe()
	go func() {
		_ = items.failCraft(&Session{conn: conn}, player, recipe, services.ErrMaterialMissing)
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 1 || len(msgs[0].Body) != 4 {
		t.Fatalf("got %+v", msgs)
	}
	if got := binary.LittleEndian.Uint32(msgs[0].Body); got != reasonMaterialFirst+10 {
		t.Fatalf("reason %d, want %d (2nd material short)", got, reasonMaterialFirst+10)
	}
}
