# Yorkie configuration

Yorkie keeps its whole configuration in one TOML file, `config.toml`, in its
configuration directory. You can edit the file by hand or use the Settings
screen in Yorkie (`F5`, or `yorkie setup` before you have any configuration).
Yorkie rewrites the file when you save from the app: its own comments stay,
your comments are not kept. Saving validates first: a bad value is refused, the
cursor goes to the field that needs work, and the old file is left in place.

## File locations

Linux, macOS and Windows use the same XDG layout; Yorkie deliberately does
not use `~/Library` or `%AppData%`. On Windows `~` is your user folder
(`%USERPROFILE%`). An absolute `XDG_*` variable wins over the fallback.

| Purpose | Path | Fallback |
| --- | --- | --- |
| Configuration | `$XDG_CONFIG_HOME/yorkie/config.toml` | `~/.config/yorkie/config.toml` |
| Database | `$XDG_DATA_HOME/yorkie/yorkie.db` | `~/.local/share/yorkie/yorkie.db` |
| Cover cache | `$XDG_CACHE_HOME/yorkie/covers/` | `~/.cache/yorkie/covers/` |

The database holds history and the downloaded and seen marks. It stores no
credentials, cookies or artifact URLs. The cache directory also holds
`install.log`. Yorkie creates the database with mode `0600` and protects
existing database and SQLite journal files when it opens them.

`config.toml` is written with mode `0600` in a `0700` directory, atomically
via a temporary file. Each save keeps the previous version at
`config.toml.bak`.

Two flags point Yorkie at other files. They go before the command and are
mutually exclusive:

```sh
yorkie --config PATH …      # use another config.toml (written by saves)
yorkie --env-file PATH …    # run from a legacy .env file (the file is never written)
```

## Sources

`[sources.abooklink]` and `[sources.audiobookbay]` hold the two built-in
sources. Searches use whichever sources you configure.

### abook.link (`[sources.abooklink]`)

Yorkie talks to the abook.link developer API using a "Look up and unlock"
API key from your forum Security page. Without an API key, abook.link stays
inactive and the rest of Yorkie runs normally. Older `username` and
`password` keys under `[sources.abooklink]` are accepted when loading an
existing file, ignored, and dropped on the next save.

| Key | Type | Default | Example | Notes |
| --- | --- | --- | --- | --- |
| `url` | string | empty | `https://abook.link` | absolute http(s) URL; any path such as `/book/` is ignored |
| `api_key` | string | empty | `abook_…` | "Look up and unlock" developer key from your forum Security page; must start with `abook_` |

Unlocking a release gives Yorkie a search code. It looks the code up on
NZBKing, NZBIndex, EasyNews and Binsearch, in that order, and sends the first
NZB that matches to SABnzbd. NZBKing and EasyNews are skipped without a login.

### NZBKing (`[sources.nzbking]`)

