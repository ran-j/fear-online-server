package launcher

import (
	"bytes"
	"compress/zlib"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing"
	"unicode/utf16"

	"go-service-template/internal/assets"
)

// readPatchPackage decodes a launcher .pd package the way Launcher.exe does:
// [u32 size][0x800-byte UTF-16 name][3 x u64 FILETIME][u32 packed][zlib].
func readPatchPackage(t *testing.T, pd []byte) (name string, data []byte, written uint64) {
	t.Helper()
	if len(pd) < 4+0x800+24+4 {
		t.Fatalf("package too short: %d bytes", len(pd))
	}
	size := binary.LittleEndian.Uint32(pd[0:])
	units := make([]uint16, 0x400)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(pd[4+2*i:])
	}
	name = strings.TrimRight(string(utf16.Decode(units)), "\x00")
	o := 4 + 0x800
	written = binary.LittleEndian.Uint64(pd[o+16:])
	o += 24
	packed := int(binary.LittleEndian.Uint32(pd[o:]))
	o += 4
	if o+packed != len(pd) {
		t.Fatalf("package holds more than one file or is truncated: %d+%d != %d", o, packed, len(pd))
	}
	r, err := zlib.NewReader(bytes.NewReader(pd[o:]))
	if err != nil {
		t.Fatal(err)
	}
	data, err = io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if uint32(len(data)) != size {
		t.Fatalf("unpacked %d bytes, header says %d", len(data), size)
	}
	return name, data, written
}

func TestPatchedGameServerPackageMatchesPrerequisiteList(t *testing.T) {
	needLivePatch(t)
	pd, err := assets.FS.ReadFile("public/LivePatch/ClientFear/Prerequisite/game/gameserver.dll.pd")
	if err != nil {
		t.Fatal(err)
	}
	name, data, written := readPatchPackage(t, pd)
	if name != `game\GameServer.dll` {
		t.Fatalf("package writes %q", name)
	}
	// Steam verification can keep the timestamp from the previous patch even
	// when it restores the original DLL, which has the same file size.
	const previousGameServerWriteTime = 134395144766931136
	if written <= previousGameServerWriteTime {
		t.Fatalf("GameServer patch timestamp %d must be newer than the previous release", written)
	}

	raw, err := assets.FS.ReadFile("public/LivePatch/PrerequisiteList.xml")
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, (len(raw)-2)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2+2*i:])
	}
	list := string(utf16.Decode(units))
	sum := md5.Sum(data)
	want := fmt.Sprintf(`<Item Name="game\gameserver.dll" Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>`,
		len(data), written>>32, written&0xffffffff, hex.EncodeToString(sum[:]))
	if !strings.Contains(list, want) {
		t.Fatalf("PrerequisiteList.xml does not list the packaged file as\n%s", want)
	}
}

// d3.Arch01 is the client's GameItem table (CSV XOR 0x09). The packaged copy
// marks Nickname Change (44510202) as sold, which the stock table did not.
func TestItemTablePackageMatchesPrerequisiteList(t *testing.T) {
	needLivePatch(t)
	pd, err := assets.FS.ReadFile("public/LivePatch/ClientFear/Prerequisite/d3.arch01.pd")
	if err != nil {
		t.Fatal(err)
	}
	name, data, written := readPatchPackage(t, pd)
	if name != `d3.Arch01` {
		t.Fatalf("package writes %q", name)
	}
	raw, err := assets.FS.ReadFile("public/LivePatch/PrerequisiteList.xml")
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, (len(raw)-2)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2+2*i:])
	}
	sum := md5.Sum(data)
	want := fmt.Sprintf(`<Item Name="d3.arch01" Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>`,
		len(data), written>>32, written&0xffffffff, hex.EncodeToString(sum[:]))
	if !strings.Contains(string(utf16.Decode(units)), want) {
		t.Fatalf("PrerequisiteList.xml does not list the packaged file as\n%s", want)
	}
	plain := make([]byte, len(data))
	for i, b := range data {
		plain[i] = b ^ 9
	}
	if !bytes.Contains(plain, []byte("44510202,Nickname_Change,44510201,4,4,801,0,0,3600,2000,0,0,1,0,1,")) {
		t.Fatal("Nickname Change is not marked as sold in the packaged table")
	}
	if !bytes.Contains(plain, []byte("44510302,Clan_Name_Change,44510301,4,4,901,0,0,3600,2000,0,0,1,0,1,")) {
		t.Fatal("Clan Name Change is not marked as sold in the packaged table")
	}
}

func TestFreeForAllIsRegisteredInBothMenus(t *testing.T) {
	needLivePatch(t)
	// The startup and multiplayer movies share an ActionScript class registry.
	// The first movie to define Enum.GameModes wins.
	for _, movie := range []string{"main.gfx", "mp.gfx"} {
		t.Run(movie, func(t *testing.T) {
			data, err := assets.FS.ReadFile("public/LivePatch/ClientFear/Prerequisite/game/interface/menu/" + movie + ".pd")
			if err != nil {
				t.Fatal(err)
			}
			_, menu, _ := readPatchPackage(t, data)
			symbols := []string{"FREE_FOR_ALL", "Free for All", "GetModeDisplayText", "IsFreeForAllMatch", "CreateFreeForAllBoard", "DrawFreeForAllPanel", "SetFreeForAllScore"}
			if movie == "mp.gfx" {
				symbols = append(symbols, "SetFreeForAllScoreboard")
			}
			for _, symbol := range symbols {
				if !bytes.Contains(menu, []byte(symbol+"\x00")) {
					t.Errorf("menu package is missing Free for All symbol %q", symbol)
				}
			}
		})
	}
}

// Every package the launcher can download must match its PrerequisiteList
// entry (size, write time, md5), or the launcher fetches it again forever.
func TestEveryPatchPackageMatchesPrerequisiteList(t *testing.T) {
	needLivePatch(t)
	raw, err := assets.FS.ReadFile("public/LivePatch/PrerequisiteList.xml")
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, (len(raw)-2)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2+2*i:])
	}
	list := string(utf16.Decode(units))
	root := "public/LivePatch/ClientFear/Prerequisite"
	count := 0
	err = fs.WalkDir(assets.FS, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".pd") {
			return err
		}
		count++
		pd, err := assets.FS.ReadFile(path)
		if err != nil {
			return err
		}
		_, data, written := readPatchPackage(t, pd)
		item := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(path, root+"/"), ".pd"), "/", `\`)
		sum := md5.Sum(data)
		want := fmt.Sprintf(`<Item Name="%s" Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>`,
			item, len(data), written>>32, written&0xffffffff, hex.EncodeToString(sum[:]))
		if !strings.Contains(strings.ToLower(list), strings.ToLower(want)) {
			t.Errorf("%s does not match PrerequisiteList.xml; want\n%s", path, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count < 4 {
		t.Fatalf("only %d packages found", count)
	}
	if !strings.Contains(list, `<Item Name="game\worlds\mp\shop_matrix.wld"`) {
		t.Fatal("prerequisite list omits the shop world installed with the game")
	}
}
