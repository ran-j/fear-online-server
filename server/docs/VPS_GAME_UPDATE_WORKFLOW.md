# F.E.A.R. Online VPS and game update handoff

Updated November 22, 2026, Chicago time. Read this alongside the current task, the local code, and the live service state. The VPS can be ahead of the general hosting notes in `server/docs/HOSTING.md`.

## Where the game runs

| Component | Current location |
| --- | --- |
| Windows workspace | `C:/fear-online-server` |
| Windows game install | `C:/Program Files (x86)/Steam/steamapps\common\FEAR Online` |
| Game engine and installed assets | Under `FEAR_Online\` in that install. The multiplayer HUD is `FEAR_Online\Game\Interface\menu\mp.gfx`. |
| Production host | your VPS host VPS at `203.0.113.10`, Linux x86-64 |
| Production Compose project | `/opt/fear-online`, using `/opt/fear-online/compose.yaml` |
| `fear-service` | Go lobby, login and launcher patch service. TCP 30003 for the lobby, TCP 8080 for HTTP. Image tag used by Compose is `server-fear-service:latest`. |
| `loki`, `loki-2`, `loki-3` | Three LokiServer instances under Wine. UDP 27901, 27902 and 27903. One match per worker. |
| `mongo` | MongoDB 7 with a persistent volume. TCP 27017 is internal to the production Compose network. |

Use the existing SSH configuration from the Windows machine. The private key is `%USERPROFILE%\.ssh\fear-vps-ed25519` and the pinned host key file is `%USERPROFILE%\.ssh\fear-vps-known-hosts`. Keep the contents of private keys, `.env`, and Steam and Mongo credentials out of chats, commands that print them, and release artifacts. Keep strict Steam and launcher login settings for the public server.

```powershell
$fearSshDir = Join-Path $env:USERPROFILE '.ssh'
$fearVpsKey = Join-Path $fearSshDir 'fear-vps-ed25519'
$fearKnownHosts = Join-Path $fearSshDir 'fear-vps-known-hosts'
$fearSsh = @(
    '-o', 'BatchMode=yes',
    '-o', 'ConnectTimeout=8',
    '-o', 'StrictHostKeyChecking=yes',
    '-o', "UserKnownHostsFile=$fearKnownHosts",
    '-o', 'HostKeyAlgorithms=rsa-sha2-512,rsa-sha2-256',
    '-o', 'IdentitiesOnly=yes',
    '-i', $fearVpsKey
)
ssh.exe @fearSsh root@203.0.113.10 'cd /opt/fear-online && docker compose ps'
```

Verify a changed SSH host key with the VPS console before updating the pin. The checked-in `server/docker-compose.yml` is the local setup. Keep the production-specific Loki workers, ports, volumes, and configuration in the live Compose file.

## Decide which part to change

| Change | Start here |
| --- | --- |
| Room rules, rotation, match starts, scores, or results | `server/internal/proudnet`. Start with `room_settings.go`, `game_start.go`, `game_session.go`, `game_round.go`, and `match_rounds.go` as applicable. |
| Items, mode definitions, or map catalog | `server/internal/catalog/data`. Check the corresponding installed asset, client data table, and match host data before deciding what to ship. |
| Lobby menu or HUD | Scaleform ActionScript 2 in `main.gfx` and `mp.gfx`. Inspect the current assets with JPEXS FFDec. Shared classes can be registered by the startup movie before the multiplayer movie loads. |
| Match host behavior | LokiServer and the deployed game binaries and data. Inspect the server-side files and the Wine worker configuration. The `ZNetwork.dll` adapter lives under `dlls_stubs/znetwork_stub`. |
| Client patch delivery | `server/internal/assets/public/LivePatch` and `server/internal/launcher/handlers`. |

1. Start from the live behavior and the exact installed files involved. Use a relevant screenshot, the server log around the match, or a local reproduction. For protocol questions, see `server/docs/ZNETWORK_RMI_IDS.md`, `server/docs/ZNETWORK_RMI_FORMATS.md`, and the handler and its tests. Some notes in `PROGRESS.md` describe older deployments.
2. Trace the whole feature. For an original map, that means its world and dependencies, a catalog entry for each supported mode, the host or rotation menu, and the same map assets on the client and Loki host. For a UI change, trace the live event, ActionScript data, and the element that actually draws the result. Confirm IDs, mode conditions, spawn points, and teardown where they apply.
3. Extract or edit a working copy. For AS2, export scripts from the latest deployed GFX, compile the changed scripts into a new GFX, then re-export that GFX and inspect the compiled methods and their callers. Past working copies under `%TEMP%\fear-model-work-*` can help explain a patch. They are temporary and may be missing in another chat. The embedded `.pd` files are the durable baseline for recovering the released GFX.
4. Run the Go suite from `server` with `go test ./...`. Add or extend a targeted regression test when the failure would otherwise go uncaught. Test gameplay with the usual launcher and a dedicated worker. Check a second match in the same room when changing match lifecycle.

## Package a client change

The launcher looks up an install-relative path in the UTF-16 `PrerequisiteList.xml` beside the `ClientFear` directory under `server/internal/assets/public/LivePatch`. Modified files are served from `ClientFear/Prerequisite/<install-relative path>.pd`, such as `ClientFear/Prerequisite/game/interface/menu/mp.gfx.pd`. HTTP clients fetch `/LivePatch/ClientFear/steam_prerequisitelist.xml`.

The launcher package format is little-endian. It contains a 4-byte unpacked size, a 2048-byte UTF-16LE filename field, three 8-byte Windows FILETIME values, a 4-byte compressed size, and zlib data beginning at offset `0x820`. When replacing an existing package, preserve its filename bytes and update the write timestamp and both sizes. In the manifest, update the matching `Item` with the unpacked size, the upper and lower halves of that exact write timestamp, and the MD5 of the unpacked file as `CRC`. Use a newer timestamp than the last release so launcher clients detect the change. Preserve the manifest encoding and other entries. See `server/internal/launcher/handlers/patch_package_test.go`.

For a new asset, include each file the game actually needs and check its install-relative path, file type, and dependencies. Verify that the public package unpacks byte for byte to the intended file, then start the game through the regular launcher. Restart an already running game so its HUD and data load again.

Publish the manifest after its packages are in place. On the VPS, `fear-client-update-notice.timer` checks the manifest the launcher actually receives every 30 seconds. When the manifest changes, it uses the existing lobby announcement to tell connected players to close the game and reopen the launcher after their match. It records the last announced manifest and retries if the notice request fails. Use `journalctl -u fear-client-update-notice.service -n 20 --no-pager` to check delivery counts. The first check on a new VPS records the current manifest as its baseline.

For the local fast-cache Windows launcher, `server/scripts/enable-buffered-launcher-checks.py --auto-start` can enable automatic launch. Pass the game install folder as the positional argument. The updater validates and backs up both the main launcher and its cached copy. The auto-start behavior runs through the normal Start action after a successful check or patch.

## Publish a Go or launcher update

Launcher assets are embedded into the Go binary. A new client package or manifest requires rebuilding and rolling out `fear-service`. A host-side world, data, or DLL change can also require updating and restarting the Loki workers separately.

1. From the Windows workspace's `server` directory, build a Linux amd64 binary and record its SHA-256.

   ```powershell
   $env:GOOS = 'linux'
   $env:GOARCH = 'amd64'
   $env:CGO_ENABLED = '0'
   $fearRelease = Join-Path $env:TEMP 'fear-release'
   New-Item -ItemType Directory -Force -Path $fearRelease | Out-Null
   $fearBinary = Join-Path $fearRelease 'go-service'
   go build -trimpath -ldflags '-s -w' -o $fearBinary ./cmd/fear-online-server
   if ($LASTEXITCODE -ne 0) { throw 'Go release build failed' }
   Get-FileHash -LiteralPath $fearBinary -Algorithm SHA256
   ```

2. Create a unique staging directory on the VPS with `mktemp -d /root/fear-release.XXXXXXXX`. Upload the binary with `scp.exe @fearSsh` and verify its SHA-256 there before using it. Use the currently running image as the base and save its ID for rollback.

   ```bash
   cd /opt/fear-online
   stage=/root/fear-release.REPLACE_WITH_STAGE
   release_tag=server-fear-service:REPLACE_WITH_RELEASE
   previous_image=$(docker inspect --format '{{.Image}}' "$(docker compose ps -q fear-service)")
   printf '%s\n' "$previous_image" > "$stage/previous-image"
   docker tag "$previous_image" server-fear-service:before-release
   chmod 0755 "$stage/go-service"
   printf 'FROM server-fear-service:before-release\nCOPY go-service /usr/local/bin/go-service\n' > "$stage/Dockerfile"
   docker build --pull=false -t "$release_tag" "$stage"
   ```

3. Check recent lobby logs for rooms starting and players joining and leaving. A player can leave a match while staying seated in the room. Wait for active matches to finish before restarting the lobby. Tag the new image and recreate only `fear-service`.

   ```bash
   docker compose logs --since 20m fear-service | grep -E 'starting |joined the match|left the match|finished after round|match broken off'
   docker tag "$release_tag" server-fear-service:latest
   docker compose up -d --no-deps --no-build --force-recreate --wait --wait-timeout 35 fear-service
   ```

4. Verify `http://203.0.113.10:8080/alive` returns `{"alive":true}`, all three Loki workers rejoin in the lobby log, and the public patch files match the manifest. Keep the previous image until live validation passes. If the release fails, retag the ID saved in `$stage/previous-image` as `server-fear-service:latest` and rerun the same targeted Compose command. Avoid taking the entire stack down or removing its database volume for a routine update.

