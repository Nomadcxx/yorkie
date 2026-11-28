<p align="center"><img src="docs/yorkie.svg" alt="Yorkie" width="640"></p>

Audiobook search and download tracking for the terminal, written in Go with the Bubble Tea framework.

## Quick Links

- [Configuration reference](docs/configuration.md): every table, key, type and default
- [Testing](docs/testing.md): unit, smoke and opt-in live tests
- [Releases](https://github.com/Nomadcxx/yorkie/releases)

## About

Yorkie searches AudioBookBay, abook.link and the Newznab indexers you add,
all from one screen. Pick a book, confirm, and Yorkie hands it to qBittorrent
or SABnzbd. It then follows the download through the queue until
Audiobookshelf lists a playable book.

You get a TUI for browsing and a CLI for scripts, and both read the same
config and history. Yorkie downloads nothing on its own: each submission
waits for your `y`. It remembers what you have opened and downloaded, fills
missing covers and narrators from Audible, Google Books and Open Library, and
draws covers inline in Kitty and Ghostty.

## Installation

### Quick Install

```sh
curl -fsSL https://raw.githubusercontent.com/Nomadcxx/yorkie/main/install.sh | bash
```

The script picks the release archive for your system (Linux or macOS, amd64
or arm64), checks its SHA-256 checksum and installs `yorkie` into
`~/.local/bin`. It needs a terminal, refuses to run as root and never calls
sudo. The installer lets you pick another folder, creates Yorkie's data
folders and converts an old `.env` when no `config.toml` exists yet. It then
prints a PATH line for your shell config and leaves your shell files alone.

### Build from Source

```sh
git clone https://github.com/Nomadcxx/yorkie.git
cd yorkie
go run ./cmd/installer
```

You need Go 1.26.10 or newer. Inside a checkout, `make install` builds and installs to
`~/.local/bin`. `yorkie --version` prints the version. The installer's
Uninstall removes the binary and asks before it touches your configuration,
database or cover cache.

## First run

```sh
yorkie setup
```

Setup opens the Settings form. Fill in the two scraped sources, your
indexers, one or both download clients and your Audiobookshelf library. Move
with `↑` `↓`, open a section with `Enter`, and switch between the section
list and the form with `Tab`. Press `t` to test a service and `Ctrl+S` to
save. Secrets show as `set · N chars`, never as text. A save writes
`~/.config/yorkie/config.toml`. The same form lives behind `F5` in the TUI,
and Yorkie opens it for you when it starts with no configuration.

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

Settings → Keys rebinds the action keys (`/`, `d`, `o`, `c`, `r`, `p`, `u`,
`b`, `s`, `q`). Navigation keys stay fixed: arrows, `j`/`k`, `g`/`G`, Tab,
Enter, Esc and the F-keys.

`•` marks new entries and `✓` marks downloaded ones. At 100 columns and
wider, results and details sit side by side in bordered panels, with the
focused panel bright and the other muted. Narrower terminals open details on
their own screen. Colours use 256-palette values or hex, so they look the
same whatever palette your terminal theme sets. Settings → Theme changes them.

Covers render inline with Kitty graphics in Ghostty and Kitty, outside tmux.
Elsewhere, and under `NO_COLOR`, details show the cover URL and `c` opens it.
When an entry lacks a cover, author, narrator or description, Yorkie looks
the book up on Audible, then Google Books, then Open Library. It fills only
the missing fields, and only when each word of the matched title appears in
the entry. The lookup sends the cleaned-up title to those services.

## AudioBookBay mirrors

AudioBookBay mirrors appear and die. When yours stops answering, press
`F5`, open Sources and put the new address in **AudioBookBay mirror**. A
domain and a bare IP address both work:

```toml
[sources.audiobookbay]
url = "http://203.0.113.7"
```

Yorkie rewrites saved results to the new address on the next start or save,
along with any covers the old mirror hosted. Mirror pages that link back to
an older address still work, because Yorkie fetches each book and torrent
from the mirror you set.

## Editing indexers

Press `F5` and open Indexers. `a` adds an indexer, `Enter` edits one, `x`
removes one after a confirmation, `t` tests one, `i` imports, and `Ctrl+S`
saves. When a test fails, Yorkie suggests up to three audio categories to try.

`i` pulls indexers from a Prowlarr, Sonarr or Radarr server. Give its URL and
API key; Yorkie displays only the key's length. Prowlarr lists its enabled
Usenet indexers in the audiobook category, and their feeds run through
Prowlarr's own URL and key, so you skip collecting per-site keys. Sonarr and
Radarr supply their Newznab indexers. Where the server masks a key, the row
reads "enter this" and you type it in. From Sonarr or Radarr you can also
import the qBittorrent or SABnzbd client, address and login included.
Categories and path settings stay Yorkie's, so an import leaves your download
folders as they were.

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

Your history files every result under the indexer's `name`, so Settings locks
that field once you save. Remove an indexer and Yorkie stops searching it,
while its past results stay in your history.

## Configuration

One TOML file holds sources, indexers, downloaders, the library, cover mode,
theme colours and key bindings. Yorkie keeps it in
`$XDG_CONFIG_HOME/yorkie/config.toml` (or `~/.config/yorkie`), the database
under `$XDG_DATA_HOME/yorkie` and covers under `$XDG_CACHE_HOME/yorkie`, on
Linux and macOS alike. The file has mode 600, and each save keeps the
previous version at `config.toml.bak`. Process environment variables override
the file. Yorkie converts an old `.env` on first run, during install, or when
you run `yorkie --env-file OLD.env migrate-env`.
[docs/configuration.md](docs/configuration.md) lists every key.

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
`queue --json` reports each backend's error under `backend_errors`. Treat a
backend listed there as stale: its jobs are the last ones Yorkie saw, at
`backend_observed_at`, and they survive restarts.

## Safety rules

- Downloading a locked abook.link entry thanks its topic on your account.
  Yorkie thanks a topic only as part of a download you confirmed, and never
  twice.
- When Yorkie cannot tell whether a submission landed, it keeps the entry
  reserved and `yorkie doctor` lists it. Check the downloader, then clear it
  with `yorkie release --yes SOURCE:ID`. Yorkie never retries a submission on
  its own.
- Yorkie hands archive passwords to SABnzbd and never stores or prints them.
- Live tests run only when you opt in. See [docs/testing.md](docs/testing.md).

## Your responsibility

Yorkie automates what you could do by hand in a browser and in your own
download clients. You answer for following the terms of the sites, indexers
and services you configure, and the law where you live.

## Licence

Yorkie is free software under the GNU General Public License version 3. See
[LICENSE](LICENSE).

---

<a href="https://github.com/Nomadcxx"><img src="https://raw.githubusercontent.com/Nomadcxx/Nomadcxx/main/assets/rama-mark.svg" height="22" alt="RAMA"></a> · terminal-native tooling for the Linux desktop.
