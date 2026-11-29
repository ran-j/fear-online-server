package proudnet

import (
	"bytes"
	"testing"
	"time"

	"go-service-template/internal/models"
)

func TestAppendRequestClanInfoCarriesTheApplicationDate(t *testing.T) {
	applied := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	clan := models.Clan{Name: "ABC", Applicants: []models.ClanApplicant{{SteamID: "7", AppliedAt: applied}}}

	got := appendRequestClanInfo(nil, clan, "7")

	want := []byte{
		0x03,
		'A', 0, 'B', 0, 'C', 0,
	}
	// Clan::Date: u16 year, u8 month, u8 day.
	want = append(appendUint16(want, 2026), 11, 19)

	if !bytes.Equal(got, want) {
		t.Fatalf("SendRequestClanInfo body = %x, want %x", got, want)
	}
}

func TestPackClanMarkClampsOversizedComponents(t *testing.T) {
	clan := models.Clan{Mark: [3]int32{0x1FFFF, 0x1FF, -1}}

	if got := packClanMark(clan); got != 0x00FFFFFF {
		t.Fatalf("packClanMark = %08x, want 00ffffff", got)
	}
}