## Free for All status at this handoff

- Mode 9 uses up to 16 players and a 50-kill target. Test individual kills on the top bar and kills, deaths, and assists in Tab.
- The server records deaths and sends per-player score rows. The published HUD patch keeps Free for All totals through native roster refreshes. It uses the existing score callbacks and the native death event, with both HUD views reading the same totals.
- The player confirmed that the scoreboard updates in a live match. The separate same-room restart fix was confirmed in the live logs.
- The killfeed now looks up killer, victim, and assist names in the same Free for All roster. The compiled HUD checks cover those three names, the stock lookup fallback, and localized death labels. A live match is the remaining check for the killfeed.
- The kill medals use the same roster to identify the local killer and resolve the victim's name and rank. The game has a movie clip named `HUD`, so medal code explicitly reads type, icon, and timing constants from `_global.HUD.CHUDKillMark`. Checks cover the queued type, distinct Headshot, Fast Zoom, and Revenge audio, and dismissal timing. A live match is the remaining playback check.

## Gun Game

Gun Game is a rule set on top of Free for All, with no client changes. A Free for All room whose title contains "Gun Game" (or "gungame", "[GG]") plays it. The rules live in `server/internal/proudnet/gun_game.go`. Each match draws a ladder of 15 weapons: a pistol, 13 primaries in random order, and a melee weapon. Every kill moves the killer up one step, a melee kill sets the victim back one, and a kill on the last step wins. If time runs out, the player furthest up the ladder wins, with the usual sudden death on a shared lead.

