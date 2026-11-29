# Every file in this kit

What each file is for, folder by folder. GUIDE.md explains how they fit together.
Descriptions come from each file's own header comment where it has one; open the file for the full story.

## Top level

The guides and the GitHub CI from the original template.


**`.github/`**

| File | What it is for |
|---|---|
| `CODEOWNERS` | GitHub code owners (template). |
| `pull_request_template.md` | Pull request template. |

**`.github/workflows/`**

| File | What it is for |
|---|---|
| `build.yml` | CI: builds the lobby. |
| `ci.yml` | CI: runs the Go tests. |
| `guidelines.yml` | CI: runs the guidelines checker. |

**(top level)**

| File | What it is for |
|---|---|
| `FILES.md` | This list. |
| `GUIDE.md` | Step-by-step guide to running your own server. |
| `GUIDELINES.md` | Coding guidelines inherited from the Go service template this lobby started from (Portuguese). |
| `README.md` | Start here: what the kit is and where to read next. |

## deploy/: run a full server with Docker

Everything a Linux server needs besides the game folder: compose file, settings templates, database init, and the match-server image. GUIDE.md step 5.


**`deploy/`**

| File | What it is for |
|---|---|
| `.env.example` | Your settings for compose.yaml: public IP, database passwords, Steam API key, owners, patch overlay. |
| `compose.yaml` | Docker Compose for a full server: MongoDB, the lobby and three dedicated match servers (with the bandwidth fix and per-run worker logs). |
| `lobby.env.example` | Optional extra lobby settings (starting money, welcome notice, events, capsule odds). |
| `mongo-init.sh` | Runs once on a new database: creates the lobby's own read/write user. |

**`deploy/worker/`**

| File | What it is for |
|---|---|
| `Dockerfile` | Match-server image: Ubuntu + WineHQ 11 + the Visual C++ 2005 MFC runtime LokiServer needs. |
| `fear-loki` | Match-server start script: links the game folder into a clean /work and starts LokiServer.exe pointed at the lobby. |

## server/: the lobby (Go)

The back end players log in to. `cmd/` is the entry point, `internal/proudnet/` the game protocol and every lobby feature, `internal/services/` the game rules (shop, progression, clans), `internal/repositories/` MongoDB, `internal/launcher/` the launcher's web login and updates, `internal/catalog/` the game's tables. Files ending `_test.go` are tests (`go test ./...`).


**`server/`**

| File | What it is for |
|---|---|
| `.dockerignore` | Files kept out of the Docker build. |
| `.env.example` | Every lobby setting, explained (for running the lobby by itself). |
| `.gitignore` | Files git ignores (secrets, builds, certificates). |

**`server/cmd/fear-online-server/`**

| File | What it is for |
|---|---|
| `https.go` | HTTPS for the launcher: own certificate files or automatic Let's Encrypt. |
| `https_test.go` | Tests for https.go. |
| `main.go` | Entry point: loads settings, connects MongoDB, wires every lobby module, the launcher web routes and the /admin endpoints, starts HTTP(S) and ProudNet. |

**`server/deploy/`**

| File | What it is for |
|---|---|
| `fear-client-update-notice.service` | systemd unit: runs announce-client-update.py. |
| `fear-client-update-notice.timer` | systemd timer: every minute. |

**`server/`**

| File | What it is for |
|---|---|
| `docker-compose.yml` | Simple compose for the lobby + MongoDB only (development / leader-hosted matches). deploy/compose.yaml is the full server. |

**`server/docker/`**

| File | What it is for |
|---|---|
| `Dockerfile` | Lobby image: builds the Go binary and puts it in a small Alpine image running as uid 10001. |
| `air.toml` | Live-reload settings for the development image. |
| `compose-common.yml` | Development override for server/docker-compose.yml (source mounted, live reload). |

**`server/`**

| File | What it is for |
|---|---|
| `events.example.json` | Example timed EXP / point events file (EVENTS_FILE). |
| `go.mod` | Go module definition and dependencies. |
| `go.sum` | Dependency checksums. |

**`server/internal/assets/`**

| File | What it is for |
|---|---|
| `assets.go` | Embeds public/ (launcher pages and the built-in LivePatch fallback) into the binary. |

**`server/internal/assets/public/`**

| File | What it is for |
|---|---|
| `authcomplete.html` | Page the launcher's login window shows when the login is done. |

**`server/internal/auth/`**

| File | What it is for |
|---|---|
| `auth.go` | Authenticator interface and the mock used without a Steam API key. |
| `login_codes.go` | LoginCodes ties a game login to the launcher login that came before it. |
| `steam.go` | Steam checks a launcher's Steam session ticket with Steam's Web API (ISteamUserAuth/AuthenticateUserTicket) and accepts the login only when Steam says the ticket belongs to the claimed Steam ID. |
| `steam_test.go` | Tests for steam.go. |

**`server/internal/catalog/`**

| File | What it is for |
|---|---|
| `catalog.go` | Loads the game's reference tables (embedded CSVs below): items, maps, rewards, classes, recipes. |
| `catalog_test.go` | Tests for catalog.go. |
| `challenges.go` | Challenge is a row of Challenges.csv. |

**`server/internal/catalog/data/`**

| File | What it is for |
|---|---|
| `CapsuleItem.csv` | Game table (embedded): capsules and what they cost. |
| `CapsuleReward.csv` | Game table (embedded): capsule prize tables. |
| `Challenges.csv` | Game table (embedded): challenges (quests). |
| `ClassInfo.csv` | Game table (embedded): levels and the EXP each needs. |
| `Curse.csv` | Game table (embedded): words masked in chat. |
| `CustomPartItem.csv` | Game table (embedded): weapon parts. |
| `EtcInfo.csv` | Game table (embedded): misc constants. |
| `EventAttendance.csv` | Game table (embedded): attendance rewards. |
| `FunctionItem.csv` | Game table (embedded): item functions (boosters, tickets...). |
| `GameItem.csv` | Game table (embedded): every item: shop, prices, durations. |
| `MapInfo.csv` | Game table (embedded): maps and modes. |
| `Material.csv` | Game table (embedded): crafting materials. |
| `Mission.csv` | Game table (embedded): missions. |
| `Nickname.csv` | Game table (embedded): words not allowed in names. |
| `PartLinkTable.csv` | Game table (embedded): which parts fit which weapon. |
| `Perk.csv` | Game table (embedded): psionics / perks. |
| `PveAiInfo.csv` | Game table (embedded): PvE AI. |
| `Recipe.csv` | Game table (embedded): crafting recipes. |
| `RewardItem.csv` | Game table (embedded): match reward drops. |

**`server/internal/catalog/`**

| File | What it is for |
|---|---|
| `progression.go` | Mission is a row of Mission.csv. |
| `wordfilter.go` | WordFilter holds the two keyword tables the client ships: Curse.csv (masked out of chat) and Nickname.csv (rejected inside a character name). |
| `wordfilter_test.go` | Tests for wordfilter.go. |

**`server/internal/configuration/`**

| File | What it is for |
|---|---|
| `configuration.go` | Reads the environment settings. |
| `configuration_test.go` | Tests for configuration.go. |

**`server/internal/database/`**

| File | What it is for |
|---|---|
| `database.go` | MongoDB connection. |

**`server/internal/healthcheck/handlers/`**

| File | What it is for |
|---|---|
| `health_check_handler.go` | Health status payload. |
| `health_check_handler_test.go` | Tests for health_check_handler.go. |

**`server/internal/healthcheck/routes/`**

| File | What it is for |
|---|---|
| `health_check_router.go` | /health-check and /alive endpoints (Docker health check). |
| `health_check_router_test.go` | Tests for health_check_router.go. |

**`server/internal/launcher/handlers/`**

