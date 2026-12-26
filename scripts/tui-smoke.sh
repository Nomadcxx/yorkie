#!/usr/bin/env bash
# Drive the real Yorkie TUI in a detached tmux server and check its navigation
# paths at several terminal sizes. Read-only: it browses, searches, opens
# details and views downloads and sources. It never answers a prompt with y.
#
#   scripts/tui-smoke.sh            all runs (80x24, 120x30, 200x50, 80x24 NO_COLOR)
#   scripts/tui-smoke.sh 120x30     one run; append :nocolor for NO_COLOR
#
# Captures go to $YORKIE_SMOKE_OUT (default: a new temporary directory), never
# into the repository. Exit status is the number of failed checks (capped).
set -uo pipefail

cd "$(dirname "$0")/.."
BIN=${YORKIE_BIN:-bin/yorkie}
ENV_FILE=${YORKIE_ENV_FILE:-.env}
OUT=${YORKIE_SMOKE_OUT:-$(mktemp -d "${TMPDIR:-/tmp}/yorkie-smoke.XXXXXX")}
SOCK=yorkie-smoke-$$
S=yk
export LC_ALL=${LC_ALL:-C.UTF-8}

mkdir -p "$OUT"
printf 'set -g default-terminal tmux-256color\nset -g remain-on-exit on\nset -g status off\n' >"$OUT/tmux.conf"
[[ -x $BIN ]] || { echo "missing $BIN: run make build" >&2; exit 2; }
[[ -r $ENV_FILE ]] || { echo "missing $ENV_FILE" >&2; exit 2; }

# Match Yorkie's precedence: an environment override, then dotenv, then default.
QBIT_CATEGORY=${QBITTORRENT_CATEGORY-$(sed -nE 's/\r$//; s/^[[:blank:]]*QBITTORRENT_CATEGORY[[:blank:]]*=(.*)$/\1/p' "$ENV_FILE")}
QBIT_CATEGORY=${QBIT_CATEGORY:-AUDIOBOOK}

# Values that must never reach the screen. They are only compared, never printed.
mapfile -t SECRETS < <(sed -nE 's/^[[:space:]]*(export[[:space:]]+)?[A-Z_]*(PASSWORD|API_KEY|TOKEN|SECRET|COOKIE)[A-Z_]*[[:space:]]*=[[:space:]]*(.{4,})$/\3/p' "$ENV_FILE")

FAILS=0
PASSES=0
RUN=""   # label of the current run
W=0 H=0
STEP=0
LAST="" # path of the last plain capture

tm() { tmux -L "$SOCK" -f "$OUT/tmux.conf" "$@"; }
cleanup() { tm kill-server 2>/dev/null; }
trap cleanup EXIT

pass() { PASSES=$((PASSES + 1)); }
fail() { FAILS=$((FAILS + 1)); printf 'FAIL [%s] %s (capture %s)\n' "$RUN" "$1" "$LAST"; }
check() { if eval "$2"; then pass; else fail "$1"; fi; }

# keys sends one tmux key per argument with a pause, so Escape and F-keys are
# not coalesced into one sequence. It refuses y outright.
keys() {
	local k
	for k in "$@"; do
		if [[ $k == y || $k == Y ]]; then
			echo "refusing to send y" >&2
			exit 3
		fi
		tm send-keys -t "$S" "$k"
		sleep 0.15
	done
}

# type_text sends literal text (search input).
type_text() {
	[[ $1 == *[yY]* ]] && { echo "refusing text containing y" >&2; exit 3; }
	tm send-keys -t "$S" -l "$1"
	sleep 0.2
}

screen() { tm capture-pane -p -t "$S"; }

# cap saves the plain, SGR and joined captures of the current frame.
cap() {
	STEP=$((STEP + 1))
	local base
	base=$(printf '%s/%s-%02d-%s' "$OUT" "$RUN" "$STEP" "$1")
	tm capture-pane -p -t "$S" >"$base.txt"
	tm capture-pane -p -e -t "$S" >"$base.ansi"
	tm capture-pane -p -J -t "$S" >"$base.joined"
	LAST=$base.txt
	frame "$1" "$base"
}