A player carries only the ladder weapon, plus the default knife until the last step. The lobby replaces every loadout sent into the match and re-sends it as `NotifyUserWeaponInfo` 0x925D on each kill. GameServer.dll fills a weapon slot holding 0 with its default and leaves a slot empty when the item index is unknown, so the dedicated server's rows hold an unknown index (1) in the slots to empty. The same rows carry a marker in the fifth weapon slot when the swap should happen now; the ZNetwork proxy (`gun_game_weapon_change` in `dlls_stubs/znetwork_stub/proxy.c`) sees it in the WEAPON_CHANGE host callback and runs GameServer.dll's live swap (`SetPVEWeaponSlot_UJ`, otherwise PvE only). Without the marker, or if the swap faults, the weapon arrives with the next respawn.

The HUD, scoreboard and results are the Free for All ones. The score rows players receive count ladder steps as kills, so the scoreboard sorts by ladder and the top bar reads "step/15". Experience is paid by final place: 100 for last place and 100 more for each place above.

Gun Game has its own entry on the host screen. The map table (`e3.Arch01`, `server/internal/catalog/data/MapInfo.csv`) lists every Free for All map a second time 1000 lower (8213 is 9213's map) with a goal of 15. To the game these rows are Free for All maps; only two places tell them apart. The lobby treats a room on one as Gun Game (`gunGameMap`). The menu script lists them as a separate "Gun Game" mode: `Common.ModeInfo.IsGunGameRow`, `Common.ModeInfoManager.GetModeInfoForRow`, one line in `Common.RoomInfo` and one in `OutGame.WaitRoom.ChangeRoomOptionPopup`, in both `mp.gfx` and `main.gfx`. The edited sources are in `server/scripts/gun-game-menu/scripts`; they were imported with JPEXS (`ffdec-cli -importScript live.gfx new.gfx <folder>`), which recompiles only those four classes. After any such import, disassemble both files and check that no other block changed, and run `fix-hud-global-refs.py`. A room whose title says "Gun Game" on a normal Free for All map still plays Gun Game.


## Anti-cheat switched off (x3.xem replacement, 2026-11-25)

The client's XIGNCODE3 loader, `XignCode_R\x3.xem`, is replaced by a 4.6 KB
do-nothing DLL built from `dlls_stubs/x3_stub` (`cmake --build build2 --config
Release --target x3_stub`, output `build2/dist/Release/x3.xem`). ZNetwork.dll
asks its one export (ordinal 1) for functions 1, 26, 22, 3 at start-up and 4, 2
at shutdown; all succeed and do nothing, so `xnina.xem` is never mapped and no
driver is installed. Reason: the hand-mapped anti-cheat was the best candidate
for a login crash (Engine.exe 0xC00001A5, faulting module "unknown") on a
player's PC, and this lobby never used it.

- Published through the launcher: `ClientFear/Prerequisite/xigncode_r/x3.xem.pd`
  in the patch overlay plus the `xigncode_r\x3.xem` manifest entry (size 4608,
  md5 `e06da83a…`). Stage and previous manifest: `/opt/fear-online/x3-stub-20261125`.
  Scripts: `server/scripts/x3-stub/`.
- The lobby's built-in copy (`internal/assets/public/LivePatch`) carries the
  same package and entry.
- The original file is kept in `client_files/xigncode-original/x3.xem`
  (md5 `664184c8…`). `xnina.xem` is still listed and downloaded but nothing
  loads it.
- Roll back: put `previous/PrerequisiteList.xml` back in the overlay and delete
  the overlay's `xigncode_r/x3.xem.pd`; the launcher then restores the original.

## PvE checkpoints (2026-11-25)

When every player in a Scenario or Run Away match is down, the lobby restarts
the round they died in instead of ending the match (scenario) or moving on to
the next round (Run Away, which put players past the part of the map they had
not finished). GameServer.dll places all players at the start points tagged
with the round number in NotifyRoundBegin, so the restart is NotifyRoundEnd
followed by the same round number (`Room.retryRound`, `checkScenarioDefeat`).

- Three wipes in a row within 20 s of the round start end the mission.
- If the host has not begun the round again 30 s after the restart, the match
  ends as lost (the behaviour before this change).
- A round failed by the map (`EndRoundPveFail`, e.g. the bomb in Act01Ms02) or
  by its timer still ends the mission.
- The worker's 13-minute round time now applies to Free for All and Gun Game
  maps only (map index 8000..9999); Scenario and Run Away rounds keep 15.

Deployed as `server-fear-service:pve-checkpoint-20261125` with proxy
`aa4aeb4c...`; stage `/root/fear-pve-checkpoint-20261125`, scripts in
`server/scripts/pve-checkpoint/`. `smoke-cp.sh <stage> <map> 1` loads a map on
a real worker and sends a round end (`LOKI_SMOKE_ROUND_RESTART=1`).

## King of the Hill (2026-11-26)

A Team Deathmatch room on a dedicated server whose title contains "koth" or
"king of the hill" plays King of the Hill: a team scores one point for every
second only its players stand in the zone, the first team to 250 wins, and
the zone moves every minute. The top bar shows the hill points (the team score
row is one byte per team, hence 250 and not 300). When time runs out (25
minutes: the room's goal / 10) the team with more points wins.

- Lobby: `internal/proudnet/koth.go` (rules, score, when the hill moves).
- Worker: `dlls_stubs/znetwork_stub/proxy.c`, "king of the hill". It picks the
  spot: a random place players have walked on level ground, not near a spawn
  point of the map, at least 9 m from the hill before it, on the ground floor
  where the map has storeys. It spawns the game's `CYMap_TeamArea_8x8` glow on
  a `SpecialFX` object and a `CP1_Neutral` nav marker (HUD icon), and reports
  the seats of the living players inside the zone. World units are centimetres.
  Tunables on the worker: `FEAR_KOTH_RADIUS` (400), `FEAR_KOTH_HEIGHT` (170),
  `FEAR_KOTH_FLOOR` (88), `FEAR_KOTH_EFFECT`, `FEAR_KOTH_ICON`.
- The score row (NotifyTeamScore) goes to the dedicated server too: only the
  host passes it on to the players' HUD.
- The two sides talk through the control point messages (lobby -> dedi
  NotifyOccupy `[0xFB][1][hill]`; dedi -> lobby RequestOccupy
  `[seats lo][seats hi][0xF0]` and `[hill][0][0xF1]`).
- Smoke: `scripts/koth/smoke-koth.sh <stage> 515` hosts a map on a real worker
  with `FEAR_KOTH_TEST=1` and places two hills at a start point.

Deployed as `server-fear-service:koth-20261126` with proxy `1c6d52e6...`;
stage `/root/fear-koth-20261126`. Not on the host screen yet: the mode is
chosen by the room title.

## King of the Hill on the host screen (2026-11-26)

Same scheme as Gun Game. The map table has 11 King of the Hill rows (7515,
7525, 7518, 7522, 7529, 7517, 7531, 7540-7543): the Team Deathmatch rows
again with MapIndex + 7000, Time 25 and Kill 250. The menu classes
`Common.ModeInfo` (`m_bKoth`, `IsKothRow`: TableMapIndex 7000..7999, name
"King of the Hill") and `Common.ModeInfoManager.GetModeInfoForRow` list them
as their own mode; the sources are in `scripts/gun-game-menu/scripts`, rebuilt
into both `mp.gfx` and `main.gfx` with FFDec `-importScript` (only those two
classes differ from the previous files at bytecode level). The lobby treats a
room on a 7xxx map as King of the Hill whatever its title (`kothMap`).

Rollout order matters: lobby and worker map table first, client packages
after (`scripts/koth-menu/deploy.sh` does both; stages
`/root/fear-kothmenu-20261126` and `/opt/fear-online/kothmenu-20261126`).

## Modes update (2026-11-26): hill placement, Gun Game last step, chat, mode switch

One rollout (`scripts/modes-update/deploy.sh`; stages
`/root/fear-modes-20261126` and `/opt/fear-online/modes-20261126`), server
side first, client packages after.

- **Where the hill goes.** The draw among the usable spots is weighted
  (`koth_weight` in the worker proxy): towards the middle of the map, half way
  between the two teams' start points (GameStartPoint +21 is the engine team,
  0 = room team 1); towards the team that is behind (lobby -> dedi
  `[0xFB][3][100 + lean]`, lean -30..30, `kothLean`: a lead of a quarter of
  the goal is the full lean); and against the side the hills so far favoured
  (`koth.debt`). Maps whose start points carry no team (the F.E.A.R. 2 maps)
  have no sides: there the middle is the middle of where players have walked.
- **Gun Game.** The proxy checks every living player twice a second
  (`gun_game_enforce`) and takes away any weapon that is not in an unstripped
  slot of the seat's row, so the last step keeps only the melee weapon after a
  respawn too.
- **Chat.** Chat rows carry their real type (all 1, team 2, whisper 3, clan
  4); type 0 is "system" to the client, which showed every speaker as System.
  In-match team chat in a mode without teams goes to everybody. In-match lines
  that are refused are logged now.
- **Mode names.** The map table's ModeDisplay column is `KingOfTheHill` for
  the 7xxx rows and `GunGame` for the 8xxx rows; `Enum.GameModes
  .GetModeDisplayText` names them (they showed as Death Match / Free for All).
  The client's e3.Arch01 is the whole table again (CRLF, XOR 0x09), not an
  append.
- **Mode switch inside a room.** `OutGame.WaitRoom.ChangeRoomOptionPopup`
  lists every open mode and both mode groups (it was pinned to the room's
  mode by `nONEMODE`; match rooms still are). The lobby already took the mode
  from the map of the settings request; it now deals the players out over two
  teams again when a room leaves a PvE mode, and tells the room the rules of a
  newly chosen Gun Game / King of the Hill.

## Worker logs are kept (2026-11-26)

Each match worker's `/work` is a tmpfs that is emptied whenever the worker
restarts, which is after every match, so `Game/znetwork_proxy.log` (the only
record of what the engine side did: hill draws, Gun Game weapon removal, the
mirrored EngineServer console) was gone by the time anyone looked. The worker
entrypoint in `compose.override.yaml` now points that file at
`/logs/znetwork_proxy-<port>-<start time>.log`, and `/logs` is the host folder
`/opt/fear-online/worker-logs` (owner 10002). One file per worker start; files
older than 14 days are deleted at the next start. Scripts:
`server/scripts/worker-logs/` (`apply.sh` recreates the three workers only and
aborts with a player on; the previous override is kept beside it as
`compose.override.before-worker-logs.*.yaml`).

## Crash on closing the game (GameClient.dll patch, 2026-11-26)

Closing the game window ended in an Application Error every time: Engine.exe
0xC0000005 in GameClient.dll at +0x34C0F4. It is a stock bug. The item
table's destructor (`sub_1007CB20`, a static object, run when the engine
frees GameClient.dll on a clean quit) destroys its CSV/.Arch01 parser member
twice: through the parser's virtual destructor and then directly. Both end in
`sub_1034C0E0`, which frees the parser's two maps and clears their head
pointers; the second pass reads through the cleared head.