| File | What it is for |
|---|---|
| `config_xml.go` | Builds the launcher's Config.xml from the server settings. |
| `launcher_handler.go` | Notice serves the launcher's side pages. |
| `livepatch_helper_test.go` | Tests: livepatch helper. |
| `oauth_request.go` | The launcher's login flow (Steam ticket in, one-time code out). |
| `patch_handler.go` | Serves LivePatch: the manifest and packages, from PATCH_OVERLAY_DIR first, then the embedded fallback. |
| `patch_overlay_test.go` | Tests: patch overlay. |
| `patch_package_test.go` | Tests: patch package. |

**`server/internal/launcher/routes/`**

| File | What it is for |
|---|---|
| `launcher_router.go` | Launcher HTTP routes. |
| `launcher_router_test.go` | A launcher login hands out a fresh code that works for that Steam ID's game login once. |

**`server/internal/middlewares/`**

| File | What it is for |
|---|---|
| `request_logger.go` | secretParams never reach the log: a Steam session ticket or a login code is enough to log in as someone. |
| `request_logger_test.go` | Tests for request_logger.go. |

**`server/internal/models/`**

| File | What it is for |
|---|---|
| `ban.go` | Ban is why and until when an account may not log in. |
| `ban_test.go` | Tests for ban.go. |
| `clan.go` | Clan record. |
| `consume_materials_test.go` | Tests: consume materials. |
| `friend.go` | Friend list and friend requests. |
| `inventory.go` | Loadout is the set of currently equipped items. |
| `mail.go` | Mail is one letter or gift. |
| `player.go` | Player account: character, money, inventory, records, ban, mute. |
| `progress.go` | Progress is everything a player earns outside the shop: missions, quests, medals, attendance and the tutorial. |
| `rank_state.go` | RankState remembers a ladder position across days so the rank arrow can show the change since the start of the day: Base is the position the day began with (the last one seen the day before), Last... |
| `records.go` | MapRecord is the player's record on one map (the profile's per-map and per-mode tables). |

**`server/internal/proudnet/`**

