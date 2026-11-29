# Hosting the server for other players

## Before anyone outside your network connects

1. **Steam login check.** Set `STEAM_API_KEY` in `.env` (free key from
   <https://steamcommunity.com/dev/apikey>). At startup the server logs
   `login: Steam session tickets are checked with Steam`. Without a key it logs
   a warning that anyone can log in as anyone: do not open the server like
   that.
2. **Launcher code check.** Keep `LOGIN_SECURITY=strict`. The game login must
   bring back the one-time code its own launcher was given, so a client cannot
   skip the launcher and claim someone else's Steam ID.
3. **Database.** Mongo runs with `--auth` and is published on `127.0.0.1` only
   (`docker-compose.yml`). Never change that port line to a public interface.

## Database accounts (once per new Mongo volume)

Mongo's `--auth` needs two users. With the database freshly started without
`--auth` (or through the localhost exception), run:

```
docker exec -it server-mongo-1 mongosh
use admin
db.createUser({user: "root", pwd: "<MONGO_ROOT_PASSWORD>", roles: [{role: "root", db: "admin"}]})
use fear_online
db.createUser({user: "fear", pwd: "<MONGO_APP_PASSWORD>", roles: [{role: "readWrite", db: "fear_online"}]})
```

Put the same passwords in `.env` (`MONGO_ROOT_PASSWORD`, `MONGO_APP_PASSWORD`,
and inside `MONGODB_URI`). Generate them with `openssl rand -hex 24`.

## Backups

```
docker exec server-mongo-1 mongodump -u root -p "<MONGO_ROOT_PASSWORD>" --authenticationDatabase admin --db fear_online --archive=/tmp/fear.archive --gzip
docker cp server-mongo-1:/tmp/fear.archive backups/
```

Restore with `mongorestore --archive=... --gzip` the same way.

## Ports

Open only these on the firewall / router:

| Port  | Protocol | What                         |
|-------|----------|------------------------------|
| 8080  | TCP      | launcher web login and patch |
| 30003 | TCP      | game login and lobby         |

Matches are hosted by a player's PC, not by this server, so the match host's
IP address is visible to the players in that match.

## Where to run it

A small rented Linux server (1 CPU, 1-2 GB RAM) running `docker compose up -d`
keeps your home IP private and puts attacks on the provider's network instead
of your own connection. Hosting from a home PC works for friends; forward only
the two ports above.

## Dedicated match servers (optional)

By default the room leader's PC hosts each match, so leaders must forward UDP
27889 and everyone in the match sees their IP. The game ships the official
dedicated server inside `FEAR_Online/df.arch01` (a password-protected zip):
`LokiServer.exe` + `EngineServer.dll` (one match each) and
`DedicateManager.exe` (keeps several running). Placed in `FEAR_Online/`, a
LokiServer connects to this server and is handed the next match:

```
LokiServer.exe -port 27901 +GAMEIP <this server's IP> +GAMEPORT 30003 +DEDIIP <public IP>:27901 -optionsfile DediOptions\Dedi.txt +errorlog 1
```

or keep a pool running (restarts each one after its match):

```
powershell -File server\scripts\run-dedicated.ps1 -GameDir "<...>\FEAR_Online" -LobbyIP <this server's IP> -PublicIP <public IP> -Ports 27901,27902
```

- `EngineServer.dll` is an older engine build than the game's `Engine.exe`,
  and the game's `Game\GameServer.dll` is built for `Engine.exe`. The repo's
  `ZNetwork.dll` proxy (`dlls_stubs/znetwork_stub`, installed in `Game\`)
  carries an engine adapter that bridges the two inside LokiServer (the
  `ILTServer`/`ILTCommon` layouts differ); without it LokiServer crashes as
  soon as a match starts. Its `znetwork_proxy.log` shows
  `adapter: repointed 5 ILTServer pointer(s)` when it is working.
- Keep the options file outside `ServerOptions\` (the game client reads that
  folder).
- `-optionsfile` is required: without it LokiServer opens a dialog and waits.
- `+DEDIIP` is the address players are told to connect to; `:port` is optional
  (falls back to `DEDI_DEFAULT_PORT`).
- After a match LokiServer exits by design; run it under the script above,
  DedicateManager or another restart loop so a fresh one rejoins.
- Open each LokiServer's game port (UDP) on the dedicated machine only.

The server log shows `dedi: server N joined, hosting at ip:port` when one
connects and `lobby: room R starting ..., (dedicated true)` when it is used.
With no dedicated server connected, matches fall back to the leader's PC.