- Reproduced without the game: a 32-bit program that loads `Game\GameClient.dll`
  (with LTMemory.dll, GameDatabase.dll, steam_api.dll beside the program and
  the stock ZNetwork.dll as `Game\ZNetwork.dll`) and frees it again faults at
  the same address with the stock file, and unloads cleanly with the patched
  one.
- The patch (`server/scripts/exit-crash/patch-gameclient.py`): five bytes at
  +0x34C0F1 jump to the padding after the function, where the same two
  instructions sit behind a null check; a cleared head returns at once. No
  relocation is touched, the PE checksum is recomputed. Stock md5
  `3508f0fa…`, patched `50694b01…`, same size and time stamp (the user's own
  client proxy checks the stamp only).
- Published through the launcher as a package that is new to the overlay,
  `ClientFear/Prerequisite/game/gameclient.dll.pd`, plus the
  `game\gameclient.dll` manifest entry (manifest sha256 `4409f78f…`, was
  `4ba4e264…`). Stage and previous manifest:
  `/opt/fear-online/exitcrash-20261126`. No restart.
- Rollback: copy `previous/PrerequisiteList.xml` back over the overlay's
  manifest, then delete the overlay's `game/gameclient.dll.pd`; the launcher
  then restores the stock file.
- A second, different exit crash is known and NOT fixed by this (seen on
  another player's PC after choosing Exit from the menu): LTMemory.dll
  +0x1DEA while the engine frees its console variable table.

## Weapon parts come off and go back on (lobby, 2026-11-26)

`RequestEquipCustomItem` (0x9861) and `RequestBreakCustomItem` (0x9862) are
the part's serial and nothing else (ZNetwork `Send_HANGAR_CUSTOM_EQUIP` /
`_BREAK` take one unsigned short), and the answers (0x98CD / 0x98CF) are the
same serial. The lobby expected `[weapon][part]`, so both were always refused
as "too short". Because only the part is named, a part keeps its weapon while
it is off: `AttachedItem.Off` (stored as `off`). A part pushed out of its slot
by another part goes off instead of losing its record; the login list sends
off parts with the active byte 0; they are not in the match loadout. A part
bought for two weapons is one inventory item with two records and comes off
or goes on both. Parts that already lost their record are given back to the
weapon that takes them at login (`adoptParts`). Lobby image `parts-20261126`
(rollback tag `before-parts-20261126`), script
`server/scripts/weapon-parts/deploy.sh`.