# frame checks the invariants every screen keeps.
frame() {
	local name=$1 base=$2 joined lines secret
	lines=$(wc -l <"$base.txt")
	check "$name: frame has $H lines (got $lines)" "[[ $lines -eq $H ]]"
	# tmux joins only lines that wrapped, so a shorter joined capture means a
	# line was wider than $W. (Measuring the joined text instead miscounts the
	# tabs tmux records where the renderer skipped blank cells with HT.)
	joined=$(wc -l <"$base.joined")
	check "$name: no line wider than $W ($((lines - joined)) wrapped)" "[[ $joined -eq $lines ]]"
	check "$name: tab bar on the first line" "head -1 '$base.txt' | grep -q 'F1 Home.*F5 Settings'"
	for secret in "${SECRETS[@]}"; do
		if grep -qF -- "$secret" "$base.txt"; then
			fail "$name: a configured secret is on screen"
		fi
	done
	if [[ $NOCOLOR == 1 ]]; then
		check "$name: no colour under NO_COLOR" "! grep -qP '\x1b\[(?!0?m)' '$base.ansi'"
	fi
}

has() { grep -qF -- "$1" "$LAST"; }
has_re() { grep -qE -- "$1" "$LAST"; }

# wait_for polls the screen until it contains text, up to $2 seconds.
wait_for() {
	local text=$1 limit=${2:-15} i
	for ((i = 0; i < limit * 5; i++)); do
		screen | grep -qF -- "$text" && return 0
		sleep 0.2
	done
	return 1
}

# wait_gone polls until the screen no longer contains text.
wait_gone() {
	local text=$1 limit=${2:-15} i
	for ((i = 0; i < limit * 5; i++)); do
		screen | grep -qF -- "$text" || return 0
		sleep 0.2
	done
	return 1
}

# foot prints the status area: the last three lines, where prompts appear.
foot() { tail -3 "$LAST"; }

# Results rows sit inside the list panel's border (│, or ║ when focused under
# NO_COLOR); on wide screens the details panel follows after one space.
# list_part keeps the inside of the list panel.
list_part() { sed -E 's/ [│║] [│║╭╮╰╯╔╗╚╝].*//; s/ *[│║]$//; s/^[│║] //'; }
# sel_line prints the 1-based screen line of the list cursor.
sel_line() { grep -n '^[│║] › ' "$LAST" | head -1 | cut -d: -f1; }
# sel_text prints the list part of the cursor row.
sel_text() { grep '^[│║] › ' "$LAST" | head -1 | list_part; }
# first_line prints the screen line of the first entry row: below the column
# header's rule and any source warnings.
first_line() {
	local rule
	rule=$(grep -n '^[│║] ─' "$LAST" | head -1 | cut -d: -f1)
	echo $((rule + 1 + $(grep -c 'unavailable: ' "$LAST")))
}
# first_row prints the list part of the given screen line.
first_row() { sed -n "$1p" "$LAST" | list_part; }
# last_row succeeds when no entry row follows the cursor row.
last_row() {
	local next=$(($(sel_line) + 1))
	sed -n "${next}p" "$LAST" | grep -qE '^[╰╚]' || [[ -z $(sed -n "${next}p" "$LAST" | list_part | sed 's/ *$//') ]]
}
# focused_panel prints which Results panel has focus, list or details. Narrow
# screens show only the focused panel; wide ones mark it with a bright border, or
# a double line under NO_COLOR.
focused_panel() {
	local list_top
	if ((W < 100)); then
		sed -n 3p "$LAST" | grep -qE '^[│║]     Title' && echo list || echo details
	elif [[ $NOCOLOR == 1 ]]; then
		list_top=$(sed -n 2p "$LAST" | sed 's/╮.*//; s/╗.*//')
		[[ $list_top == ╔* ]] && echo list || echo details
	else
		list_top=$(sed -n 2p "${LAST%.txt}.ansi" | sed 's/╮.*//')
		[[ $list_top == *$'\e[38;5;80m╭'* ]] && echo list || echo details
	fi
}
# sel_title prints the start of the cursor row's title.
sel_title() { sel_text | sed 's/^› . //; s/ \{2,\}.*//' | cut -c1-20; }