NZBKing reaches back for years and is free, but it gives out NZBs only when you
are signed in. Make an account at [nzbking.com](https://www.nzbking.com) and
enter it here. The site has no password recovery.

| Key | Type | Default | Example | Notes |
| --- | --- | --- | --- | --- |
| `username` | string | empty | `you` | set together with `password` |
| `password` | string | empty | `your-password` | sent only to `www.nzbking.com` |

### EasyNews (`[sources.easynews]`)

An EasyNews account finds abook.link releases that the free indexes miss. It is not a separate search source. Yorkie asks it only for the NZB,
so SABnzbd's own Usenet provider must still hold the posts.

| Key | Type | Default | Example | Notes |
| --- | --- | --- | --- | --- |
| `username` | string | empty | `you` | set together with `password` |
| `password` | string | empty | `your-password` | sent only to `members.easynews.com` |

### AudioBookBay (`[sources.audiobookbay]`)

| Key | Type | Default | Example | Notes |
| --- | --- | --- | --- | --- |
| `url` | string | empty | `https://audiobookbay.lu` | absolute http(s) URL; the source stays inactive until it is set |
| `username` | string | empty | `you` | set together with `password` |
| `password` | string | empty | `your-password` | needed only to fetch torrents |

AudioBookBay moves between mirrors. When one dies, put the new address in
`[sources.audiobookbay] url`, or in Settings → Sources, **Mirror** under AudioBookBay.
A domain (`https://audiobookbay.lu`) and a bare IP address
(`http://203.0.113.7`) both work. On the next start or save, Yorkie points
saved results, and the covers the old mirror hosted, at the new address. Pages
that still link to the old address work too: Yorkie reads every book and
torrent from the mirror you configured.

## Indexers

Each Newznab indexer is an `[[indexers]]` block. Add them in Settings →
Indexers (`a` for a new one, `i` to import from Prowlarr, Sonarr or Radarr)
or by hand:

```toml
[[indexers]]
name = "nzbgeek"        # lower-case id stored with each result; cannot change later
label = "NZBgeek"       # shown in the list
url = "https://api.nzbgeek.info"
api_key = "abc123"
categories = [3030]     # Newznab audiobook category
colour = 211            # optional: 0–255 or "#rrggbb"
```

| Key | Type | Default | Notes |
| --- | --- | --- | --- |
| `name` | string | — | the id stored with every result, so history keeps working. Lower-case letters, digits and dashes, at most 32 characters, unique, and it cannot change later — Settings locks it once the file is saved. `audiobookbay`, `abooklink`, `nzbking` and `easynews` are reserved |
| `label` | string | the `name` | display name in the Sources list |
| `url` | string | — | feed base URL, absolute http(s), no credentials, query or fragment |
| `api_key` | string | — | set together with `url`; sent as an `apikey` query parameter |
| `categories` | list of integers | `[3030]` | the Newznab categories to search |
| `colour` | integer or string | auto | `0`–`255` or `"#rrggbb"`; left empty, the indexer takes the next palette colour no other source uses |

Indexers are search-only. Their results are NZBs, so they download via
SABnzbd.

## Downloaders

`[downloaders.qbittorrent]` for torrents, `[downloaders.sabnzbd]` for NZBs.
A downloader you do not configure makes its submission type unavailable.

| Key | Type | Default | Notes |
| --- | --- | --- | --- |
| `url` | string | — | server URL, e.g. `http://localhost:8080` |
| `username` | string | empty | with `password`, if the server needs a login; for SABnzbd only for a proxy in front of it |
| `password` | string | empty | set together with `username` |
| `category` | string | `AUDIOBOOK` / `audio` | qBittorrent / SABnzbd category to file downloads under |
| `api_key` | string | — | SABnzbd only; set together with `url` |
| `path_root` | string | empty | absolute path on the server where the downloader writes files |

`path_root` is used only for path translation: when the downloader and
Audiobookshelf mount the same library at different paths, set it together
with `library.audiobookshelf.path_root` so Yorkie can rewrite paths.

## Library

`[library.audiobookshelf]` is how Yorkie knows a download finished.

| Key | Type | Default | Notes |
| --- | --- | --- | --- |
| `url` | string | — | set together with `api_key` |
| `api_key` | string | — | an Audiobookshelf API key |
| `library_id` | string | empty | check only this library; left empty, Yorkie uses the single book library it finds, and asks you to set this if there are several |
| `path_root` | string | empty | absolute path of the library on the server, for path translation |

## Display

| Key | Type | Default | Notes |
| --- | --- | --- | --- |
| `covers` | string | `auto` | `auto` renders Kitty graphics where they work (Ghostty, Kitty, outside tmux), `kitty` forces them, `none` shows the cover URL instead |

## Theme

Colours are integers into the 256-colour palette (`0`–`255`) or hex strings
(`"#rrggbb"`). The defaults are the built-in palette, so an empty `[theme]`
section looks like every earlier version.

| Key | Type | Default | Used for |
| --- | --- | --- | --- |
| `list` | two colours | `[80, 66]` | results list, focused then unfocused panel |
| `details` | two colours | `[141, 97]` | details panel, focused then unfocused |
| `accent` | colour | `80` | selection and headings |
| `header` | colour | `73` | the top line |
| `label` | colour | `140` | field labels |
| `title` | colour | `183` | entry titles |
| `good` | colour | `114` | ok states |
| `warn` | colour | `179` | waiting states |
| `bad` | colour | `203` | errors |

`[theme.sources]` gives each source its own list colour, one line per source
name. An indexer takes its own `colour` key first; without one it takes its
`[theme.sources]` entry, and without either the next palette colour no other
source uses. `audiobookbay` and `abooklink` have no `colour` key: they take
their `[theme.sources]` entry, else the built-in `audiobookbay = 215` and
`abooklink = 111`. The shipped defaults also carry `althub = 185`,
`nzbgeek = 211` and `dognzb = 149` entries. Source colours live in
`config.toml` only — the Settings screen has no source-colour fields.

## Keys

`[keys]` rebinds the TUI actions. A key is written the way Bubble Tea names
it: a plain character (`"d"`), or with a modifier (`"ctrl+s"`, `"shift+tab"`,
`"f5"`).

| Key | Action | Default |
| --- | --- | --- |
| `search` | open the search box | `/` |
| `download` | download the selected entry | `d` |
| `open_source` | open the source page | `o` |
| `open_cover` | open the cover | `c` |
| `refresh` | refresh results or queue | `r` |
| `pause` | pause the selected download | `p` |
| `resume` | resume the selected download | `u` |
| `filter_backend` | filter by backend | `b` |
| `filter_state` | filter by state | `s` |
| `quit` | quit | `q` |

Values must be non-empty, unique, and not one of the fixed keys: `up`,
`down`, `left`, `right`, `j`, `k`, `g`, `G`, `enter`, `esc`, `tab`,
`shift+tab`, `f1`–`f5`, `ctrl+c`, `ctrl+u`, `space`, `backspace`, `pgup`,
`pgdown`, `home`, `end`, `y`, `n`. Those navigation keys are never
rebindable. `open_cover` with a single lower-case letter also gets its
upper-case as an alias; no other action may claim that letter. Rebind in
Settings → Keys (`Enter` on a row, type the new key).

## Environment overrides

The variables below — and only those — can also come from the process
environment, where they win over the file. Everything else is read from
`config.toml` alone.

| Variables | Overrides |
| --- | --- |
| `ABOOKLINK_URL`, `ABOOKLINK_API_KEY` | `[sources.abooklink]` |
| `NZBKING_USERNAME`, `NZBKING_PASSWORD` | `[sources.nzbking]` |
| `EASYNEWS_USERNAME`, `EASYNEWS_PASSWORD` | `[sources.easynews]` |
| `AUDIOBOOKBAY_URL`, `AUDIOBOOKBAY_USERNAME`, `AUDIOBOOKBAY_PASSWORD` | `[sources.audiobookbay]` |
| `QBITTORRENT_URL`, `QBITTORRENT_USERNAME`, `QBITTORRENT_PASSWORD`, `QBITTORRENT_CATEGORY`, `QBITTORRENT_PATH_ROOT` | `[downloaders.qbittorrent]` |
| `SABNZBD_URL`, `SABNZBD_API_KEY`, `SABNZBD_USERNAME`, `SABNZBD_PASSWORD`, `SABNZBD_CATEGORY`, `SABNZBD_PATH_ROOT` | `[downloaders.sabnzbd]` |
| `AUDIOBOOKSHELF_URL`, `AUDIOBOOKSHELF_API_KEY`, `AUDIOBOOKSHELF_LIBRARY_ID`, `AUDIOBOOKSHELF_PATH_ROOT` | `[library.audiobookshelf]` |
| `ALTHUB_URL`, `ALTHUB_API_KEY`, `NZBGEEK_URL`, `NZBGEEK_API_KEY`, `DOGNZB_URL`, `DOGNZB_API_KEY` | the indexer named `althub`, `nzbgeek` or `dognzb`, if present |
| `YORKIE_COVER_PROTOCOL` | `[display] covers` |

Older `ABOOKLINK_USERNAME` and `ABOOKLINK_PASSWORD` variables are ignored,
both as environment overrides and when migrating a `.env` file.

The altHUB, NZBgeek and DOGnzb variables only override indexers you already
have under those names; they do not create them.

A value the environment overrides is read-only in Settings: its row shows
`from $VARIABLE` instead of the value, and it cannot be edited or pasted
into. Saving never writes an environment value into `config.toml` — the file
keeps its own value for every overridden key.

## Migrating from a .env file

Older versions kept configuration in a `.env` file. Yorkie converts it on
first run when `config.toml` is missing and a `.env` sits in the configuration
directory. The installer runs the same conversion automatically: a `.env`
sitting there with no `config.toml` yet is migrated without a prompt.
To migrate another file by hand:

```sh
yorkie --env-file OLD.env migrate-env
```

This requires `--env-file` and refuses `--config`. It writes the default
`config.toml` and refuses to overwrite an existing one. A file you pass
explicitly is left in place: its bytes, mode and modification time stay as
they were. During first-run or installer migration, Yorkie makes the default
`.env` private (`0600`) and renames it to `.env.migrated-<timestamp>`. Only values
read from the file are converted; values coming from the process environment
are not saved. Migration errors name the key or line at fault, never the
value.

Both formats are accepted: plain `KEY=value` lines with full-line `#`
comments (values are literal, so `#` and `$` inside credentials are safe),
and the older labelled layout with sections like `AudiobookBay:` and keys
`URL`, `user`, `pass`, `API`, `category`.

`--env-file` on its own still reads a `.env` for one run without changing
it. The `.env` file is never written; if you change settings and save during a
run started with `--env-file`, Yorkie writes `config.toml` at the default
location and leaves the `.env` untouched.