## Options list, robot sounds, Gun Game check (2026-11-26, `sounds-20261126`)

Stage `/root/fear-sounds-20261126` (lobby binary, worker Loki.gamedb and
ZNetwork.dll) and `/opt/fear-online/sounds-20261126` (client package);
scripts in `server/scripts/mech-sounds/`. Server side first, client after.

- **Game options list (the Gore row).** The menu builds the list one entry
  short for an account that is not "adult"
  (`EnvironmentOptionPanel.RefreshEnvironmentList`), while a click still
  changes the option at the row's position (`EnvironmentList.ChangeValue`),
  so every row changed the option above it: the Gore row never changed gore,
  the last option could not be changed, "accept invites" was hidden. The flag
  is `NotifyUserAdult` 0x75D8 [u8] (ZNetwork user +457, handed to the menu as
  `SetMyInfo_Sh`'s bAdult); the lobby never sent it. It is 1 for everybody
  now, with the login pushes. The gore value itself is kept in
  `Profiles\Profile000.ltprofile` (byte 46 of the 76-byte block after the
  header) and is only forced off by low-violence mode, which is off here
  (SKU.cfg). No code path was found that resets a saved gore value.
- **Armored Front robot sounds.** The robot's movement sounds are animation
  frame keys (`bute_sound_key <Sound record>`). The first-person robot
  animations (char_05.arch01) ask for `ch_epa_pl_move_lft` / `_rt` and
  `ch_epa_pl_rattle_lft` / `_rt`, the third-person ones for `ch_pa_move_sm`;
  Loki.gamedb only had `ch_epa_pl_move`, `ch_epa_pl_rattle`, `ch_pa_move`, so
  those keys played nothing (gun and rocket sounds are other records).
  `add-sound-records.py` adds the five as copies (same bank entry). GADB v6
  notes: records are in name-hash order and record links (attribute types 9
  and 10) are category << 16 | record index, so inserting a record moves the
  links to later records of that category. `dbcheck.c` opens a .gamedb with
  the game's own GameDatabase.dll (stream = Read only) and prints every link
  it resolves: old and new file gave the same 34,833 links, and only the new
  file finds the five records. Client and workers keep the same file.
- **Gun Game weapon check.** `CPlayerInventory::RemoveWeapon` empties the
  slot named by the weapon's own SlotNum, not the slot the record sits in. In
  the first real match the check "removed" the same leftover entry every half
  second and then gave up on both players for the rest of the match. Now a
  record the arsenal does not hold is cleared in place, a slot emptied by
  mistake is put back, each action is logged with the weapon's name, and a
  record that keeps coming back is left alone by itself, never the seat.
- Smoke (test lobby, real worker, new proxy `546dde0b` + new database): world
  loaded, two hills placed, PASS.

## Gun Game: no weapon pickups (worker proxy, 2026-11-26, `ggpick-20261126`)

In Gun Game a player could pick up the weapons a level places (and keep
them). Two causes: nothing refused the pickup, and the weapon check only ran
after the first live weapon change, that is after somebody's first kill.

- The proxy now knows a Gun Game match by its rows (a seat with a slot marked
  to stay empty, `gun_game_rows`) from the first tick on.
- `CPlayerInventory::PickupWeapon` (GameServer RVA 0x1417A0, message 1005 of
  the inventory's pickup handler `sub_10143090`) is made to answer 0 at once
  (`xor al, al; ret 8` over `sub esp, 0xC0`, checked first) for that match.
  The handler then sends the item the stock "not taken" message (1006) and
  the item stays in the map. A worker hosts one match and exits, so the
  change ends with the match.
- Worker-only release: `server/scripts/gun-game-pickups/deploy.sh` swaps
  `Game/ZNetwork.dll` and restarts the idle workers; a worker that is hosting
  keeps the old file until it exits. Proxy sha256 `60217310…` (previous kept
  as `/root/fear-ggpick-20261126/ZNetwork.before-ggpick.dll`).
- Smoke (`smoke-gg.sh`, map 8515): "gun game: weapons lying in the map cannot
  be picked up in this match", worker alive, PASS.

### Gun Game only (`ggonly-20261126`, same day)

The user asked for proof that the pickup block touches no other mode.

- The marker the proxy looks for (item index 1 in a weapon slot of a seat's
  row) is written by one function, `gunGameSet(..., host=true)`, which the
  lobby only calls for a Gun Game room (`wantsGunGame`: a Free for All room on
  an 8xxx map or with the mode in its title). Every real item index has eight
  digits, and every ladder step marks at least the grenade slot.
- Second lock: the proxy checks the rows every half second and takes the
  change out of `PickupWeapon` again as soon as they do not show a Gun Game
  match (`gun_game_pickups(gs, 0)`).
- Two smoke runs with the released proxy (`451b8598…`): Gun Game (map 8515)
  logs "weapons lying in the map cannot be picked up in this match"; a normal
  team match (map 7515) has no "gun game" line at all in the worker log.
- Lesson: `gun_game_server()` must not be asked before GameServer.dll is
  loaded (it used to latch "unknown GameServer.dll" for the whole process; it
  now answers "not yet" instead). A build with that mistake failed the Gun
  Game smoke and was not released.

### Armored Front robot sounds, the real cause (`missionsound-20261126`)

The added Sound records were not enough: the robot stayed silent. With
`"SoundReportPlaySounds" "1.000000"` in a client's autoexec.cfg the engine
logs every sound it is asked for (`PlaySound [name] found[Y|n]`) and every
bank it loads (`>> Sound Loaded Bank [path]`). In an Armored Front match that
showed: the animation keys do fire (`ch_epa_pl_move`, `ch_epa_pl_rattle`,
`ft_pa_pilot_lft`, `ch_epa_shield_lp`, ... all asked for), every one is
`found[n]`, and the only bank loaded for the level is `snd\vox_tcp.snd`.

- Sound banks (`Game\snd\*.snd`): header `[2][count][table offset 0x118]...`,
  then `count` x (hash, offset); the hash is the GADB name hash of the Sound
  record's key attribute (hash 0x4CD52E99), not of the record's name.
  `tcp_epa_th_01.snd` has all 100 robot and level sounds; the robot's gun
  sounds are in `global.snd`, which is why only those played.
- What the engine loads per level (Engine.exe `CWorldStreaming::Load`,
  sub_47C2A6): the localized twin of the world's bank (`snd\en\<map>.snd`,
  an empty stub in this client, hence the harmless "Unable to load resource"
  line on every map), the game mode's fixed banks (sub_47B9F2) and the
  mission record's `MissionSound` list (sub_47BB69, category
  `Missions/MPLevels`). `RAG_Town` lists its own bank there; `TCP_EPA_TH_01`
  had one empty entry.