active_tab() {
	local tab=$1
	if [[ $NOCOLOR == 1 ]]; then
		check "$tab is the active tab" "has '[$tab]'"
	else
		# Yorkie's teal accent arrives as xterm colour 80 under tmux-256color.
		local needle=$'\e[38;5;80m'$tab
		check "$tab is the active tab" "head -1 '${LAST%.txt}.ansi' | grep -qF -- \"\$needle\""
	fi
}

start() {
	tm kill-server 2>/dev/null
	local env=()
	[[ $NOCOLOR == 1 ]] && env=(env NO_COLOR=1)
	tm new-session -d -s "$S" -x "$W" -y "$H" "${env[*]} $BIN --env-file $ENV_FILE"
	wait_for "F1 Home" 10 || fail "TUI did not start"
}

# stop quits with the given key and checks the terminal was restored.
stop() {
	local key=$1 where=$2 i dead=0
	# On Home q types into the search box; Down moves focus off it first.
	[[ $where == Home && $key == q ]] && keys Down
	keys "$key"
	for ((i = 0; i < 25; i++)); do
		[[ $(tm display -p -t "$S" '#{pane_dead}') == 1 ]] && { dead=1; break; }
		sleep 0.2
	done
	check "$key from $where exits" "[[ $dead -eq 1 ]]"
	check "$key from $where exits with status 0" "[[ \$(tm display -p -t '$S' '#{pane_dead_status}') == 0 ]]"
	check "$key from $where leaves the alternate screen" "! screen | grep -qF 'F1 Home'"
	tm kill-server 2>/dev/null
}

# browse_history ticks History on a fresh Home (search box focused) and
# browses it.
browse_history() {
	keys Tab Tab Space Enter
}

