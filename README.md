# F.E.A.R. Online community server kit

Everything needed to run your own F.E.A.R. Online server for the 2014 Steam release:

- **Lobby** (`server/`, Go): Steam-verified login, the launcher's web login and
  updates, and the game protocol for everything outside a match (rooms, shop and
  capsules, crafting, clans, friends, mail, ranked, missions and challenges, events,
  chat commands, bans).
- **Dedicated match servers**: the game's own LokiServer.exe under Wine in Docker,
  with a ZNetwork.dll proxy (`dlls_stubs/`) that adapts it and adds Gun Game, King of
  the Hill, Soul King AI soldiers and crash guards.
- **Player starter kit** (`starter-kit/`): setup script and launcher files.
- **Admin web panel** (`tools/panel/`): players, rooms, CPU/RAM, kick/mute/ban/GM,
  console, notices, restarts.
- **Content tools**: patch scripts for menus, game database and fixes
  (`server/scripts/`), and a F.E.A.R. 3 → F.E.A.R. Online map converter
  (`client_files/map-prototypes/fear3/`, `tools/maps/`).

## Read next

1. **[GUIDE.md](GUIDE.md)**: how to set up and run your own server, step by step.
2. **[FILES.md](FILES.md)**: what every file in this kit is for.
3. `server/docs/`: protocol notes (message ids and layouts).

## Not included

No game files or anything built from them: no executables or DLLs of the game,
`.Arch01` archives, game databases, launcher packages or F.E.A.R. 2 / F.E.A.R. 3
assets. Use your own copies; the scripts here work on them. Addresses in this kit are
the documentation placeholder `203.0.113.10`: replace it with your server's IP.

## Quick start (once the game folder is ready, GUIDE.md step 4)

```sh
cd deploy
cp .env.example .env          # PUBLIC_IP, Mongo passwords, STEAM_API_KEY, GM_STEAM_IDS
mkdir -p state worker-logs patch && chown 10001:10001 state && chown 10002:10002 worker-logs
docker compose up -d --build
docker compose logs fear-service | grep "dedi: server"   # three match servers joined
```