- Fix: `set-mission-sound.py` sets `TCP_EPA_TH_01.MissionSound` to
  `snd\tcp_epa_th_01.snd`. Database md5 `a3025f27…` on workers and clients
  (previous `8cd00e2f…`), manifest sha256 `0440054a…`; stage and previous
  files in `/opt/fear-online/missionsound-20261126`; no lobby restart
  (`deploy-database.sh`).
- Most other multiplayer maps also have an empty `MissionSound` while a bank
  of their own exists in `Game\snd` (ambience); not changed.

### Map sound banks for the other maps (`mapsounds-20261126`)

Same gap, same fix, for ten more mission records (`set-mission-sound.py`,
the `SET` table): TAM_Rooftop and TAM_Rooftop_Light (tam_rooftop.snd),
TAM_Killhouse, TAM_Mansion, TAM_RuinCity, TAM_Gore_Mansion, SSM_Downfall
(smm_downfall.snd), TDM_PentHouse, TDM__Laboratory (tdm_laboratory.snd),
TDM_Airport. The bank of each map is the one its world names: a client log
shows it as the localized twin the engine could not load
(`tools/worldbanks.py` in the scratchpad pairs `SetNewLevel` with the
`snd\en\<bank>.snd` errors). Database md5 `c6b93986…` on workers and
clients, manifest sha256 `dce300ff…`, stage and previous files in
`/opt/fear-online/mapsounds-20261126`.