| File | What it is for |
|---|---|
| `actions_ack.go` | The client asks permission for these actions and only needs an ack back. |
| `actions_ack_test.go` | Every *CloseSuccess answer is [u8 destination]: without it the client closes the page with nowhere to go and the menu stays stuck. |
| `admin.go` | Admin panel support: online players, rooms and match servers for /admin/status; recent player reports. |
| `admin_test.go` | The admin panel's console runs commands with owner rights and collects the answers instead of sending them to a session. |
| `adult_flag_test.go` | The menu builds its game options list one entry short for an account that is not adult, and then every row changes the option above it (the Gore row never changed gore). |
| `audit.go` | auditFile records every match start / end and every payout, one JSON object per line, so an admin can trace where currency and items came from. |
| `auth.go` | Game login: checks the launcher's one-time code for the Steam ID, loads or creates the account. |
| `ban_notice_test.go` | Tests: ban notice. |
| `buy_answer_test.go` | The menu's ItemBuyOk(serial, itemIndex) needs the bought item's index: the clan mark window only learns its Clan Mark Change ticket arrived from it. |
| `channel.go` | Channel is one advertised game server. |
| `chat.go` | The general chat block. |
| `clan.go` | Clan pages: create, search, info, ranking (with the word filter on names). |
| `clan_actions.go` | Membership management. |
| `clan_chat.go` | Clan chat. |
| `clan_extras.go` | Clan page text boxes and room invitations to clan members. |
| `clan_info_test.go` | Tests: clan info. |
| `clan_mark.go` | Clan emblem: check and change. |
| `clan_member.go` | Clan member rows and the member list. |
| `clan_member_test.go` | Tests for clan_member.go. |
| `clan_presence.go` | Clan presence events, sent to a player's online clanmates. |
| `clan_rename.go` | Clan rename and the notices members get. |
| `clan_request.go` | Clan applications (the master's applicant table). |
| `clan_request_test.go` | Tests for clan_request.go. |
| `codec_test.go` | Tests: codec. |
| `commands.go` | Chat commands. The stock client's GM senders (Send_GM_KICK_USER, Send_GM_NOTICE_MESSAGE, Send_GM_BAN_USER, ...) are empty stubs and its room UI has no kick button, so leader and GM tools are typed... |
| `connect.go` | ProudNet connection-phase message types. |
| `control_point_test.go` | Tests: control point. |
| `crypto.go` | KeyPair is the server's per-process RSA-1024 key. |
| `crypto_test.go` | Tests for crypto.go. |
| `custom_part_test.go` | RequestBreakCustomItem (0x9862) and RequestEquipCustomItem (0x9861) are the part's serial and nothing else (ZNetwork Send_HANGAR_CUSTOM_BREAK / _EQUIP take one unsigned short). |
| `dedicated.go` | Dedicated match servers (LokiServer.exe from the game's df.arch01). |
| `dedicated_test.go` | Two dedicated servers, two rooms: nothing meant for one reaches the other, and a server that finished a match cannot touch the room's next one. |
| `dispatch_recover_test.go` | A handler that indexes past a short body must not take the server down. |
| `duplicate_login_test.go` | Tests: duplicate login. |
| `errcodes.go` | Failure reasons. Every Answer...Failed carries a u32 reason; the menu turns it into the Loki.strdb text "Z_Error_<reason>" (mp.gfx GetErrorMsg), so a real reason shows a real message instead of the... |
| `errcodes_test.go` | Every reason the server sends must be a Z_Error key the English Loki.strdb has, or the client shows the generic message. |
| `events.go` | Event buffs: timed EXP / point bonuses for every match, one game mode or one map. |
| `events_test.go` | Watch must return at once (it used to take e.mu and then call Active, which takes it again, and hung the server at startup). |
| `features_test.go` | The client shows NotifyCharacter's u64 as the player's exp (it used to carry a Steam-ID-derived character id, which the profile showed as 39934273). |
| `frame.go` | ProudNet framing: one message = a marker plus its payload. |
| `friend.go` | The friend subsystem. |
| `fuzz_handlers_test.go` | TestEveryHandlerSurvivesOddBodies sends every registered request an empty body, a one-byte body, garbage and a well-formed body built from the client's layout, from a logged-in player standing in a... |
| `game_equip.go` | In-match equipment. The hangar loadout does not travel into the game on its own, and 0x909D is a *query*, not an announcement: it carries a single byte, the index of the player being asked about, a... |
| `game_equip_test.go` | Tests for game_equip.go. |
| `game_modes.go` | Mode-specific in-match events. |
| `game_round.go` | In-match reports from the host: pings, kills, round ends. |
| `game_round_test.go` | 0x9249 is the whole report: ZNetwork's reader takes u8 u8 u8, the u32 weapon (sub_100156A0) and u8 u8 u8. |
| `game_session.go` | Match sessions: who is in which match, loading, rejoining, match end. |
| `game_session_test.go` | The sizes below are read from ZNetwork's parsers, not chosen. |
| `game_start.go` | notifyHostServerRow builds 0x921C. |
| `gm_roster.go` | gmRoster is who may use GM commands. |
| `gun_game.go` | Gun Game is Free for All with a weapon ladder: everyone starts on the first weapon, each kill hands the killer the next one, and the match goes to the first player to get a kill on the last step. |
| `gun_game_test.go` | Every pool weapon must be a real PvP weapon of its kind, and GameServer.dll's prefix comparison must see any two of them (and the respawn defaults) as different, whatever order a match draws. |
| `handshake.go` | ProudNet handshake: the client hello and the RSA / session-key exchange. |
| `handshake_test.go` | Tests for handshake.go. |
| `identity.go` | Per-connection player state: account, room, seat, match. |
| `ignored_fields_test.go` | TestIgnoredRequestFields changes one field of a well-formed request at a time and reports the fields whose change makes no difference to anything the server sends back. |
| `items.go` | Inventory actions: equipping, psionics, consumables, shop purchases. |
| `koth.go` | King of the Hill: a Team Deathmatch whose score is the time a team spends alone on a zone ("the hill") that moves around the map. |
| `koth_test.go` | The whole exchange: the round begins, the dedi is asked for a hill, reports it and who stands on it, and the players' top bar gets the points. |
| `load_wait_test.go` | Tests: load wait. |
| `lobby.go` | The lobby: rooms, map/mode lists, starting matches, dedicated-server hand-off. |
| `lobby_live.go` | Live lobby. Players in the lobby see rooms and other lobby players change as it happens instead of only on refresh:  0x8B1B NotifyRoomInfo      [Room::Info] (same row as SendRoomList) 0x8B21 Delete... |
| `lobby_live_test.go` | Tests for lobby_live.go. |
| `login.go` | Login server: channel list and hand-off to the lobby. |
| `loki_smoke_test.go` | TestLokiSmoke hands a match to a real LokiServer.exe, with no players, so the dedicated server's start-up (GameServer.dll on EngineServer.dll through the ZNetwork proxy's engine adapter) can be wat... |
| `mail.go` | Mail (0x9C41..0x9C4B -> 0x9CA5..0x9CBE) and gifts (0x9E35..0x9E3B -> 0x9E99..0x9EA9). |
| `mail_test.go` | Tests for mail.go. |
| `match_reward.go` | End-of-match reward list. |
| `match_reward_test.go` | Tests for match_reward.go. |
| `match_rounds.go` | Round winners. TDM, Control Point and the other one-round modes are decided at the end by kills or objective time; Demolition and Run Away play several rounds and the match goes to the team that wo... |
| `match_rounds_test.go` | Tests for match_rounds.go. |
| `match_stats.go` | Match stats for the audit log: pings, quits, drops. |
| `match_stats_test.go` | A dedicated match everybody leaves now leaves a trace: who quit, who dropped (no leave request: a crash), the abandon, and the pings. |
| `medals.go` | Medals and challenges. |
| `moderation.go` | Player reports (in-game report button), mute and ban. |
| `notify_host_server_test.go` | The stock ZNetwork stub reads four bytes after the address; a short row leaves the client's "dial the host" flag as stack garbage. |
| `options_test.go` | Tests: options. |
| `payloads.go` | Byte-building helpers for message bodies. |
| `player_directory.go` | PlayerDirectory keeps two spreadsheet files for whoever runs the server:  players.csv  one row per Steam account: character name, earlier names, Steam profile link, first and last login, login coun... |
| `player_directory_test.go` | Tests for player_directory.go. |
| `profile.go` | Profile pages: character id, records, ranks. |
| `profile_test.go` | Two clients on the same server must never look like the same person, which is what a constant character id did. |
| `progression.go` | Wire formats below were read out of ZNetwork's proxies (client -> server) and stubs (server -> client); see docs/ZNETWORK_RMI_IDS.md for the id list. |
| `pve_defeat_test.go` | Tests: pve defeat. |
| `pve_tickets.go` | PvE "Operation Plan" ticket cost (PVE_TICKETS). |
| `quick_join.go` | Quick join: find a room for a mode / map. |
| `ranked.go` | Ranked matchmaking. A room leader registers the room with the "match" button; the server pairs two registered rooms playing the same mode, moves the second room's players into the first as the othe... |
| `rejoin_test.go` | Tests: rejoin. |
| `release_session_test.go` | A player holds two connections while a match runs: the lobby one that owns the room seat, and the in-game one. |
| `rmi.go` | Message is an application RMI: an id and its serialized parameters. |
| `rmi_test.go` | Tests for rmi.go. |
| `room.go` | User indexes. Each account gets a small number at its first login of this server run (the same one on every later login), sent to its client in AnswerCheckCredential and used as its room user id. |
| `room_invite.go` | Inviting lobby players from the room screen, and the lobby's mode/map room counter. |
| `room_invite_test.go` | Tests for room_invite.go. |
| `room_registry.go` | RoomRegistry is the server's list of live rooms. |
| `room_registry_test.go` | Tests for room_registry.go. |
| `room_settings.go` | Room controls the stock client can send. |
| `room_settings_test.go` | Settings never touch the room's state (dead chat used to land there and show a waiting room as playing) and public follows the password. |
| `safely.go` | safely runs f and turns a panic into a logged error, so a bug in background work (lobby feed, ranked queue, delayed match ends) cannot stop the server. |
| `server.go` | ProudNet TCP server: connections, handshake, dispatch of messages to handlers. |
| `session.go` | Session is the per-connection ProudNet state: the transport, the negotiated session key and the outgoing encryption counter. |
| `session_registry.go` | SessionRegistry indexes authenticated ProudNet sessions by account ID. |
| `soul_king_test.go` | Soul King (the map table's Ghost rows, MapMode 6) is one round that the host times: its time-out ends the match for the seat holding the most souls, and only the host may report it. |
| `string.go` | WriteProudString appends a ProudNet UTF-16 string: a varint character count followed by the UTF-16LE bytes. |
| `string_test.go` | Tests for string.go. |

**`server/internal/proudnet/testdata/`**

| File | What it is for |
|---|---|
| `z_errors.json` | Error keys present in the English Loki.strdb (tests check every reason the server sends). |

**`server/internal/proudnet/`**

| File | What it is for |
|---|---|
| `varint.go` | ProudNet variable-length integers. |
| `wire_builders_test.go` | TestEveryBuilderMatchesTheClient builds each server message body from realistic data and parses it against the client's layout (wirespec.json). |
| `wire_fields_test.go` | Field coverage: every server message the tests make is walked field by field against the client's layout, and each field remembers whether it was ever non-zero. |
| `wire_main_test.go` | TestMain runs every test with the wire check collecting: each message the tests make the server send is parsed against the client's layout, and the mismatches are listed at the end (WIRE_STRICT=1 f... |
| `wirecheck.go` | Parses messages against wirespec.json (used by the tests). |
| `wirespec.json` | The client's message layouts (recovered from ZNetwork.dll); tests check every server message against it. |

**`server/internal/repositories/`**

| File | What it is for |
|---|---|
| `clan_repository.go` | Clans in MongoDB. |
| `mail_repository.go` | Mail in MongoDB. |
| `memory_clan_repository.go` | In-memory clans (tests). |
| `memory_player_repository.go` | In-memory players (tests). |
| `player_repository.go` | Players in MongoDB (unique names ignoring case). |

**`server/internal/services/`**

| File | What it is for |
|---|---|
| `boosts.go` | Match boosters. FunctionItem.csv gives some items a percentage bonus to match pay (FunctionType: 1 PointUp, 2 ExpUp, 5 HeadshotExpUp, 6 DoubleUp = both exp and point). |
| `boosts_test.go` | Catalog items used: 42400102 "EXP Up 30_Period_24" (FunctionIndex 202, ExpUp 30%), 32400101 "GEAR_Goggle_01" (FunctionIndex 204, ExpUp 3%), 42400602-ish point boosters are covered by the same code... |
| `challenges.go` | Challenge progress from match results. |
| `clan_membership.go` | Joining, leaving, promoting and kicking clan members. |
| `clan_membership_test.go` | Tests for clan_membership.go. |
| `clan_rename.go` | Clan rename rules (master only; the record is re-created under the new name). |
| `clan_service.go` | Clans: create, search, info, ranking. |
| `consumables.go` | FunctionClanMarkChange is the catalog FunctionIndex shared by every item that pays for repainting a clan emblem, free or cash. |
| `friend_service.go` | Friends and friend requests. |
| `friend_service_test.go` | Tests for friend_service.go. |
| `mail_service.go` | Mail and gifts. |
| `player_names_test.go` | Tests: player names. |
| `player_service.go` | Accounts and items: login, shop, capsules, crafting, inventory, money. |
| `player_service_test.go` | PartLinkTable.csv is the whitelist of which custom parts fit which weapon. |
| `progression.go` | Match pay. The client data has no exp / point formula (every RewardItem.csv row pays 0 exp and 0 point; those rows only drop items), so the server pays a flat amount for playing plus per-action bon... |
| `progression_test.go` | The client counts chips, tickets and crafting plans by the family's "_Count_NoItem" index, so shop packs must stack there. |
| `weapon_parts_test.go` | The client asks to take a weapon part off, or put it back, with the part's serial alone (ZNetwork Send_HANGAR_CUSTOM_BREAK / _EQUIP). |

**`server/pkg/clock/`**

| File | What it is for |
|---|---|
| `clock.go` | Clock (real time). |
| `clock_interface.go` | Clock interface (so tests can fix the time). |
| `clock_mock.go` | Clock mock for tests. |

**`server/pkg/logger/`**

| File | What it is for |
|---|---|
| `logger.go` | JSON logger. |
| `logger_mock.go` | Logger mock for tests. |
| `logger_test.go` | Tests for logger.go. |

**`server/pkg/utils/`**

| File | What it is for |
|---|---|
| `test_utils.go` | Test helpers. |
| `test_utils_test.go` | Tests for test_utils.go. |

**`server/`**

| File | What it is for |
|---|---|
| `sonar-project.properties` | SonarQube settings (template). |

**`server/tools/hooks/`**

| File | What it is for |
|---|---|
| `pre-commit` | Git hook: formatting and checks before a commit. |
| `pre-push` | Git hook: tests before a push. |

**`server/tools/`**

| File | What it is for |
|---|---|
| `setup.sh` | Installs the git hooks below. |

## server/scripts/: client and match-server patch scripts

One folder per feature. Each script's header says what it changes, where the result goes and how to run it. They work on your own game files; deploy.sh scripts are examples written for one server layout (/opt/fear-online, /root/...).


**`server/scripts/`**

| File | What it is for |
|---|---|
| `announce-client-update.py` | Notify connected players when the launcher starts serving a new manifest. |

**`server/scripts/borderless/`**

| File | What it is for |
|---|---|
| `add-option-clip.py` | Interface\GameFlash\Common\OptionPopup.gfx: a second tick box on the video options panel, with its label. |
| `edit_video_panel.py` | Options > Video: a "Borderless Window" tick box. |
| `patch-engine.py` | Engine.exe (live build, md5 77e771ed66443395c955ba6d4c4d746f): borderless fullscreen. |
| `patch-gameclient-desktop.py` | GameClient.dll (md5 3f871bdb139fb0b9c2a5323cf0654dd8, the build with the window position clamp): tells the menu the size of the desktop. |
| `patch-gameclient.py` | GameClient.dll (live build, md5 ba11c96eb231cdc999351005a25e7f4b): a windowed game window is never placed above or left of the screen. |
| `test-desktop-size.py` | Starts the test copy of the game on a world and logs what GameClient tells the menu about the resolution: every SetVariable of a name containing "Desktop" or "ResolutionIndex" made from sub_100843C... |
| `test-window.py` | Starts the test copy of the game on a world in a given display mode and reports what its window does when the game loses focus, gets it back, and is minimised and restored: window style, rectangle,... |
| `test_open_options.py` | TEST ONLY (never published): the options popup opens by itself on the video tab 25 s after it is created, and the Borderless tick box is clicked 6 s later, so the panel can be captured from inside... |

**`server/scripts/chat-font/`**

| File | What it is for |
|---|---|
| `fontfix.py` | Lets players type (and read) non-English text in the outgame popups. |
| `livecheck.py` | Are the local movies the ones the live launcher manifest lists? |

**`server/scripts/`**

| File | What it is for |
|---|---|
| `check-launcher-prerequisites.ps1` | Checks a player PC's launcher files against the server manifest. |
| `deploy-lobby-only.sh` | Example lobby-only deploy. |
| `enable-buffered-launcher-checks.py` | Update the supported FEAR Online launchers with faster file verification. |

**`server/scripts/exit-crash/`**

| File | What it is for |
|---|---|
| `CMakeLists.txt` | Builds the unload test tool. |
| `build-package.py` | Builds the launcher package for the patched GameClient.dll and the manifest that lists it. |
| `patch-gameclient.py` | GameClient.dll (build 0x54865E7B, md5 3508f0fa2c7dccd70b793a4a798e7137): stop the crash on a clean quit (Engine.exe 0xC0000005 in GameClient.dll at +0x34C0F4, every time the game window is closed). |
| `publish.py` | Publishes the patched GameClient.dll into the launcher patch overlay: the package first, the manifest last, each put in place atomically. |
| `unload.c` | Loads a DLL (GameClient.dll) from its folder and frees it again, which runs the DLL's static constructors and destructors the way a clean engine quit does. |

**`server/scripts/`**

| File | What it is for |
|---|---|
| `extract_catalog.py` | Extract the game's reference-data catalogs from the .Arch01 files into CSVs that the catalog package embeds. |

**`server/scripts/f3-map/`**

| File | What it is for |
|---|---|
| `make_preview.py` | Map picture for the map picker / loading screen (patch_minimap_f3.py): a 512x1024 DXT1 .tex whose centred 512x256 band (the part the menu shows) is a 2:1 crop of a F.E.A.R. 3 loading screen (the ri... |
| `patch_minimap_f3.py` | Add converted F.E.A.R. 3 maps to the map picture (Icon_Minimap.gfx) and the loading screen (loadbar.gfx), on top of the LIVE movies that already carry the F.E.A.R. 2 maps (patch_minimap_fear2.py, t... |
| `patch_minimap_fear2.py` | Add the original F.E.A.R. 2 preview textures to the Online menu timelines. |
| `strdb_labels.py` | Map names for the menus: the map picker shows the string "Z_Map_<name>" of Game\database_string\...\Loki.strdb (SKDB v5) for a map's MapDisplay and MapName; without them it shows "Invalid String ID". |

**`server/scripts/fall-damage/`**

| File | What it is for |
|---|---|
| `deploy.sh` | Scenario restart fade-in + fall damage: - lobby: when a scenario round restarts after a wipe it tells the worker; - worker proxy: then runs "msg player (fadein 1.0);msg player (showhud 1)" (a round... |
| `gadb_hash_table.bin` | Byte table of the game's attribute-name hash (to find records in .gamedb files). |
| `set-fall-damage.py` | Fall damage, toned down. |

**`server/scripts/`**

| File | What it is for |
|---|---|
| `fix-hud-global-refs.py` | Rewrites `_global.HUD` class-package reads in an AS2 GFX movie back to the bare `HUD` lookup the original compiler emitted, without moving a byte. |
| `guidelines-checker.py` | Checks the code against GUIDELINES.md (CI). |

**`server/scripts/gun-game-menu/`**

| File | What it is for |
|---|---|
| `build-packages.py` | Builds the launcher packages for the Gun Game menu changes. |
| `publish.py` | Publishes staged client packages into the launcher patch overlay: packages first, the manifest last, each replaced atomically; the previous files are kept in <stage>/previous. |

**`server/scripts/gun-game-menu/scripts/__Packages/Common/`**

| File | What it is for |
|---|---|
| `ModeInfo.as` | ActionScript 2 source of the menu class ModeInfo, edited and compiled back into the menu movie. |
| `ModeInfoManager.as` | ActionScript 2 source of the menu class ModeInfoManager, edited and compiled back into the menu movie. |
| `RoomInfo.as` | ActionScript 2 source of the menu class RoomInfo, edited and compiled back into the menu movie. |

**`server/scripts/gun-game-menu/scripts/__Packages/OutGame/WaitRoom/`**

| File | What it is for |
|---|---|
| `ChangeRoomOptionPopup.as` | ActionScript 2 source of the menu class ChangeRoomOptionPopup, edited and compiled back into the menu movie. |

**`server/scripts/gun-game-pickups/`**

| File | What it is for |
|---|---|
| `deploy.sh` | Worker proxy only: in Gun Game, weapons lying in the map cannot be picked up, and the weapon check runs from the start of the match (it used to wait for the first kill). |

**`server/scripts/`**

| File | What it is for |
|---|---|
| `install-launcher-compatibility.ps1` | Makes Launcher.exe run without admin rights (so Steam Input reaches the game). |

**`server/scripts/koth-menu/`**

| File | What it is for |
|---|---|
| `build-packages.py` | Builds the launcher packages for the King of the Hill menu changes. |
| `deploy.sh` | King of the Hill on the host screen. |

**`server/scripts/koth/`**

| File | What it is for |
|---|---|
| `deploy.sh` | King of the Hill: Team Deathmatch rooms titled "koth" / "king of the hill" score by holding a moving zone (lobby rules + worker proxy that shows the zone). |
| `smoke-koth.sh` | Smoke: host a Team Deathmatch on a real LokiServer with the staged proxy and ask it for two King of the Hill hills (FEAR_KOTH_TEST puts them at a start point, there being no players). |

**`server/scripts/`**

| File | What it is for |
|---|---|
| `launcher-check-cache.c` | Source of FearLauncherChecks.dll: cached, buffered file checks for the launcher. |

**`server/scripts/mech-sounds/`**

| File | What it is for |
|---|---|
| `add-sound-records.py` | Armored Front (TCP_EPA_TH_01): the robot had no movement sounds for its pilot. |
| `build-package.py` | Builds the launcher package for the new Loki.gamedb and the manifest that lists it, from the live package and manifest. |
| `dbattr.c` | Prints one attribute of every record of a category, read through the game's own GameDatabase.dll (so types and defaults are the game's). |
| `dbcheck.c` | Opens a .gamedb with the game's own GameDatabase.dll and prints what it resolves: the record count of every category, whether the named Sound records are found, and the target of every record link... |
| `deploy-database.sh` | Game database only (no lobby restart): the Armored Front mission record now lists the map's sound bank. |
| `deploy.sh` | Options and robot sounds update: - lobby: every account is told it is adult (NotifyUserAdult), so the game options list lines up with what a click changes (the Gore row); - game database (workers a... |
| `gadb_hash_table.bin` | Byte table of the game's attribute-name hash (to find records in .gamedb files). |
| `notice-and-deploy.sh` | Announces a restart to everybody online (5 minutes, 3 minutes, 1 minute, 10 seconds), then runs the staged deploy. |
| `publish.py` | Publishes the staged Loki.gamedb package into the launcher patch overlay: the package first, the manifest last, each replaced atomically; the previous files are kept in <stage>/previous. |
| `set-mission-sound.py` | Armored Front (TCP_EPA_TH_01): load the map's own sound bank. |
| `set-sound-loops.py` | Armored Front: robot sounds that never stopped. |

**`server/scripts/modes-update/`**

| File | What it is for |
|---|---|
| `blockcmp.py` | Compares the action blocks of two menu movies. |
| `build-packages.py` | Builds the launcher packages for the modes update. |
| `deploy.sh` | Modes update: King of the Hill hill placement (middle, fair to both spawns, towards the team behind), Gun Game last step keeps no gun, chat lines carry their sender, King of the Hill / Gun Game nam... |
| `edit_popup.py` | The in-room options popup lists every open mode (it was built to, then pinned to the room's own mode by nONEMODE = true). |
| `publish.py` | Publishes staged client packages into the launcher patch overlay: packages first, the manifest last, each replaced atomically; the previous files are kept in <stage>/previous. |

**`server/scripts/modes-update/scripts/__Packages/Enum/`**

| File | What it is for |
|---|---|
| `GameModes.as` | ActionScript 2 source of the menu class GameModes, edited and compiled back into the menu movie. |

**`server/scripts/modes-update/scripts/__Packages/OutGame/WaitRoom/`**

| File | What it is for |
|---|---|
| `ChangeRoomOptionPopup.as` | ActionScript 2 source of the menu class ChangeRoomOptionPopup, edited and compiled back into the menu movie. |

**`server/scripts/options-list/`**

| File | What it is for |
|---|---|
| `blockcmp.py` | Compares the action blocks of the live and the rebuilt menu files (listings made by the scratchpad tools/as2dis.py: <name>_live.txt and <name>_new.txt in the current folder) and says which blocks d... |
| `build-packages.py` | Builds the launcher packages for the two menu files and the manifest that lists them, from the live packages and manifest. |
| `edit_options.py` | The game options list (Options > Environment) changed the wrong setting. |
| `publish.py` | Publishes the staged menu packages into the launcher patch overlay: the packages first, the manifest last, each replaced atomically; the previous files are kept in <stage>/previous. |

**`server/scripts/options-list/scripts/__Packages/Common/Option/`**

| File | What it is for |
|---|---|
| `EnvironmentList.as` | ActionScript 2 source of the menu class EnvironmentList, edited and compiled back into the menu movie. |
| `EnvironmentOptionPanel.as` | ActionScript 2 source of the menu class EnvironmentOptionPanel, edited and compiled back into the menu movie. |

**`server/scripts/`**

| File | What it is for |
|---|---|
| `patch-ffa-top-bar.py` | Free for All top bar: replace the "K / D / A  k / d / a" label with the leader's score ("1st: 9"), in place and without moving a byte. |
| `patch-pulse-animation.py` | Bind the Pulse Weapon's original F.E.A.R. 2 clips in F.E.A.R. Online. |

**`server/scripts/pve-checkpoint/`**

| File | What it is for |
|---|---|
| `deploy.sh` | PvE checkpoints: a team wipe restarts the round from its checkpoint (lobby), and the worker's 13-minute round time applies to Free for All maps only. |
| `smoke-cp.sh` | Smoke: host a match on a real LokiServer with the staged proxy. |

**`server/scripts/`**

| File | What it is for |
|---|---|
| `read_antl.py` | Read the two packed version 5 LithTech animation tree layouts. |
| `run-dedicated.ps1` | Windows: keeps a pool of LokiServer.exe match servers running (restarts each after its match). |

**`server/scripts/scenario-room-options/`**

| File | What it is for |
|---|---|
| `blockcmp.py` | Compares the action blocks of the live and the rebuilt lobby menu (main_live.txt and main_new.txt in the current folder, made by the scratchpad tools/as2dis.py) and prints the lines that differ. |
| `edit_wait_room.py` | Room Options in a scenario room (main.gfx, the lobby menu). |
| `test-frontend-load.py` | Starts the test copy at the front-end (no +runworld, login pointed at a dead address) and lists the menu movies (.gfx) the game opens, then says whether the game is still running. |

**`server/scripts/soul-king/`**

| File | What it is for |
|---|---|
| `build-ai-db.py` | Soul King (the game's "Ghost" mode): the properties of the soldiers the worker proxy creates, as a game database the proxy opens beside itself (Game\soulking.gamedb). |
| `build-packages.py` | Soul King release, client side: the launcher package of the map table (e3.Arch01) and the manifest that lists it, from the live package and manifest, plus the same table for the workers. |
| `build-spots.py` | Soul King: where the soldiers of a level appear (Game\soulking.txt on the worker, read by the proxy: lines "<level> x y z"). |
| `deploy-fixes.sh` | Soul King fixes: players go in as specters (lobby sends the specter character and its attack), the wait room shows everyone (one team), and the worker proxy also puts soldiers where players have be... |
| `deploy.sh` | Soul King (the game's "Ghost" mode) on Kill House: - lobby: map table row 618 (MapMode 6 on TAM_Killhouse), the match ends on the host's time-out for the Soul King, results per player; - workers: t... |
| `gadb_hash_table.bin` | Byte table of the game's attribute-name hash (to find records in .gamedb files). |

**`server/scripts/soul-king/local-test/`**

| File | What it is for |
|---|---|
| `aitemplates.py` | Every CAI object of every world with its main properties (counted). |
| `fnbody.py` | Prints the decompiled body of a function, following thunks to the real one. |
| `gadb.py` | LithTech GADB v6 reader. |
| `gadb_hash_table.bin` | Byte table of the game's attribute-name hash (to find records in .gamedb files). |
| `gadbdump.py` | Dumps records with attribute names resolved from a dictionary of every identifier-like string in the game DLLs (cached in names.cache beside this script; delete it to rebuild). |
| `lightsurvey.py` | Survey of LightDirectional / WorldProperties settings over every stock world (loose files and the .Arch01 archives). |
| `make-runtime.py` | A second copy of the game folder for running a test LokiServer while the real game is open: big asset files are hard links (never written by the server), everything else is copied, logs/dumps/backu... |
| `names.cache` | Cache of attribute names for gadbdump.py. |
| `objprops.py` | Server objects of a class with their properties from the world's .gamedb (names resolved like gadbdump.py; yes/no values are bits of the record's first value). |
| `objrec.py` | (all attributes, raw) |
| `smoke-rt.sh` | Runs the Go smoke lobby and a LokiServer from the separate test runtime folder (so the game that is open is not touched), then prints the soul king lines of that server's own proxy log. |
| `wldobjs.py` | Lists the objects of a server world file: index, class, name, position, rotation. |
| `worldscan.py` | For every server world file (.wldsrvr) counts how often some object class names and other strings occur, and gives the file sizes. |

**`server/scripts/soul-king/`**

| File | What it is for |
|---|---|
| `publish.py` | Publishes the staged map table package into the launcher patch overlay: the packages first, the manifest last, each replaced atomically; the previous files are kept in <stage>/previous. |
| `smoke-sk.sh` | Smoke: host a Soul King match on a real LokiServer (test lobby, Wine worker) with the staged proxy, map table and soldier files. |
| `sniper_weapon.py` | Soul King sniper weapon. |
| `strdb_weapon_names.py` | Weapon names for the HUD. |

**`server/scripts/weapon-parts/`**

| File | What it is for |
|---|---|
| `deploy.sh` | Lobby only: weapon parts come off and go back on (the client sends the part serial alone), parts pushed out of a slot stay with their weapon, /help names the new modes. |

**`server/scripts/worker-logs/`**

| File | What it is for |
|---|---|
| `apply.sh` | Applies keep-worker-logs.py and recreates the three match workers (not the lobby). |
| `keep-worker-logs.py` | Keep the match workers' proxy logs. |

**`server/scripts/x3-stub/`**

| File | What it is for |
|---|---|
| `build-package.py` | Builds the launcher package for the x3.xem replacement and the manifest that lists it. |
| `publish.py` | Publishes the x3.xem replacement into the launcher patch overlay: the package first, the manifest last, each put in place atomically. |

## server/docs/: protocol notes

Reverse-engineered wire formats and message ids, hosting notes.


**`server/docs/`**

| File | What it is for |
|---|---|
| `CLAN_EVENT_FLOW_RESEARCH.md` | FEAR Online — Clan event flow and online-session architecture |
| `CLAN_MEMBER_COUNTS_WIRE.md` | Common::Standard::Clan aggregate member counts |
| `CLAN_MEMBER_WIRE.md` | Common::Standard::Clan::Member wire format |
| `HOSTING.md` | Hosting the server for other players |
| `VPS_GAME_UPDATE_WORKFLOW.md` | F.E.A.R. Online VPS and game update handoff |
| `ZNETWORK_RMI_FORMATS.md` | ZNetwork RMI wire formats |
| `ZNETWORK_RMI_IDS.md` | ZNetwork RMI ids |

## dlls_stubs/: the three game DLLs (C, 32-bit MSVC)

ZNetwork proxy (match servers), ZLauncher (players), x3.xem anti-cheat stub (players). GUIDE.md step 3.


**`dlls_stubs/`**

| File | What it is for |
|---|---|
| `CMakeLists.txt` | CMake project for all three DLLs (32-bit MSVC only). |
| `README.md` | FEAR Online — DLL stubs |

**`dlls_stubs/x3_stub/`**

| File | What it is for |
|---|---|
| `CMakeLists.txt` | Builds x3.xem (the anti-cheat stub). |
| `x3_stub.c` | x3.xem replacement: the game's anti-cheat (XIGNCODE3), switched off. |
| `x3_stub.def` | Exports of x3.xem. |
| `x3_stub.rc` | Version resource of x3.xem. |

**`dlls_stubs/zlauncher_stub/`**

| File | What it is for |
|---|---|
| `CMakeLists.txt` | Builds ZLauncher.dll. |
| `ZLauncher.def` | Exports of ZLauncher.dll (pinned to the original's). |
| `zlauncher_stub.c` | ZLauncher.dll: the launcher's login stub, reimplemented to log in through your server. |

**`dlls_stubs/znetwork_stub/`**

| File | What it is for |
|---|---|
| `CMakeLists.txt` | Builds the ZNetwork.dll proxy. |
| `engine_adapter.c` | Engine interface adapter for the dedicated server (LokiServer.exe). |
| `fast_udp.c` | Fast UDP for LokiServer under Wine. |
| `forwards.h` | Generated by generate-forwards.py - do not edit by hand. |
| `proxy.c` | The ZNetwork.dll proxy: forwards to ZNetwork_orig.dll and, on match servers, adds the custom modes (Gun Game, King of the Hill, Soul King soldiers), crash guards and logging. |

## client_files/: map tools and client notes

`map-prototypes/fear3/` is the F.E.A.R. 3 map converter (see its README); `compile-room/` and `night-ward/` are earlier map prototypes.


**`client_files/CSV/`**

| File | What it is for |
|---|---|
| `Challenges.csv` | Challenges table the stock client reads as plain text from FEAR_Online\CSV (same rows as the lobby's copy). |

**`client_files/Game/`**

| File | What it is for |
|---|---|
| `GameServer.dll.README.md` | The GameServer.dll patch (PvE AI attacks players; teams in PvE): why, what changes, hashes. |

**`client_files/`**

| File | What it is for |
|---|---|
| `README.md` | What the client_files folder holds. |

**`client_files/map-prototypes/compile-room/`**

| File | What it is for |
|---|---|
| `compile_room.json` | Box-brush room description for the FEAR 1 SDK room prototype. |
| `export_world.py` | Export a one-model room cooked by the FEAR 1 SDK into FEAR Online files. |
| `map_editor.py` | Edit box brushes, lights, and multiplayer spawns and export a FEAR SDK world. |
| `test_export_world.py` | Tests for export_world.py. |

**`client_files/map-prototypes/fear3/`**

| File | What it is for |
|---|---|
| `README.md` | F.E.A.R. 3 maps → F.E.A.R. Online |
| `assets.py` | F.E.A.R. 3 asset access: finds a file by its game path (as level and object files name them: any case, "/" or "\", with or without a leading slash) in the game's packs and extracts it to a cache fo... |
| `convert_level.py` | F.E.A.R. 3 level -> F.E.A.R. Online world files (server side so far): <name>.wld      physics world: BSP + Havok collision (wldwrite.py) <name>.wldsrvr  server object list <name>.gamedb   server ob... |
| `dspack.py` | F.E.A.R. 3 .dsPack ("mgf " archive) reader. |
| `f3graph.py` | F.E.A.R. 3 material graphs: the colour a material really shows. |
| `f3mat.py` | F.E.A.R. 3 materials -> F.E.A.R. Online materials and textures. |
| `gadb_hash_table.bin` | Byte table of the game's attribute-name hash (used to find records in .gamedb files). |
| `gadb_write.py` | Writes a level object database (<level>.gamedb, GADB 6) the way the game's own level files are laid out: one category "ObjectDB", one record "ObjectRec" per object (the object list refers to record... |
| `hkcoll.py` | F.E.A.R. 3 collision (.HKX, Havok 2010.2) -> triangles in the object's space. |
| `hkx.py` | Havok binary packfile reader (the .HKX files of F.E.A.R. 3: Havok 2010.2, 32-bit little endian layout). |
| `lsvbake.py` | Baked light volumes for converted levels: F.E.A.R. Online lights static world geometry mostly from LightStaticVolume objects (stock Kill House is nearly black without them). |
| `ltar.py` | F.E.A.R. Online archives (.Arch01, "LTAR" version 3): header: "LTAR", version, name table size, folder count, file count, 3 x u32, 16-byte hash name table (zero-terminated names; folder names are f... |
| `ltmi.py` | F.E.A.R. Online material files (.mat, "LTMI" version 4): header: "LTMI", 4, data size, texture count u16, scalar count u16, scalar bytes, a shader-specific u32 shader path: u16 length + text (no te... |
| `lzd.py` | F.E.A.R. 3 "Lzd" block decompressor (Despair engine), after the game's own code (F.E.A.R. 3 dev.exe: sub_45C1B0 block, sub_463040 Huffman table, sub_463200 long codes, sub_45BDF0 token loop). |

**`client_files/map-prototypes/fear3/maps/`**

| File | What it is for |
|---|---|
| `fear3.json` | Converter settings for the F.E.A.R. 3 maps (which levels, names, offsets). |
| `tarmac.json` | Converter settings for Tarmac. |

**`client_files/map-prototypes/fear3/`**

| File | What it is for |
|---|---|
| `mopp.py` | Havok MOPP code: a box query interpreter (port of the opcode semantics of the engine's hkpMoppLongRayVirtualMachine, F.E.A.R. Online Engine.exe sub_506840) and the code info that goes with it. |
| `navgen.py` | AI nav mesh for a converted level, in the layout of the stock meshes (navmesh.py; checked against tam_killhouse): poly  (84 bytes): id, normal index, component, link (-1), AINavMesh object id, cent... |
| `navmesh.py` | F.E.A.R. Online AI nav mesh (blind object data of type 0x83F47C31 in a .wld). |
| `navspots.py` | Soul King soldier spots for a converted level: "<level> x y z" lines for Game\soulking.txt (see the proxy's Soul King module). |
| `package_release.py` | Launcher release of a converted map: packages (.pd = [u32 size][0x800 UTF-16 name][3 x u64 file times][u32 packed size] + zlib) for every file, and the manifest (PrerequisiteList.xml, UTF-16) with... |
| `preview.py` | Top-down preview of a triangle soup: every triangle projected on X/Z and filled, shaded by height (highest surface wins). |
| `publish_release.py` | Publishes a package_release.py stage into the launcher patch overlay: new packages first, then the replaced ones, the manifest last, each replaced atomically. |
| `register_map.py` | Registers converted maps the way the F.E.A.R. 2 maps were registered (F:/FEAR-Online-FEAR2-map-test-prep/registration/build_registration.py), on top of the LIVE files instead of the stock ones: Lok... |
| `renav_stock.py` | A full AI nav mesh for a stock F.E.A.R. Online map whose own one covers only part of it (Kill House: 166 polygons, all in the basement at y -1880, so Soul King soldiers spawned anywhere else never... |
| `render.py` | Client render files of a converted level (.global.wldmsh + .wldclnt), in the layout of compile-room/export_world.py render_files (which the game loaded), with any number of sections: each material'... |
| `rorf.py` | F.E.A.R. 3 (Despair engine) "RORF" container ("FlexML" binary), the format of .dsworld, .dsobject, .DSMODEL, .dsMaterial, .dsmpinf and other files. |
| `settle.py` | Props that F.E.A.R. 3's physics drops onto the floor when the level starts. |
| `texconv.py` | F.E.A.R. 3 textures (.tif in the packs: a tagged header, then "d" + size + the image data of all mips, top mip first) -> F.E.A.R. Online .tex ("TEXR", 1, 0x00020100, then a DDS file). |
| `texpreview.py` | Textured top-down preview of a converted level, read back from the files the converter wrote (.wldclnt + .global.wldmsh, the materials' diffuse textures from <out>/Game or the F.E.A.R. Online archi... |

**`client_files/map-prototypes/fear3/tools/`**

| File | What it is for |
|---|---|
| `grabframe.py` | Local look at a level, captured from inside the game: starts the test copy on a world (+runworld, FEAR_LOCAL_FADEIN), hooks IDirect3DDevice9::Present and, at the given times, saves the back buffer... |
| `lookat.py` | A frame from a chosen place: every GameStartPoint of the test runtime's <map>.wldsrvr is moved to (x, z) on the collision floor under it, facing (tx, tz); the frame is grabbed (grabframe.py) and th... |
| `lsvsample.py` | LSV values (x scale) at each GameStartPoint of a converted map folder |
| `matsurvey.py` | Converted materials of a map folder (<out>/<name>.wldclnt + <out>/Game): average diffuse colour and the area each covers (from the render mesh), brightest and darkest first. |
| `views.py` | Frames from several start points of a converted map in the test runtime: for each chosen start N the runtime's <map>.wldsrvr gets every GameStartPoint moved onto start N (position and yaw), the fra... |

**`client_files/map-prototypes/fear3/`**

| File | What it is for |
|---|---|
| `wldcoll.py` | The Havok collision part of a F.E.A.R. Online .wld: one shape per world model. |
| `wldp.py` | F.E.A.R. Online physics world (.wld, "WLDP" version 126) reader, enough to find where each part of the file starts. |
| `wldwrite.py` | Writes a F.E.A.R. Online physics world (.wld, WLDP 126) with one world model ("PhysicsBSP") from a triangle soup: - the BSP model: points and polygons in centimetres, planes as a shared normal list... |
| `world.py` | F.E.A.R. 3 level -> triangle soup. |

**`client_files/map-prototypes/night-ward/`**

| File | What it is for |
|---|---|
| `night_ward.json` | Layout of an original map prototype (Night Ward). |
| `ward_annex.json` | Layout of the Night Ward annex. |

## starter-kit/: what players install

Setup script and launcher files. Binaries are not included: build or patch them (GUIDE.md step 6).


**`starter-kit/`**

| File | What it is for |
|---|---|
| `CHECKSUMS.txt` | SHA-256 of the starter-kit files (update it for the binaries you ship). |
| `FEAR-Online-Setup.bat` | Player setup: adds the game in Steam, fixes the install hang, copies game-files, makes a shortcut, starts the game. |
| `READ ME FIRST.txt` | Player instructions and fixes. |

**`starter-kit/game-files/`**

| File | What it is for |
|---|---|
| `Launcher.ini` | Launcher version. |

**`starter-kit/game-files/LauncherData/`**

| File | What it is for |
|---|---|
| `Config.xml` | Launcher settings with the server address (UTF-16; replace 203.0.113.10 with your IP). |

**`starter-kit/`**

| File | What it is for |
|---|---|
| `setup-helper.ps1` | F.E.A.R. Online community server - file installer (run by FEAR-Online-Setup.bat, as administrator). |

## tools/: admin panel, map tools, debugging, deploy examples

`panel/` is the admin web panel; `maps/` the map survey/debug tools used with the converter; `debug/` crash-dump and disassembly helpers; `deploy-examples/` real deploy scripts to adapt.


**`tools/debug/`**

| File | What it is for |
|---|---|
| `after_restart.py` | ... For every checkpoint restart: the highest character id that had died before it (ids grow as characters are created), then every character death in the next 3 minutes, marked OLD when its id is... |
| `bindings.py` | Default key bindings of Loki.gamedb: each Binding struct of a Profile/Inputs/PC/Bindings record. |
| `disasm.py` | Disassembles a function of a Windows DLL/EXE at an address or export (needs capstone + pefile; run with python -P). |
| `dormant_db.py` | What the game database says about dormant AI: damage types that wake them, the wait time and sleep alignment constants, and which records mention the Dormant sensor. |
| `mdmp.py` | Reads a Windows crash dump: exception, faulting module + offset, registers, stack scan. |
| `proxybools.py` | Yes/no attributes of Character/Proxy records: raw attribute slots, to check how bools are stored. |
| `proxyrec.py` | Proxy records of Loki.gamedb with yes/no values decoded as bits of the record's first value. |

**`tools/deploy-examples/`**

| File | What it is for |
|---|---|
| `lobby.sh` | Example lobby deploy: player check, keep the old image, health check, require 3 match servers back, roll back on failure. |
| `scheduled-restart.sh` | Restart at a set time with 30/10/1-minute notices (earlier if the server empties). |
| `wait-empty.sh` | Runs a deploy only once nobody is connected (never kicks players). |
| `workers-maps-client.sh` | Example deploy of match-server proxy + worlds + client update together, with rollback. |
| `workers-proxy.sh` | Example deploy of a new ZNetwork.dll proxy to the match servers, with rollback. |
| `worlds-client.sh` | Example deploy of new map worlds to the match servers and the launcher update. |

**`tools/maps/`**

| File | What it is for |
|---|---|
| `anyprobe.py` | Horizontal render triangles near a point, grouped by material and height: floorprobe.py <out dir> <name> x y z radius |
| `around.py` | Collision and drawn upward surfaces around a point: for a grid of points within R cm, the highest collision surface under (y + 50) and the highest drawn upward surface, with the objects they come from. |
| `bigobjs.py` | The placed models of F.E.A.R. 3 worlds, largest first, and a top-down preview. |
| `collect_release.py` | Files of maps9 that differ from the live build (maps8), laid out as a client root (Game\...), plus keys.txt: their lowercase package keys (game/worlds/...). |
| `collect_release2.py` | Files of maps9 that differ from the live build (maps8), laid out as a client root (Game\...), plus keys.txt: their lowercase package keys (game/worlds/...). |
| `convert_all.sh` | converts the three F.E.A.R. 3 maps into $OUT and installs them into the test runtime |
| `doors.py` | Lists Lockdown's door objects: name, model, position (cm), and how each part's material converts. |
| `dspack.py` | F.E.A.R. 3 .dsPack ("mgf " archive) reader. |
| `floorprobe.py` | Horizontal render triangles near a point, grouped by material and height: floorprobe.py <out dir> <name> x y z radius |
| `gates.py` | Gate objects of a F.E.A.R. 3 level and how they convert. |
| `grabframe.py` | Local look at a level, captured from inside the game: starts the test copy on a world (+runworld, FEAR_LOCAL_FADEIN), hooks IDirect3DDevice9::Present and, at the given times, saves the back buffer... |
| `graph.py` | Parses a F.E.A.R. 3 material graph dump into nodes (index -> type, props) and edges; prints the Diffuse Albedo expression. |
| `instances.py` | Instances of models matching a word: object name, world bbox (cm) of each part. |
| `keyscan.py` | Keyframer key commands of a level: every printable string in a .wld that holds a 'msg ' command, with its offset. |
| `ladders.py` | Ladder objects of a F.E.A.R. 3 level: name, model, position (cm), model bounds (cm, world). |
| `lookat.py` | Frames from any spots of a converted map in the test runtime: every GameStartPoint of the runtime's <map>.wldsrvr is moved to (x, y, z) (cm, feet) facing (tx, tz), the frame is grabbed (grabframe.p... |
| `lsvcol.py` | LSV face brightness in the cells around a point (box from the bake dump): lsvcol.py <out dir> <name> <bake.pkl> x y z |
| `lsvorient.py` | Checks the orientation of baked light volumes. |
| `lsvsample.py` | LSV values (x scale) at each GameStartPoint of a converted map folder |
| `lzd.py` | F.E.A.R. 3 "Lzd" block decompressor (Despair engine), after the game's own code (F.E.A.R. 3 dev.exe: sub_45C1B0 block, sub_463040 Huffman table, sub_463200 long codes, sub_45BDF0 token loop). |
| `maskcov.py` | Opacity-mask materials of levels: coverage at threshold 0.5 (old) and > 0.02 (F.E.A.R. 3's clip at 0), two_sided flag. |
| `matsurvey.py` | Converted materials of a map folder (<out>/<name>.wldclnt + <out>/Game): average diffuse colour and the area each covers (from the render mesh), brightest and darkest first. |
| `matsurvey2.py` | Every material of the given levels: is its Diffuse Albedo a plain texture's RGBA? |
| `navexp.py` | nav generation experiments: python navexp.py <map> <cell> <radius> |
| `near.py` | Objects of a level whose model parts come within R cm of a point: name, model, material -> converted. |
| `nocoll.py` | Drawn upward-facing surfaces (render meshes) with no collision within 40 cm under/over them: model, material, m2, a point. |
| `nocoll2.py` | For objects whose model matches a word: upward render triangles (> 0.05 m2) with / without collision within 40 cm. |
| `objdump_safe.py` | Dumps every server object of a level (.wldsrvr) with its properties to text, skipping records the reader cannot parse. |
| `opacity.py` | Materials of the levels that feed the root's Opacity Mask: expression, and whether f3mat calls them clip. |
| `ports.py` | Lists portal / door markers of a level. |
| `regions.py` | Region boxes (RegionComponent kBox) of F.E.A.R. 3 worlds: name, template, position, rotation, L/W/H. |
| `runclient.py` | Local look at a level: starts the test copy's Engine.exe on a world (+runworld, launcher-style arguments, login pointed at a dead address), waits, then runs client console commands inside it (GameC... |
| `scn.py` | scenario object parser: scn.load(path) -> list of Obj(cls, name, pos, record, props{name:(type, text)}) |
| `scn_classes.py` | Counts the objects of a level dump (objs.txt from objdump_safe.py) by class. |
| `scn_cmds.py` | Without a regex: every distinct message sent to 'system' / 'player' / 'activator' (verb + count), and every message target that is not an object of the world. |
| `scn_show.py` | (-a: all props, default only non-empty strings + a few) |
| `settlecheck.py` | Dry run of prop settling (settle.py): what would move and how far. |
| `spawncheck.py` | Per start point: the collision surface right under it and above it, and render parts the converter's height filter drops. |
| `strdb_names_build.py` | Unpacks the live Loki.strdb packages (live/overlay/game/database_string/...), adds the weapon names (strdb_weapon_names.py) and writes the client root (client/Game/database_string/...). |
| `survey.py` | Parts of a level whose model/material/object name matches a word: model, material -> converted, count, a position. |
| `test_client_format_f3.py` | Tests the converted client file formats. |
| `tiling.py` | Materials whose Diffuse Albedo texture goes through a UV transform: the transform's constant inputs. |
| `topcoll.py` | Top-down preview of the placed collision of F.E.A.R. 3 worlds inside a box. |
| `topdown.py` | Top-down preview of the placed render meshes of F.E.A.R. 3 worlds inside a box, with player start points marked red. |
| `trace_client_rt.py` | Traces a test client run (files opened, errors). |
| `trace_start.py` | Offline client start trace: mutexes, message boxes, world file opens, exit. |
| `trigger_dims.py` | Trigger boxes (DIMS, 3 floats in the string blob) of the Run Away safe zones and other triggers. |
| `views.py` | Frames from several start points of a converted map in the test runtime: for each chosen start N the runtime's <map>.wldsrvr gets every GameStartPoint moved onto start N (position and yaw), the fra... |
| `zfight.py` | coplanar overlapping render triangles (z-fighting) in a converted map's .global.wldmsh + .wldclnt |

**`tools/panel/`**

| File | What it is for |
|---|---|
| `fear-panel.service` | systemd unit for the admin panel (HTTPS on 8443). |
| `fear_panel.py` | FEAR Online admin panel: a small HTTPS site on the server PC. |
| `install.sh` | Installs or updates the admin panel on the VPS. |

**`tools/panel/static/`**

| File | What it is for |
|---|---|
| `app.js` | Admin panel page logic (polling, actions, dialogs). |
| `index.html` | Admin panel page. |
| `style.css` | Admin panel styles (desktop and phone). |

**`tools/server/`**

| File | What it is for |
|---|---|
| `smoke-rt.sh` | Runs the Go smoke lobby and a LokiServer from the separate test runtime folder (so the game that is open is not touched), then prints the soul king lines of that server's own proxy log. |