run_matrix() {
	local before after top sel n1 n2 title
	start

	# 1. Home
	wait_for "abook.link" 10
	cap home
	active_tab "F1 Home"
	if ((W < 50)); then check "wordmark below 50 columns" "has yorkie"; fi
	for c in "[ ] SciFi" "[ ] History" "[ ] Lecture" "[ ] Political" "[ ] Science" "[ ] Post-apocalyptic" "[ ] Philosophy" "[ ] General Fiction" "[ ] Action & Adventure" "[ Search ]" "[ Browse ]"; do
		check "home shows $c" "has '$c'"
	done
	check "home shows source health" "has_re 'AudioBookBay (ok|.+)' && has_re 'abook.link (ok|.+)'"
	check "home hint line" "tail -1 '$LAST' | grep -qF 'type to search'"
	keys Tab Tab Space
	cap home-ticked
	check "space ticks the focused category" "has '[✓] History'"

	# 2. Category browse
	keys Enter
	wait_for "Latest History" 5 && { cap searching; check "loading state shows searching…" "has 'searching…' || has entries"; }
	wait_for "entries" 30 || fail "History did not finish loading"
	cap history
	active_tab "F2 Results"
	check "results title" "has 'Latest History'"
	check "entry count" "has_re 'Latest History · [0-9]+ entries'"
	check "no source unavailable" "! has unavailable"
	check "results hint line" "tail -1 '$LAST' | grep -qF 'enter details'"

	# 3. Cursor movement and scrolling. Rows run from below the column header
	# to above the panel's bottom border (line H-1; the hint line is H).
	local first
	first=$(first_line)
	check "cursor starts on the first row" "[[ \$(sel_line) == $first ]]"
	local rows=$((H - 1 - first))
	for ((i = 0; i < rows + 2; i++)); do keys Down; done
	cap scrolled
	sel=$(sel_line) top=$(first_row "$first")
	check "cursor stays on the last visible row after scrolling" "[[ $sel == $((H - 2)) ]]"
	keys Up
	cap up-in-view
	check "Up inside the view moves the cursor" "[[ \$(sel_line) == $((sel - 1)) ]]"
	check "Up inside the view does not scroll" "[[ \"\$(first_row $first)\" == \"\$top\" ]]"

	# 4. Jumps
	keys g
	cap top
	check "g goes to the first row" "[[ \$(sel_line) == $first ]]"
	keys PageDown
	cap pgdn
	check "PgDn moves 10 rows" "[[ \$(sel_line) == $((rows > 10 ? first + 10 : H - 2)) ]]"
	keys PageUp
	cap pgup
	check "PgUp moves back" "[[ \$(sel_line) == $first ]]"
	keys G
	cap bottom
	check "G goes to the last row" "last_row"
	check "abook.link rows are present (last row)" "sel_text | grep -qE ' abook( |$)'"

	# 11a. Download prompt on an abook.link row, cancelled with Esc.
	title=$(sel_text)
	keys d
	cap prompt-abook
	check "prompt names SABnzbd" "foot | grep -qF 'to SABnzbd ('"
	check "prompt starts with Download" "foot | grep -qF 'Download \"'"
	check "prompt warns about thanks" "foot | grep -qF 'thanks the topic on abook.link'"
	check "prompt names the confirming key" "foot | grep -qF 'y download'"
	keys Escape
	cap prompt-esc
	check "Esc cancels the prompt" "! foot | grep -qF 'Download \"'"
	check "Esc keeps the results screen" "has 'Latest History'"

	# 11b. Download prompt on an AudioBookBay row, cancelled with n.
	keys g d
	cap prompt-abb
	check "prompt names qBittorrent and its configured category" 'foot | grep -qF -- "to qBittorrent ($QBIT_CATEGORY)"'
	check "torrent prompt has no thanks warning" "! foot | grep -qF 'thanks'"
	keys n
	cap prompt-n
	check "n cancels the prompt" "! foot | grep -qF 'Download \"'"

	# 16a. F-keys while a prompt is open cancel it and switch screens.
	keys d F3
	sleep 0.3
	cap prompt-f3
	check "F3 with a prompt open cancels it" "! has 'Download \"'"
	active_tab "F3 Downloads"
	keys F2
	sleep 0.3
	cap back-f2
	active_tab "F2 Results"

	# 5. Details
	keys Down
	cap pre-details
	before=$(sel_text)
	keys Enter
	wait_gone "Loading details…" 15 || fail "details did not load"
	cap details
	if ((W >= 100)); then
		check "wide details in the right pane" "grep -qE '[│║] [│║] .*Source ' '$LAST'"
		check "description loaded" "! has 'Press enter for the description'"
		if [[ $before == *•* ]]; then check "new marker cleared" "! sel_text | grep -qF '•'"; fi
		check "details hint line" "tail -1 '$LAST' | grep -qF 'esc back'"
	else
		check "narrow details replace the list" "! has 'Latest History' && has 'Source '"
		check "description loaded" "! has 'Press enter for the description'"
	fi

	# 6. Description scroll clamps; one k scrolls back.
	for ((i = 0; i < 50; i++)); do tm send-keys -t "$S" j; done
	sleep 0.4
	cap scrolled-desc
	n1=$(grep -oE '↑ [0-9]+ more' "$LAST" | grep -oE '[0-9]+')
	keys k
	cap scroll-back
	n2=$(grep -oE '↑ [0-9]+ more' "$LAST" | grep -oE '[0-9]+')
	if [[ -n $n1 ]]; then
		check "k scrolls back at once ($n1 → ${n2:-0})" "[[ \${n2:-0} -eq $((n1 - 1)) ]]"
	fi

	# 16b. F-keys from details.
	keys F1
	sleep 0.3
	cap details-f1
	active_tab "F1 Home"
	keys F2
	sleep 0.3
	cap details-f2
	active_tab "F2 Results"

	# 7. Esc in details, then in the list.
	keys Escape
	sleep 0.3
	cap esc-details
	check "Esc in details returns to the list" "has 'Latest History' && tail -1 '$LAST' | grep -qF 'enter details'"
	keys Escape
	sleep 0.3
	cap esc-list
	active_tab "F1 Home"

	# 8. Search: echo, backspace, run.
	keys /
	type_text dune
	cap search-typed
	check "search box echoes input" "has 'dune█'"
	keys BSpace
	cap search-bs
	check "backspace edits input" "has 'dun█'"
	keys Enter
	wait_for 'Search "dun"' 5 || fail "search did not start"
	wait_for "entries" 30 || fail "search did not finish"
	cap search-run
	check "search title" "has 'Search \"dun\"'"

	# 9. / then Esc cancels editing without searching.
	keys / x Escape
	sleep 0.3
	cap search-cancel
	check "Esc cancels editing" "! tail -1 '$LAST' | grep -qF 'esc cancel'"
	check "Esc runs no search" "has 'Search \"dun\"' && ! has 'searching…'"

	# 10. q, d and 1 while editing go into the box.
	keys / q d 1
	cap search-keys
	check "q d 1 typed into the box" "has 'qd1█'"
	check "no download prompt while editing" "! foot | grep -qF 'Download \"'"
	keys Escape

	# 18a. r keeps the selection by identity.
	keys Down Down
	cap pre-refresh
	before=$(sel_text)
	keys r
	sleep 0.5
	wait_for "entries" 30
	wait_gone "searching…" 30
	cap refreshed
	check "r keeps the selection" "[[ \"\$(sel_text)\" == \"\$before\" ]]"

	# 17. Resize mid-session.
	if ((W >= 100)); then
		before=$(sel_title)
		tm resize-window -t "$S" -x 90
		W=90
		sleep 0.5
		cap resize-90
		check "90 columns use the narrow layout" "! grep -qE '[│║] [│║]' '$LAST'"
		check "selection kept at 90 columns" "[[ \"\$(sel_title)\" == \"\$before\" ]]"
		tm resize-window -t "$S" -x 140
		W=140
		sleep 0.5
		cap resize-140
		check "140 columns use the wide layout" "grep -qE '[│║] [│║]' '$LAST'"
		check "selection kept at 140 columns" "[[ \"\$(sel_title)\" == \"\$before\" ]]"
	fi

	# 12. Downloads
	keys F3
	wait_gone "Checking downloaders…" 15
	cap downloads
	active_tab "F3 Downloads"
	check "downloads summary" "has_re '^Downloads  '"
	check "downloads hint line" "tail -1 '$LAST' | grep -qF 'p pause' && tail -1 '$LAST' | grep -qF 'esc home'"

	# 13. Filters
	check "backend filter starts at all" "has '[all backends]'"
	keys b; cap filter-b1; check "b → qBittorrent" "has '[qBittorrent]'"
	keys b; cap filter-b2; check "b → SABnzbd" "has '[SABnzbd]'"
	keys b; cap filter-b3; check "b → all" "has '[all backends]'"
	keys s; cap filter-s1; check "s → active" "has '[all backends, active]'"
	keys s; cap filter-s2; check "s → done" "has '[all backends, done]'"

	# 14. Controls are refused for completed and failed jobs.
	if grep -q '^› ' <(screen); then
		keys u
		cap resume-done
		check "u on a done row is refused" "tail -1 '$LAST' | grep -qF 'Cannot resume a'"
		screen | tail -3 | grep -q 'any other key cancels' && keys n
	fi
	keys s; cap filter-s3; check "s → failed" "has '[all backends, failed]'"
	if grep -q '^› ' <(screen); then
		keys p
		cap pause-failed
		check "p on a failed row is refused" "tail -1 '$LAST' | grep -qF 'Cannot pause a failed job'"
		screen | tail -3 | grep -q 'any other key cancels' && keys n
	fi
	keys s; cap filter-s4; check "s → all" "has '[all backends]'"

	# 18b. r on Downloads
	keys r
	sleep 0.5
	cap downloads-r
	check "r on Downloads keeps the screen" "has_re '^Downloads  '"

	# 7b/16c. Esc on Downloads goes Home, like Sources.
	keys Escape
	sleep 0.3
	cap downloads-esc
	active_tab "F1 Home"

	# 15. Sources
	keys F4
	sleep 0.3
	cap sources
	active_tab "F4 Sources"
	check "sources shows every service" "has Sources && has AudioBookBay && has abook.link && has Downloaders && has qBittorrent && has SABnzbd && has Audiobookshelf"
	keys Escape
	sleep 0.3
	cap sources-esc
	active_tab "F1 Home"

	# 15b. Settings. The draft is never saved: no ctrl+s, no y.
	keys F5
	sleep 0.3
	cap settings
	active_tab "F5 Settings"
	check "settings shows both panes" "has Sources && has Downloaders && has EasyNews"
	keys Right
	sleep 0.3
	cap settings-form
	check "Right opens the form" "has 'The abook.link address'"
	keys End
	sleep 0.3
	cap settings-end
	check "settings masks a secret" "has 'set ·'"
	keys Left
	sleep 0.3
	cap settings-list
	check "Left returns to the section list" "! has 'The abook.link address'"
	keys Escape
	sleep 0.3
	cap settings-esc
	active_tab "F1 Home"
	keys F5
	sleep 0.3
	cap settings-f1
	keys F1
	sleep 0.3
	cap settings-home
	active_tab "F1 Home"

	# L5. Tab moves focus on Home and Results and cycles the other screens;
	# Shift+Tab goes back.
	keys Tab; sleep 0.3; cap tab-home; active_tab "F1 Home"
	keys F2 Tab; sleep 0.3; cap tab-details; active_tab "F2 Results"
	check "Tab on Results focuses details" "[[ \$(focused_panel) == details ]]"
	keys BTab; sleep 0.3; cap tab-list; active_tab "F2 Results"
	check "Shift+Tab on Results focuses the list" "[[ \$(focused_panel) == list ]]"
	keys F3 Tab; sleep 0.3; cap tab2; active_tab "F4 Sources"
	keys BTab; sleep 0.3; cap btab; active_tab "F3 Downloads"
	keys F1; sleep 0.3

	stop q Home
}

# exits checks q and Ctrl+C from each screen.
exits() {
	local key where
	for key in q C-c; do
		for where in Home Results Details Downloads Sources Settings; do
			start
			case $where in
			Results) browse_history; wait_for entries 30 ;;
			Details) browse_history; wait_for entries 30; keys Enter; sleep 0.5 ;;
			Downloads) keys F3; sleep 0.5 ;;
			Sources) keys F4; sleep 0.3 ;;
			Settings) keys F5; sleep 0.3 ;;
			esac
			stop "$key" "$where"
		done
	done
}

runs=("$@")
((${#runs[@]})) || runs=(80x24 120x30 200x50 80x24:nocolor)
for spec in "${runs[@]}"; do
	size=${spec%%:*}
	W=${size%x*} H=${size#*x}
	NOCOLOR=0
	[[ $spec == *:nocolor ]] && NOCOLOR=1
	RUN=$size$([[ $NOCOLOR == 1 ]] && echo -nocolor)
	STEP=0
	echo "== $RUN"
	run_matrix
	W=${size%x*}
	[[ $RUN == 80x24 ]] && exits
done

echo "captures: $OUT"
echo "passed $PASSES, failed $FAILS"
exit $((FAILS > 100 ? 100 : FAILS))