Not done: PvE maps (their records already list two banks; a third entry
needs a new attribute layout, and their own banks are 22-42 MB) and the
F.E.A.R. 2 maps (no log shows their bank's name; mp_fulltilt.snd is 56 MB).

## Options > Environment list changed the wrong setting (`optionslist-20261126`)

Sending the adult flag was not enough: in a match the list was still shifted.
`Common.Option.EnvironmentOptionPanel.RefreshEnvironmentList` leaves the first
entry out unless `Globals._MyInfoMgr.m_bAdult`, and that value only reaches
the menu through `Multiplayer.OnSetMyInfo`, which only the lobby's channel
page calls: the in-match movie (mp.gfx) never has it. With the list one short,
`Common.Option.EnvironmentList.ChangeValue` changed the option numbered like
the row's position, so every row changed the setting shown above it.

Fix in both menu files (`server/scripts/options-list/`): ChangeValue takes the
option from the row's item (`GetItem(position).m_nIndex`), and the list always
holds all ten options. Only the two class blocks differ from the previous
files (as2dis + `blockcmp.py`); they decompile back to the edited sources.
mp.gfx md5 `d631dc16…`, main.gfx md5 `1f5a0b71…`, manifest sha256
`ab24d776…`; stage and previous files in
`/opt/fear-online/optionslist-20261126`. Client only, nothing restarted. The
other option lists (video performance, key bindings) index their rows
correctly and were not changed.

### Robot sounds that never stopped (`robotloops-20261126`)

With the bank loaded, robot sounds kept playing after the pilot got out and
piled up. `bute_sound_key` plays a record and keeps no handle (only
`LOOP_SOUND_KEY` and the code-driven loops of `Character/Proxy/EPA*`:
SoundIdleFirstPerson, SoundIdleThirdPerson, SoundAimingBegin/Loop/End keep
one and stop it), so a record with Loop set that an animation starts that way
plays for ever, one more per animation cycle. `set-sound-loops.py` clears
Loop on the four such records: `ch_epa_shield_lp` and `ch_epa_pl_rattle`
(+ `_lft`, `_rt`). `dbattr.c` reads an attribute of every record through
GameDatabase.dll (the Loop flag is the low bit of the stored value).
Database md5 `ce3f77cf…`, manifest sha256 `dfdce4ff…`, stage
`/opt/fear-online/robotloops-20261126`.

## Soul King on Kill House (`soulking-20261126`)

Soul King is the game's "Ghost" mode (MapMode 6). Its only level
(`worlds\mp\ffm\ffm_soulking_ghetto`, map row 603) never shipped, but the
mode's code and data did. How it works in GameServer.dll:

- A player starts as a specter (`Server/Player` record `Player_Specter`,
  weapon `5_Equip_Take`). The specter's shot (`5_Equip_Take_Proj`) on an AI
  soldier runs "ProxySpawn_YC" (sub_100C8370): the soldier is removed and a
  `CharacterProxy` (the class of the Armored Front robot) is created in its
  place from the record its AI type names (`AI/CharacterTypes` attribute
  `AIProxyName`, e.g. `TakeMP_ATCREGULAR_AssaultN`); when the shot's travel
  time is over the player is put in it. Leaving or dying gives the specter
  loadout back (`TakeMP_SPECTER`) and the body is removed 5 s later.
- The mode's soldiers are the six `Character/Models` records `TakeAI_*`
  (their AI types are the PvE soldiers' with the skull drop
  `AI/DroppedItems/Take_Skull_2` and the body to take). Dead players drop
  half their souls; the lobby keeps the count and crowns the king
  (`game_modes.go`).
- GameServer.dll gives the mode five minutes; the host's time-out ends it.

What this release adds (`server/scripts/soul-king/`):

- **Map table**: row 618 = MapMode 6 on `TAM_Killhouse` (the stock menu lists
  it under "Soul King"; no menu change). Kill House is the one multiplayer
  level with an AI navigation mesh (the rats' mesh over the lower floor).
- **Lobby**: `mapModeGhost`; the host's time-out ends the match for the Soul
  King's seat (`ghostWinner`, a draw with no souls); results and rewards per
  player as in Free for All (`individualMode`); eight seats; one round.
- **Worker proxy** (`sk_*` in `proxy.c`, mode 6 only): keeps 8 soldiers alive
  (`FEAR_SOULKING_AI`, 1..24), one new one every 1.5 s at most, away from
  players. A soldier is a `CAI` created the way a Spawner creates one from a
  level template: `ObjectCreateStruct` (+12 position, +28 rotation, +3252
  name, +3320 the property record) through ILTServer's `CreateObject` member
  (+168). The property records come from `Game/soulking.gamedb`
  (`build-ai-db.py`; checked with `mech-sounds/dbattr.c`), opened through the
  game's database manager (slot 2). Each record is alone in its category:
  the engine keeps a created object's record as an index and later looks it
  up in the level's own object table (and sends the index to clients), and
  index 0 there is the WorldProperties record, which has nothing a character
  asks for. Level object tables (`<level>.gamedb`, one `ObjectDB` category)
  pack every yes/no attribute as a bit of the record's first value.
- **Spots**: `Game/soulking.txt`, lines `<level> x y z` (`build-spots.py`:
  the rats' AI nodes of Kill House, 60 spots). A level without lines uses its
  start points.

Checked without players (local test runtime and the VPS test lobby with a
Wine worker, `smoke-sk.sh`, worker env `FEAR_SOULKING_TEST=1`): the level
loads in mode 6, the eight soldiers are created and stay alive, no faults.
`FEAR_SOULKING_TEST=<category>` with a database built with `build-ai-db.py
<out> test` makes the first character an abomination; nothing moved in that
run, which fits AI not thinking while no player is in the level. NOT checked
(needs players): the specter spawn, the take shot on these soldiers, how the
soldiers move and fight, the end of match screen.

Live: lobby image `soulking-20261126` d8d4b4030b71 (rollback
`before-soulking-20261126`), worker proxy sha256 `14b47781…` (previous
`451b8598…` in the stage), worker e3 md5 `3fdd5a9c…`, client manifest sha256
`af04454d…`; stages `/root/fear-soulking-20261126` and
`/opt/fear-online/soulking-20261126`. To add a level: a row in `MapInfo.csv`
(MapIndex 6xx, MapMode 6, an open MapName), lines in `soulking.txt` if the
level has a navigation mesh, then lobby + worker table + client table.
