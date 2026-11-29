# Running your own F.E.A.R. Online server

This guide takes you from nothing to a working community server for F.E.A.R. Online
(the 2014 Steam release): accounts, lobby, shop, clans, ranked, dedicated match
servers, custom modes, launcher updates and an admin web panel.

`FILES.md` lists every file in this kit and what it is for.

> **What is not included.** Game files and anything made from them are not in this
> kit: no `Engine.exe`, `GameServer.dll`, `LokiServer.exe`, `.Arch01` archives,
> `Loki.gamedb`, launcher packages (`.pd`), or F.E.A.R. 2 / F.E.A.R. 3 assets. You need
> your own copy of F.E.A.R. Online from Steam (and of F.E.A.R. 2 / F.E.A.R. 3 for the
> imported maps). The scripts here turn your copy into what the server needs.

---

## Contents

1. [How it fits together](#1-how-it-fits-together)
2. [What you need](#2-what-you-need)
3. [Build the DLLs (Windows)](#3-build-the-dlls-windows)
4. [Prepare the match-server game folder](#4-prepare-the-match-server-game-folder)
5. [Set up the server (Linux)](#5-set-up-the-server-linux)
6. [Get players connected](#6-get-players-connected)
7. [Launcher updates (client patches)](#7-launcher-updates-client-patches)
8. [Running it: GMs, admin panel, notices, bans](#8-running-it-gms-admin-panel-notices-bans)
9. [Updating, restarts and backups](#9-updating-restarts-and-backups)
10. [Optional content: modes and maps](#10-optional-content-modes-and-maps)
11. [Troubleshooting](#11-troubleshooting)
12. [Security checklist](#12-security-checklist)

---

## 1. How it fits together

```
 Player's PC (Windows, Steam)                     Your server (Linux, Docker)
 ───────────────────────────                      ──────────────────────────────────────────
 Launcher.exe ── HTTP 8080 ─────────────────────▶ fear-service (Go lobby)
   │  Steam ticket login, patch download            ├─ launcher web: login, Config.xml, LivePatch
   ▼                                                ├─ ProudNet game login + lobby (TCP 30003)
 Engine.exe ──── TCP 30003 ─────────────────────▶   │   rooms, shop, clans, mail, friends,
   │  (ZNetwork.dll speaks ProudNet)                │   ranked, chat commands, match results
   │                                                └─ MongoDB (accounts, clans, mail)
   │                                                        ▲  TCP 30003 (dedi protocol)
   └──── UDP 27901-27903 (the match itself) ─────▶ loki, loki-2, loki-3
                                                     LokiServer.exe under Wine, one match each,
                                                     with the ZNetwork.dll proxy (modes, AI,
                                                     crash guards) loaded into it
```

- **The lobby** (`server/`, Go) replaces the original publisher's back end. It does
  the launcher's web login (Steam ticket check), serves launcher updates, and speaks
  the game's ProudNet protocol for everything outside a match.
- **Matches** run on **dedicated servers**: the game's own `LokiServer.exe`, three of
  them in Wine containers. Each connects to the lobby, is handed a match, hosts it and
  exits; Docker starts a fresh one. Without any dedicated server the room leader's PC
  hosts, which exposes their IP and needs port forwarding.
- **The ZNetwork proxy** (`dlls_stubs/znetwork_stub`) is a DLL loaded in place of the
  game's `ZNetwork.dll`. On the match servers it adapts `GameServer.dll` to the older
  `EngineServer.dll`, adds the custom modes (Gun Game, King of the Hill, Soul King
  soldiers), crash guards and faster UDP. Player PCs do not need it.
- **Launcher updates** ("LivePatch"): the lobby serves a manifest
  (`PrerequisiteList.xml`) and packages (`.pd`); the stock launcher downloads them.
  This is how fixed game files, menus, maps and the database reach players.

---

## 2. What you need

**A Linux server** (a rented VPS is best: it keeps your home IP private).
- 4 CPU cores, 4 GB RAM (+ swap), 60 GB disk. Each match server uses about 0.3–1 core
  and 200–400 MB while a match runs.
- Ubuntu 24.04 or newer, Docker Engine with Compose v2.
- A Linux 6.14+ kernel with the `ntsync` module is optional but makes Wine much
  cheaper (see `deploy/compose.yaml`).
- A fixed public IPv4 address.

**A Windows PC** with:
- F.E.A.R. Online installed from Steam (the source of every game file).
- Visual Studio 2022 (or Build Tools) with the C++ x86 toolchain, and CMake 3.21+
  (for the DLLs).
- Go 1.17 or newer (only to build or test the lobby outside Docker).
- Python 3.11+ (for the patch and map scripts; some need `pip install pefile`).

**A Steam Web API key**: free at <https://steamcommunity.com/dev/apikey>. The lobby
uses it to prove each player owns the Steam ID they log in with.

---

## 3. Build the DLLs (Windows)

All three are 32-bit and need MSVC (`dlls_stubs/README.md` has the details).

```bat
cd dlls_stubs
cmake -G "Visual Studio 17 2022" -A Win32 -S . -B build
cmake --build build --config Release
```

Output in `dlls_stubs\build\dist\Release\`:

| DLL | Goes to | What it does |
|---|---|---|
| `ZNetwork.dll` (proxy) | match servers: `Game\ZNetwork.dll`, with the game's original renamed `Game\ZNetwork_orig.dll` | dedicated-server engine adapter, custom modes, Soul King AI, crash guards, fast UDP, logging (`znetwork_proxy.log`) |
| `ZLauncher.dll` | players' game folder (starter kit) | logs the launcher in through your server instead of the old publisher |
| `x3.xem` (from `x3_stub`) | players, through a launcher update | switches off the dead XIGNCODE3 anti-cheat, which otherwise blocks the game |

`forwards.h` (the proxy's export list) is generated from the game's `ZNetwork.dll`
export table: regenerate it only if your game's DLL differs.

---

## 4. Prepare the match-server game folder

The match servers run from one shared, read-only copy of the game.

1. **Copy the game.** Copy your whole `FEAR_Online` folder (the one with `Engine.exe`
   and `Game\`) to the server as `deploy/game/`.
2. **Dedicated server files.** `LokiServer.exe`, `EngineServer.dll` and
   `DedicateManager.exe` ship inside the game's own `df.arch01`. Put `LokiServer.exe`
   and `EngineServer.dll` in the root of `deploy/game/`. Create an empty options file
   `deploy/game/DediOptions/Dedi.txt` (LokiServer opens a dialog and waits without
   one; keep it out of `ServerOptions\`, which the client reads).
   More in `server/docs/HOSTING.md`, "Dedicated match servers".
3. **The proxy.** In `deploy/game/Game/`: rename `ZNetwork.dll` to `ZNetwork_orig.dll`
   and copy in the `ZNetwork.dll` you built. Its log in each run says
   `adapter: repointed 5 ILTServer pointer(s)` when it works.
4. **Patched GameServer.dll** (PvE AI and teams): see
   `client_files/Game/GameServer.dll.README.md` for the change and the hashes to check.
5. **Game database and mode files** (optional, for the custom modes; section 10):
   `Game\soulking.gamedb`, `Game\soulking.txt`, the patched `Game\database\Loki.gamedb`
   and `e3.Arch01` map table. The scripts under `server/scripts/` build each from
   your own copy and say in their header where the result goes.

Whatever you change in the game folder that players also need (database, map table,
worlds) must reach them through a launcher update too (section 7), or their client
and the match server disagree.

---

## 5. Set up the server (Linux)

```sh
# Docker (Ubuntu)
curl -fsSL https://get.docker.com | sh

# the kit
git clone <your copy of this kit> /opt/fear-kit      # or copy the folder up with scp
cd /opt/fear-kit/deploy

# your settings
cp .env.example .env            # fill in PUBLIC_IP, both Mongo passwords, STEAM_API_KEY, GM_STEAM_IDS
cp lobby.env.example lobby.env  # optional extras (starting money, welcome notice, events...)
chmod 600 .env lobby.env

# folders (the lobby runs as uid 10001, match servers as 10002)
mkdir -p state worker-logs patch
chown 10001:10001 state
chown 10002:10002 worker-logs
# game/ = the folder from step 4

docker compose up -d --build
```

Generate passwords with `openssl rand -hex 24`. The first start creates the
database users (`mongo-init.sh`).

**Check it:**
```sh
docker compose ps                                   # all running, lobby "healthy"
docker compose logs fear-service | grep -E "login:|listening|dedi: server"
```
You want `login: Steam session tickets are checked with Steam`, the HTTP and ProudNet
`listening` lines, and `dedi: server N joined` three times (one per match server).

**Firewall** (only these):

| Port | Protocol | What |
|---|---|---|
| 8080 | TCP | launcher login, `Config.xml`, launcher updates |
| 30003 | TCP | game login and lobby |
| 27901–27903 | UDP | the three match servers |
| 8443 | TCP | admin panel (optional; you can restrict it to your own IP) |
| 22 | TCP | SSH |

Never publish MongoDB (27017); `compose.yaml` keeps it on the internal network.

---

## 6. Get players connected

Players use the stock Steam game plus a few community launcher files: the
**starter kit** (`starter-kit/`).

1. **Point it at your server.** `starter-kit/game-files/LauncherData/Config.xml` is
   UTF-16. Replace every `203.0.113.10` with your server's IP (10 places: the
   launcher, notice, patch, login and auth URLs and `LoginServerIP`). Keep the file
   UTF-16: for example in PowerShell
   ```powershell
   $f = "starter-kit\game-files\LauncherData\Config.xml"
   (Get-Content $f -Encoding Unicode) -replace '203\.0\.113\.10', 'YOUR.IP.HERE' | Set-Content $f -Encoding Unicode
   ```
   Also copy it to `game-files\LauncherData\Temp\LauncherData\Config.xml` (the
   launcher runs from there too).
   The lobby also serves this file at `http://<ip>:8080/LivePatch/Launcher/Config.xml`
   built from its own settings.
2. **Add the binaries** to `starter-kit/game-files/` (not shipped, see "What is not
   included"):
   - `ZLauncher.dll`: built in step 3.
   - `FearLauncherChecks.dll`: built from `server/scripts/launcher-check-cache.c`
     (faster file checks).
   - `Launcher.exe`: the game's own launcher, patched to run without admin rights
     (so Steam Input reaches the game) and to use the faster checks:
     `server/scripts/enable-buffered-launcher-checks.py` and
     `server/scripts/install-launcher-compatibility.ps1`.
   - Update `CHECKSUMS.txt` with the SHA-256 of what you ship.
3. **Hand it out.** Players run `FEAR-Online-Setup.bat`: it adds the game to their
   Steam library, fixes the common Steam install hang, copies the files and makes a
   shortcut. `READ ME FIRST.txt` is the player-facing help.
4. **Players must start the game from Steam** (library or the shortcut), never by
   double-clicking `Launcher.exe`: without Steam the login gets no ticket and fails
   with "Failed to connect the login server".

The first start downloads your launcher updates (section 7), then START logs in.

---

## 7. Launcher updates (client patches)

The stock launcher compares the files listed in the server's
`PrerequisiteList.xml` with the player's and downloads `.pd` packages for the ones
that differ. This is how every client-side fix, menu change, map and database
update reaches players.

- **Where:** put the overlay in `deploy/patch/` and set `PATCH_OVERLAY_DIR=/app/patch`
  in `.env`, then `docker compose up -d fear-service`. Layout:
  ```
  patch/PrerequisiteList.xml                       (UTF-16 manifest)
  patch/ClientFear/Prerequisite/<lowercase game path>.pd
  ```
  The lobby refuses to start if the overlay has no regular `PrerequisiteList.xml`.
- **Package format:** `[u32 size][0x800-byte UTF-16 name][3 x u64 file times][u32 packed size]`
  then zlib data. `server/internal/launcher/handlers/patch_package_test.go` decodes
  one; `client_files/map-prototypes/fear3/package_release.py` writes them.
- **Making a release:** every feature folder in `server/scripts/` that changes client
  files has a `build-package(s).py` (builds the `.pd` and an updated manifest from
  your current ones) and a `publish.py` (puts the packages in place first and the
  manifest last, each atomically, so a player never downloads a half-written set).
  `client_files/map-prototypes/fear3/package_release.py` and `publish_release.py`
  do the same for converted maps.
- **Tell players:** `server/scripts/announce-client-update.py` sends an in-game
  notice when the manifest changes (the `server/deploy/*.service/.timer` units run
  it every minute). Players restart the game from Steam to get the update.

Typical first release (from your own game copy): the `x3.xem` stub (section 3),
the patched `GameServer.dll`, and whatever modes or maps you enable.

---

## 8. Running it: GMs, admin panel, notices, bans

**Owners and GMs.** Put your SteamID64 in `GM_STEAM_IDS` (comma-separated). Owners
can make other players GMs in game; those are saved in `state/gms.json`.

**Chat commands** (typed in lobby or match chat; answers only you see):

| Who | Commands |
|---|---|
| everyone | `/help`, `/challenges`, `/rename <name>` (uses a Nickname Change item) |
| room leader | `/kick <name>` (from the room) |
| GM | `/notice <text>`, `/kick <name>` (from the server), `/mute <name> [off]`, `/ban <name> <days or -1> <reason>`, `/ban <name> off`, `/bans [name]`, `/give <name> <item index>`, `/point`, `/cash`, `/exp <name> <n>`, `/giveall <name> weapons\|characters`, `/where <name>`, `/gm list` |
| owner | `/gm add <name>`, `/gm remove <name>` |

**Admin web panel** (`tools/panel/`): a small HTTPS page with players online, rooms,
match servers, CPU/RAM/disk, and buttons for kick / mute / ban / make GM, a console
for any command, server notices, and restarting the match servers or everything
(with optional 5/3/1-minute warnings). Install on the server:
```sh
cd /opt/fear-kit/tools/panel
PANEL_IP=<your server IP> sh install.sh
```
It makes a self-signed certificate (your browser warns once; the install prints its
fingerprint to compare) and an `admin` account with a random password in
`/root/fear-panel-admin-password`. Change it, or add an account per moderator:
```sh
python3 /opt/fear-panel/fear_panel.py passwd <name>
python3 /opt/fear-panel/fear_panel.py deluser <name>
```
Then open `https://<server IP>:8443/`. Five wrong passwords lock an IP out for 15
minutes. The panel expects the containers to be named `fear-online-...` (the compose
project name in `deploy/compose.yaml`) and the compose folder in `COMPOSE_DIR`
(default `/opt/fear-online`; set it in `fear-panel.service` if yours differs).

**From the server's shell**, the lobby's admin endpoints answer only from inside its
own network namespace:
```sh
P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
nsenter -t $P -n curl -s -X POST --data-binary "Server restart in 5 minutes" http://127.0.0.1:8080/admin/notice
nsenter -t $P -n curl -s http://127.0.0.1:8080/admin/status
nsenter -t $P -n curl -s -X POST --data-binary "/bans" "http://127.0.0.1:8080/admin/command?by=me"
```

**Records** in `state/`: `audit.jsonl` (every match start/end, payout, ban, GM
change), `player-records/players.csv` and `logins.csv` (accounts, names, logins),
`reports.jsonl` (player reports from the in-game report button), `events.json`
(timed EXP/point events, format in `server/events.example.json`).

---

## 9. Updating, restarts and backups

**Rule of thumb: never restart with people on.** Wait until nobody is connected,
or warn them first (the panel's restart buttons do the countdown).
`tools/deploy-examples/wait-empty.sh` waits for an empty server and then runs a
deploy; `scheduled-restart.sh` gives 30/10/1-minute notices and restarts at a set time.

**Count players:**
```sh
P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
nsenter -t $P -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.'
```
(connections from 172.x are the match servers.)

**New lobby version:** `docker compose up -d --build fear-service`, wait for
"healthy", then `docker compose restart loki loki-2 loki-3` so the match servers
rejoin. The `tools/deploy-examples/lobby.sh` script shows a careful version: player
check, keep the old image as `before-<tag>`, health check, require 3 match servers
to rejoin, roll back on failure.
- If you copy a lobby binary built on Windows to Linux, `chmod 755` it first (scp
  drops the execute bit and the container fails with "permission denied").
- Building each release as a new layer on top of the previous image grows the image
  by the binary's size every time; build from `server/docker/Dockerfile` instead.

**Match-server files** (proxy, game database, worlds): replace the file in
`deploy/game/` with install-then-rename (never edit in place while a match server
has it open), keep the previous copy, restart the three match servers.
`tools/deploy-examples/workers-proxy.sh` and `worlds-client.sh` are complete
examples, including the client side.

**Backups** (the database holds every account):
```sh
docker compose exec mongo sh -c 'mongodump -u root -p "$MONGO_INITDB_ROOT_PASSWORD" --authenticationDatabase admin --db fear_online --archive --gzip' > fear-$(date +%F).archive.gz
```
Restore with `mongorestore --archive --gzip` the same way. Also back up `state/`
and `.env`.

**Logs:** `docker compose logs fear-service` (lobby); `worker-logs/` (one proxy log
per match-server run; match crashes show `CRASH?` lines there);
`/var/log/fear-panel.log` (panel logins and actions).

**Disk:** old images and build cache add up: `docker image prune`,
`docker builder prune`, and remove `before-*` rollback tags you no longer need.

---

## 10. Optional content: modes and maps

Each folder under `server/scripts/` is one feature, with its own scripts and a
header comment saying what it changes. The lobby parts are already in the Go code;
the client and match-server parts are built from your game files.

| Feature | Lobby (Go) | Match server | Client (launcher update) | Scripts |
|---|---|---|---|---|
| Free for All HUD, kill feed, medals | `proudnet/match_*`, `medals.go` | – | menu `.gfx` | `patch-ffa-top-bar.py`, `fix-hud-global-refs.py` |
| Gun Game | `gun_game.go` | proxy (weapon ladder, pickups off) | menus | `gun-game-menu/`, `gun-game-pickups/` |
| King of the Hill | `koth.go` | proxy (hill placement) | menus | `koth/`, `koth-menu/`, `modes-update/` |
| Soul King (Ghost mode with AI soldiers) | `soul_king`, map table row | proxy creates soldiers from `soulking.gamedb` at the spots in `soulking.txt` | map table (`e3.Arch01`) | `soul-king/` |
| PvE checkpoints | `match_rounds.go` | proxy round time | – | `pve-checkpoint/` |
| Fall damage toned down | – | – | `Loki.gamedb` | `fall-damage/` |
| Options list fix, chat font | – | – | menus | `options-list/`, `chat-font/` |
| Clean quit (no crash on exit) | – | – | `GameClient.dll` | `exit-crash/` |
| Mech sounds (Armored Front) | – | `Loki.gamedb` | `Loki.gamedb` | `mech-sounds/` |
| Imported F.E.A.R. 2 maps | `IMPORT_FEAR2_MAPS=1` | worlds | worlds, menus | `f3-map/patch_minimap_fear2.py`, `patch-pulse-animation.py` |
| Converted F.E.A.R. 3 maps | map catalog | worlds + nav mesh | worlds, textures, menus | `client_files/map-prototypes/fear3/`, `tools/maps/` |

**F.E.A.R. 3 map converter** (`client_files/map-prototypes/fear3/`, see its
`README.md`): reads F.E.A.R. 3's packs and levels from your own install and writes
F.E.A.R. Online worlds (`.wld` physics with Havok collision and BSP, render files,
materials and textures, baked light volumes, AI nav mesh, Soul King spots).
`tools/maps/convert_all.sh` converts the three maps; `collect_release2.py` +
`package_release.py` + `publish_release.py` turn a build into a launcher update.
The many small scripts in `tools/maps/` are the survey and debugging tools used
while tuning maps (collision gaps, z-fighting, materials, in-game frame grabs).

**Testing locally:** `server/scripts/soul-king/local-test/make-runtime.py` makes a
second copy of the game for a test LokiServer; `tools/server/smoke-rt.sh` runs the Go
lobby and a LokiServer together for a smoke match without players.

---

## 11. Troubleshooting

| Symptom | Cause / fix |
|---|---|
| "Failed to connect the login server" | The game was started without Steam (double-clicked `Launcher.exe`). Start it from Steam. Otherwise check port 30003 and `LoginServerIP` in `Config.xml`. |
| Launcher login page never finishes | Port 8080 blocked, or `Config.xml` still has another IP. |
| Lobby log warns `STEAM_API_KEY is not set` | Set it: without it anyone can log in as anyone. |
| No `dedi: server N joined` | Match server not running (`docker compose logs loki`), `PUBLIC_IP` wrong, `DediOptions\Dedi.txt` missing (LokiServer waits on a dialog), or the proxy is not installed as `Game\ZNetwork.dll` with the original as `ZNetwork_orig.dll`. |
| Match server crashes when a match starts | Proxy missing or not loaded: its log must show `adapter: repointed ... ILTServer pointer(s)`. |
| Players fall back to the leader hosting | All three match servers are busy or down; add more `loki-N` services (each with its own UDP port). |
| Players stuck on loading after a server update | Their client is older than the match server's files: they must restart the game through Steam to download the update. |
| Client crash | Ask for the `.dmp`; `python tools/debug/mdmp.py <dmp>` shows the faulting module and address, `python -P tools/debug/disasm.py <dll> <address>` the code there. |
| Lobby container: `exec ... permission denied` | The binary lost its execute bit when copied: `chmod 755` it and rebuild. |
| Lag on a converted map, `DoVector() - Infinite loop` in worker logs | A world with polygons of surface type 0 (Unknown, shoot-through); the converter's surface table (`f3mat.py`, `SURFACES`) must cover its materials. |

---

## 12. Security checklist

- `STEAM_API_KEY` set and `LOGIN_SECURITY=strict` (the game login must carry the
  one-time code its own launcher received).
- MongoDB never published; strong, unique passwords; `.env` and `lobby.env` mode 600.
- Only the ports in section 5 open. The panel uses HTTPS and named accounts;
  consider allowing 8443 from your own IP only.
- The lobby's `/admin/*` endpoints answer only to requests from inside its own
  container (loopback); never expose them through a proxy.
- Keep backups of the database and `state/`.
- Running a server for others means you hold their Steam IDs and login history
  (`state/player-records`); treat them as private.
