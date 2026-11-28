<p align="center"><img src="docs/yorkie.svg" alt="Yorkie" width="640"></p>

# Yorkie

Yorkie is a Go TUI and CLI for finding audiobooks on AudioBookBay, abook.link
and the Newznab indexers you add, and sending them to qBittorrent or SABnzbd.
It then tracks each download until Audiobookshelf lists it as a playable book.
Nothing downloads on its own: every submission needs your explicit
confirmation.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/Nomadcxx/yorkie/main/install.sh | bash
```

The script needs a terminal and refuses to run as root. It picks the release
archive for your system (Linux or macOS, amd64 or arm64), checks its SHA-256
checksum, installs `yorkie` into `~/.local/bin` (the installer lets you change
the folder) and never uses sudo. The installer then creates Yorkie's folders,
converts an old `.env` in your configuration folder when no `config.toml`
exists yet, and prints a PATH line you can add to your shell's own config; it
does not edit your shell files for you. To install from a clone instead:

```sh
git clone https://github.com/Nomadcxx/yorkie.git && cd yorkie && go run ./cmd/installer
```

If you are working in a checkout, `make install` builds and installs to
`~/.local/bin`. `yorkie --version` prints the version, and the installer's
Uninstall removes the binary and asks before touching your configuration,
database or cover cache.

## First run

```sh
yorkie setup
```

This opens the Settings form: the two scraped sources, your indexers, one or
both download clients, and your Audiobookshelf library. Use `↑` `↓` to move,
`Enter` to open a section, `Tab` to switch between the section list and the
form, `t` to test a service, and `Ctrl+S` to save. Secrets show as
`set · N chars`, never in plain text. Saving writes
`~/.config/yorkie/config.toml`. The same form is always waiting inside the
TUI behind `F5`; starting Yorkie with no configuration opens it for you.

## Using the TUI

| Key | Action |
| --- | --- |
| F1–F5 | Home, Results, Downloads, Sources, Settings |
| Tab / Shift+Tab | Move focus on Home and between the Results panels; cycle Downloads and Sources |
| Space (Home) | Tick the focused category for Browse |
| `/` | Search every configured source |
| ↑ ↓ / `j` `k`, PgUp PgDn | Move, or scroll the description in details |
| Enter | Search or browse on Home; open details (fetched once, marks the entry seen) |
| `d` then `y` | Download the selected entry |
| `o` / `c` | Open the source page / the cover in the default browser |
| `r` | Refresh results or the queue |
| `p` / `u` then `y` | Pause / resume the selected download |
| `b` / `s` | Filter downloads by backend / state |
| Esc, `q`, Ctrl+C | Back, quit |

The action keys (`/`, `d`, `o`, `c`, `r`, `p`, `u`, `b`, `s`, `q`) can be
rebound in Settings → Keys; navigation (arrows, `j`/`k`, `g`/`G`, Tab, Enter,
Esc, the F-keys) is fixed.

`•` marks new entries and `✓` downloaded ones. Results and details sit side
by side in bordered panels at 100 columns and wider, the focused panel bright
and the other muted; below that, details open on their own screen. Colours are
256-palette values or hex, so they read the same whatever palette your
terminal theme sets, and you can change them all in Settings → Theme.

Covers render inline with Kitty graphics in Ghostty and Kitty, outside tmux.
Elsewhere, and under `NO_COLOR`, the details show the cover URL instead, and
`c` opens it. Opening an entry that lacks a cover, author, narrator or
description looks the book up on Audible, then Google Books, then Open
Library. Only the missing fields are filled, and only when every word of the
matched title appears in the entry. The lookup sends the cleaned-up title to
those services.

## Editing indexers

Press `F5` and open Indexers. `a` adds an indexer, `Enter` edits one, `x`
removes one (with a confirmation), `t` tests one, `i` imports, and `Ctrl+S`
saves. A failing test lists up to three audio categories to try instead.

`i` pulls from a Prowlarr, Sonarr or Radarr server: give its URL and API key
(only its length is ever displayed). Prowlarr lists its enabled Usenet
indexers in the audiobook category, and their feeds come through Prowlarr's
own URL and key, so you do not collect per-site keys. Sonarr and Radarr
supply their Newznab indexers; where the server masks a key, the row reads
"enter this" and you type it in. From Sonarr or Radarr you can also import
the qBittorrent or SABnzbd client itself — its address and login. Categories
and path settings stay Yorkie's, so importing never changes where downloads
land.

You can also edit `config.toml` by hand:

```toml
[[indexers]]
name = "nzbgeek"        # the id stored with each result; cannot change later
label = "NZBgeek"       # shown in the list
url = "https://api.nzbgeek.info"
api_key = "abc123"
categories = [3030]     # Newznab audiobook category
colour = 211            # optional: 0–255 or "#rrggbb"
```

The `name` cannot change later because your history stores every result under
it; Settings locks the field once the file is saved. Removing an indexer
keeps its past results in history, and Yorkie simply stops searching it.

## Configuration

Everything lives in one TOML file: sources, indexers, downloaders, the
library, cover mode, theme colours and key bindings. Yorkie keeps it in
`$XDG_CONFIG_HOME/yorkie/config.toml` (falling back to `~/.config/yorkie`),
its database under `$XDG_DATA_HOME/yorkie` and covers under
`$XDG_CACHE_HOME/yorkie` — the same layout on Linux and macOS. The file is
private (mode 600) and every save keeps the previous version at
`config.toml.bak`. Process environment variables override the file, and old
`.env` files are converted on first run, by the installer, or with
`yorkie --env-file OLD.env migrate-env`. See [docs/configuration.md](docs/configuration.md)
for every table, key, type and default.

## CLI

```text
yorkie setup
yorkie search [--json] QUERY
yorkie latest [--json] CATEGORY
yorkie details [--json] SOURCE:ID
yorkie download --yes [--json] SOURCE:ID
yorkie release --yes SOURCE:ID
yorkie queue [--json] [--watch]
yorkie pause|resume [--json] BACKEND:ID
yorkie doctor [--json]
yorkie --env-file PATH migrate-env
```

Exit status is 0 on success, 1 on failure and 2 for usage errors.
`queue --json` reports each backend's error under `backend_errors`. A backend
listed there is stale: its jobs are the last ones seen, at
`backend_observed_at`, and they survive restarts.

## Safety rules

- Downloading an abook.link entry thanks its topic on your account if it is
  still locked. Yorkie thanks a topic only as part of a confirmed download,
  and never twice.
- A submission whose outcome is uncertain stays reserved. `yorkie doctor`
  lists it. Check the downloader, then clear it with
  `yorkie release --yes SOURCE:ID`. Yorkie never retries a submission
  automatically.
- Archive passwords go straight to SABnzbd and are never stored or printed.
- Live tests are opt-in. See `docs/testing.md`.

## Your responsibility

Yorkie only automates what you could do by hand in a browser and in your own
download clients. You are responsible for following the terms of the sites,
indexers and services you configure, and the law where you live.

## Licence

Yorkie is free software under the GNU General Public License version 3; see
[LICENSE](LICENSE).
