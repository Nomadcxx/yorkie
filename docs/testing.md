# Yorkie testing

## Offline gate

Run before any live mutation:

```sh
make verify   # tests (-p 2), build, vet
make race     # race detector, one package at a time
```

`internal/integration/pipeline_test.go` drives both slices through `cli.Run` against one fake network. The fakes are AudioBookBay with member login, abook.link (developer API), NZBIndex, qBittorrent v5, SABnzbd and Audiobookshelf. For each slice it checks that:

1. `latest` returns the entry and `details` gives a description and cover, marking the entry seen.
2. Discovery and details never thank the topic. The confirmed download thanks it exactly once (abook.link).
3. The backend receives the exact artifact (a Latin-1 NZB is converted to UTF-8 first), with category `AUDIOBOOK` or `audio`; SABnzbd also gets the archive password.
4. The remote ID (infohash or `nzo_id`) appears in `queue --json`. Pause and resume reach only that ID.
5. A completed job stays `pending` until Audiobookshelf confirms an exact book or playable track path, then becomes `available`.
6. No output contains credentials, cookies, the archive password, artifact URLs or storage paths.

## README tour

On Linux, install Python 3, Kitty, Xvfb, ImageMagick, the DejaVu fonts and
`webpmux` (from libwebp). Then run:

```sh
make build
python3 scripts/record-demo.py
```

The recorder runs Yorkie in an offscreen Kitty window. It uses a temporary
profile and a loopback server for the sample catalog, qBittorrent and
Audiobookshelf. It checks the terminal text at each step before writing
`docs/showcase.webp`. Pass a file path to save a preview elsewhere.

## Read-only live checks

```sh
make live    # YORKIE_LIVE=1, reads ./.env
```

Set `ABOOKLINK_URL` and `ABOOKLINK_API_KEY` (a "Look up and unlock" key) to include abook.link; older `ABOOKLINK_USERNAME`/`ABOOKLINK_PASSWORD` entries are ignored.

These checks browse all nine categories on both sources, open one entry's details per source and decode its cover. They then run the downloader and Audiobookshelf checks. They never thank, download or control a job. Backend failures are logged as `BLOCKED` without failing the test.

To check EasyNews, set `EASYNEWS_USERNAME` and `EASYNEWS_PASSWORD` in `.env`. For
NZBKing, set the `NZBKING_` pair and put `NZBKING` for `EASYNEWS` and `NZBKing`
for `EasyNews` in the command. The
test signs in, then fetches the NZB for a search code you type. It sends nothing
to a downloader and never prints the code.

```sh
go test -c -o /tmp/nzbsearch.test ./internal/nzbsearch
cd internal/nzbsearch && YORKIE_LIVE=1 YORKIE_LIVE_EASYNEWS=1 /tmp/nzbsearch.test -test.run TestLiveEasyNews -test.v
```

## TUI smoke test (tmux, read-only)

```sh
make build
scripts/tui-smoke.sh            # 80x24, 120x30, 200x50, 80x24 NO_COLOR
scripts/tui-smoke.sh 120x30     # one size; append :nocolor for NO_COLOR
```

The script drives `bin/yorkie --env-file .env` (override with `YORKIE_ENV_FILE`) in its own tmux server (`-L`, own config, `remain-on-exit`) and checks every navigation path below. It refuses to send `y`, so it never confirms a download, a thanks or a pause/resume. Captures (plain, SGR, joined) go to `$YORKIE_SMOKE_OUT` or a new temporary directory, never into the repository.

Every frame is checked for: exactly H lines, no joined line wider than W, the tab bar on line 1, no configured secret (any `*PASSWORD*`, `*API_KEY*`, `*TOKEN*`, `*SECRET*` or `*COOKIE*` value from `.env`) on screen, and no SGR under `NO_COLOR`.

| # | Keys | Checked |
| --- | --- | --- |
| 1 | start | `F1 Home` active; nine category checkboxes; source health with display names; hint line |
| 2 | `Tab` `Tab` `Space` `Enter` | `Latest History · searching…` then `· N entries` in the list panel's border; Results tab active; no source unavailable |
| 3 | `↓`×(rows+2), `↑` | the first row sits under the column header (and any source warning); cursor pinned to the panel's last row while scrolling; `↑` inside the view moves without scrolling |
| 4 | `g`, `PgDn`, `PgUp`, `G` | first row, +10, back, last row (an abook.link row) |
| 11 | `d` `Esc` on abook.link; `d` `n` on AudioBookBay | prompt names `SABnzbd (audio)` with the thanks warning, or qBittorrent with its configured category. Both prompts show `y download` and are cancelled. |
| 16 | `d` then `F3`, then `F2` | the prompt is cancelled and the screen switches |
| 5 | `Enter` | details load; wide: right pane, narrow: own screen; the `•` marker clears |
| 6 | `j`×50, `k` | the description clamps; one `k` scrolls back at once |
| 16 | `F1`, `F2` from details | screens switch |
| 7 | `Esc`, `Esc` | details → list → Home |
| 8 | `/` `dune` `Backspace` `Enter` | echo, edit, `Search "dun"` |
| 9 | `/` `x` `Esc` | the search box above the panels closes, no search |
| 10 | `/` `q` `d` `1` | typed into the box; no quit, no prompt |
| 18 | `↓↓` `r` | refresh keeps the selected entry |
| 17 | resize to 90, then 140 (wide runs) | narrow then wide layout; selection kept |
| 12–14 | `F3`, `b`×3, `s`×4, `u` on done, `p` on failed | summary, filters cycle with display names, controls refused with a toast |
| 18 | `r` on Downloads | refresh |
| 7 | `Esc` on Downloads, `F4`, `Esc` on Sources | Home each time; Sources lists every service |
| 15b | `F5`, `→`, `←`, `Esc` | Settings: the section list and form sit side by side from 64 columns; `→` moves to the form, `←` back to the list; secrets read `set · N chars`, never plain text; `Esc` returns to Home. Nothing is saved: the script sends no `Ctrl+S` |
| L5 | `Tab` on Home; `F2` `Tab`, `Shift+Tab`; `F3` `Tab`, `Shift+Tab` | Home focus moves; the details then the list panel take the focused border; Sources, Downloads |
| 19 | `q` and `Ctrl+C` from Home, Results, Details, Downloads, Sources, Settings (80x24 run) | exit status 0 and the alternate screen is left |


## Controlled live submissions

These need you to pick the entry. Never run them unattended.

Run `yorkie doctor` first and check that every service you use is ok.

1. AudioBookBay → qBittorrent: in the TUI, open an entry, press `d`, then `y`. In qBittorrent, check that the torrent has your configured category. Watch progress on F3, press `p`/`y` then `u`/`y` on that row, and wait for **In library**.
2. abook.link → SABnzbd: the same flow. The prompt warns that it thanks the topic. Check that the SABnzbd job has your configured category and the `nzo_id` shown on F3. Pause and resume it, then wait for **In library**.
3. Indexer → SABnzbd: search, pick an altHUB, NZBgeek, DOGnzb or other indexer entry, and follow step 2 without the thanks.

Keep records of entry IDs and outcomes out of the repository. Never record artifact URLs, credentials, cookies or API keys.
