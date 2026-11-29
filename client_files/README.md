# Client files

Files the stock Steam client reads that the original game never shipped.
Copy the `CSV` folder into `FEAR Online/FEAR_Online/` (next to `Engine.exe`).

- `CSV/Challenges.csv`: the challenge table the profile's challenge tab lists.
  The client loads `./CSV/Challenges.csv` as plain text (it is not one of the
  archived `[a-r]3.Arch01` tables). The server embeds the same file
  (`server/internal/catalog/data/Challenges.csv`) and counts progress itself,
  so keep the two copies identical.
