# GameServer.dll (patched) — PvE AI and team fix

Install to `FEAR_Online/Game/GameServer.dll` on every PC that may host a match
(the room leader's PC runs the match server). Keep the original as a backup.

| | SHA-256 |
|---|---|
| original (2014-12-09 Steam build) | `70ee30f923766db7c031fa6b9d3cb82c6715c8c4714a2aee3aa8a37c57015b7d` |
| patched (both fixes) | `7e70cea1f15428ad50f2310ccf21c75466f8817b0761c55934f16f7780e1bd42` |

## Why

The client always starts its listen server in the `SinglePlayer` game mode
(`MissionMgr::SetNewLevel` passes no mode name), so `CServerMissionMgr` never
creates the two teams (it only does so when the starting mode has `UseTeams`).
The mode then switches to the room's mode (`PVEtest`, `UseTeams` on), but no
player can join a team, so `GetTeam()` returns -1 and respawn gives the player
alignment 255 (invalid). PvE enemies are `Team1`, which only HATEs `Team0`, so
they never attack.

## Patch 1: always create the two teams (2 bytes)

`CServerMissionMgr` init only adds the teams when the *starting* mode uses
teams, and the client always starts in `SinglePlayer`. Without teams every
player is teamless; in team modes the damage filter then treats every pair of
players as teammates, so with friendly fire off **PvP players cannot damage
each other**, and PvE players get an invalid alignment.

| VA | file offset | was | now |
|---|---|---|---|
| 0x101DE6C0 | 0x1DE6C0 | `75 22` (jnz skip) | `90 90` (nop nop) |

Team-count logic elsewhere is gated on the mode's `UseTeams`, so modes without
teams (Ghost) are unaffected.

## Patch 2: teamless players fall back to Team0 (2 x 5 bytes)

A teamless player gets alignment 6 (`Team0` in `Loki.gamedb`
`Character/Alignments`) instead of 255:

| VA | file offset | was | now | function |
|---|---|---|---|---|
| 0x10176AD1 | 0x176AD1 | `B8 FF 00 00 00` (mov eax,0FFh) | `B8 06 00 00 00` (mov eax,6) | respawn |
| 0x1016CAD2 | 0x16CAD2 | `B8 FF 00 00 00` | `B8 06 00 00 00` | death handling |

Players who are on a real team are unaffected.
