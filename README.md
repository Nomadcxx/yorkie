<p align="center"><img src="docs/yorkie.svg" alt="Yorkie" width="640"></p>

# Yorkie

A Go TUI and CLI for finding audiobooks on AudioBookBay, abook.link and Newznab indexers, and sending them to qBittorrent or SABnzbd. Yorkie then tracks each download until Audiobookshelf lists it as a playable book.

Nothing downloads on its own: every submission needs explicit confirmation.

## Build and install

```sh
make build     # bin/yorkie
make test      # unit, fake-server and end-to-end tests (no network)
make verify    # test + build + vet
make race      # race detector, one package at a time
make install   # ~/.local/bin/yorkie
make run       # TUI with the development ./.env
make live      # opt-in read-only checks against the real services
```

## Configuration

Yorkie reads `$XDG_CONFIG_HOME/yorkie/.env`, or the file given with `--env-file PATH` before the command. Process environment variables override the file. Lines are literal `KEY=value` with full-line `#` comments, so `#` and `$` inside credentials are safe.

| Service | Variables |
| --- | --- |
| abook.link | `ABOOKLINK_URL`, `ABOOKLINK_USERNAME`, `ABOOKLINK_PASSWORD` |
| AudioBookBay | `AUDIOBOOKBAY_URL`, `AUDIOBOOKBAY_USERNAME`, `AUDIOBOOKBAY_PASSWORD` (login is needed only to fetch torrents) |
| altHUB | `ALTHUB_URL` (API host, e.g. `https://api.althub.co.za`), `ALTHUB_API_KEY` |
| NZBgeek | `NZBGEEK_URL` (e.g. `https://api.nzbgeek.info`), `NZBGEEK_API_KEY` |
| DOGnzb | `DOGNZB_URL` (e.g. `https://api.dognzb.cr`), `DOGNZB_API_KEY` |
| qBittorrent | `QBITTORRENT_URL`, optional `QBITTORRENT_USERNAME`, `QBITTORRENT_PASSWORD`, `QBITTORRENT_CATEGORY` (default `AUDIOBOOK`) |
| SABnzbd | `SABNZBD_URL`, `SABNZBD_API_KEY`, optional proxy `SABNZBD_USERNAME`, `SABNZBD_PASSWORD`, `SABNZBD_CATEGORY` (default `audio`) |
| Audiobookshelf | `AUDIOBOOKSHELF_URL`, `AUDIOBOOKSHELF_API_KEY`, optional `AUDIOBOOKSHELF_LIBRARY_ID` |
| Path translation | `QBITTORRENT_PATH_ROOT` / `SABNZBD_PATH_ROOT` with `AUDIOBOOKSHELF_PATH_ROOT`, when the services mount the library at different paths |
| Covers | `YORKIE_COVER_PROTOCOL=auto\|kitty\|none` |

altHUB, NZBgeek and DOGnzb are searched in their audiobook category (Newznab `3030`). They have no Yorkie categories, so they join searches but not category browsing. Their NZBs go to SABnzbd. Dotted release names are shown with spaces.

Opening an entry that lacks a cover, author, narrator or description looks the book up on Audible, then Google Books, then Open Library. Only the missing fields are filled, and only when every word of the matched title appears in the entry. The lookup sends the cleaned-up title to those services.

`yorkie --env-file OLD.env migrate-env` converts the legacy unprefixed file. It keeps a private backup of the original.

The database lives at `$XDG_DATA_HOME/yorkie/yorkie.db` and the cover cache under `$XDG_CACHE_HOME/yorkie/covers`. Neither stores credentials, cookies or artifact URLs.

## TUI

| Key | Action |
| --- | --- |
| F1–F4 | Home, Results, Downloads, Sources |
| Tab / Shift+Tab | Move focus on Home and between the Results panels; cycle Downloads and Sources |
| Space (Home) | Tick the focused category for Browse |
| `/` | Search both sources |
| ↑ ↓ / `j` `k`, PgUp PgDn | Move, or scroll the description in details |
| Enter | Search or browse on Home; open details (fetched once, marks the entry seen) |
| `d` then `y` | Download the selected entry |
| `o` / `c` | Open the source page / the cover in the default browser |
| `r` | Refresh results or the queue |
| `p` / `u` then `y` | Pause / resume the selected download |
| `b` / `s` | Filter downloads by backend / state |
| Esc, `q`, Ctrl+C | Back, quit |

`•` marks new entries and `✓` downloaded ones. Results and details sit side by side in bordered panels at 100 columns and wider: the list in teal, details in violet, with the focused panel bright and the other muted. Colours are fixed 256-cube values, so they read the same whatever palette the terminal theme sets. Below that, details open on their own screen.

Covers render inline with Kitty graphics (Unicode placeholders) in Ghostty and Kitty, outside tmux. Elsewhere, and under `NO_COLOR`, the details show the cover URL instead, and `c` opens it.

## CLI

```text
yorkie search [--json] QUERY
yorkie latest [--json] CATEGORY
yorkie details [--json] SOURCE:ID
yorkie download --yes [--json] SOURCE:ID
yorkie release --yes SOURCE:ID
yorkie queue [--json] [--watch]
yorkie pause|resume [--json] BACKEND:ID
yorkie doctor [--json]
```

Exit status is 0 on success, 1 on failure and 2 for usage errors. `queue --json` reports each backend's error under `backend_errors`. A backend listed there is stale: its jobs are the last ones seen, at `backend_observed_at`, and they survive restarts.

## Safety rules

- Downloading an abook.link entry thanks its topic on your account if it is still locked. Yorkie thanks a topic only as part of a confirmed download, and never twice.
- A submission whose outcome is uncertain stays reserved. `yorkie doctor` lists it. Check the downloader, then clear it with `yorkie release --yes SOURCE:ID`. Yorkie never retries a submission automatically.
- Archive passwords go straight to SABnzbd and are never stored or printed.
- Live tests are opt-in. See `docs/testing.md`.
