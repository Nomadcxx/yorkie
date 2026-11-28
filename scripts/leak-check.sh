#!/usr/bin/env bash
# Check the git index for secrets before a push. Needs bash 4 or later.
#
# Every secret value (passwords, API keys, tokens, cookies, usernames, library
# IDs) of six or more characters in .env and .env.*, and every password,
# api_key, username or library_id in the live config.toml under
# $XDG_CONFIG_HOME/yorkie (default ~/.config/yorkie), is searched for
# literally. A .env value is searched both as written and with surrounding
# quotes and whitespace removed; a config.toml value only unquoted, and only
# when it is six or more characters. Key-shaped patterns are searched for
# too. Output names only files and the key or pattern that matched, never a
# value. Paths listed in scripts/leak-allow.txt (one per line) are exempt
# from the hex pattern only, for test fixtures holding info-hashes and GUIDs.
# Exit status: 0 clean, 1 found something, 2 the search itself failed.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
chmod 700 "$work"
found=0

# check LABEL GREP-ARGS... runs git grep over the index and reports each
# matching path under LABEL. A failed search stops the script.
check() {
	local label=$1 status=0 files
	shift
	files=$(git grep --cached -I -l "$@") || status=$?
	case $status in
	0)
		while IFS= read -r file; do
			echo "$label in $file"
		done <<<"$files"
		found=1
		;;
	1) ;;
	*)
		echo "leak check: git grep failed ($status)" >&2
		exit 2
		;;
	esac
}

for env in .env .env.*; do
	[[ -f $env ]] || continue
	while IFS= read -r line || [[ -n $line ]]; do
		line=${line%$'\r'}
		[[ $line =~ ^[[:space:]]*(export[[:space:]]+)?([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*=(.*)$ ]] || continue
		key=${BASH_REMATCH[2]} raw=${BASH_REMATCH[3]}
		[[ $key =~ (PASSWORD|API_KEY|TOKEN|SECRET|COOKIE|USERNAME|LIBRARY_ID) ]] || continue
		value=$(sed -E 's/^[[:space:]]+//; s/[[:space:]]+$//' <<<"$raw")
		if [[ $value =~ ^\"(.*)\"$ || $value =~ ^\'(.*)\'$ ]]; then
			value=${BASH_REMATCH[1]}
		fi
		: >"$work/values"
		for candidate in "$raw" "$value"; do
			((${#candidate} >= 6)) && printf '%s\n' "$candidate" >>"$work/values"
		done
		[[ -s $work/values ]] || continue
		check "value of $key ($env) appears" -F -f "$work/values" -- .
	done <"$env"
done

# The live config.toml is checked the same way: it sits outside the
# repository, but a committed fixture or note can still quote its secrets.
config_toml=${XDG_CONFIG_HOME:-$HOME/.config}/yorkie/config.toml
if [[ -f $config_toml ]]; then
	while IFS= read -r line || [[ -n $line ]]; do
		line=${line%$'\r'}
		[[ $line =~ ^[[:space:]]*([A-Za-z_][A-Za-z0-9_-]*)[[:space:]]*=(.*)$ ]] || continue
		key=${BASH_REMATCH[1],,} raw=${BASH_REMATCH[2]}
		case $key in
		password | api_key | username | library_id) ;;
		*) continue ;;
		esac
		# Only the unquoted value is searched: the raw text carries quotes, and
		# a short value in quotes matches ordinary fixtures. A trailing comment
		# may follow the closing quote, as in Yorkie's own template. A basic
		# string has its \" and \\ escapes undone; a literal string has none.
		value=$(sed -E 's/^[[:space:]]+//; s/[[:space:]]+$//' <<<"$raw")
		if [[ $value =~ ^\"(([^\"\\]|\\.)*)\"[[:space:]]*(#.*)?$ ]]; then
			value=${BASH_REMATCH[1]}
			value=$(sed -E 's/\\(["\\])/\1/g' <<<"$value")
		elif [[ $value =~ ^\'([^\']*)\'[[:space:]]*(#.*)?$ ]]; then
			value=${BASH_REMATCH[1]}
		else
			continue
		fi
		((${#value} >= 6)) || continue
		printf '%s\n' "$value" >"$work/values"
		check "value of $key (config.toml) appears" -F -f "$work/values" -- .
	done <"$config_toml"
fi

allow=()
if [[ -f scripts/leak-allow.txt ]]; then
	while IFS= read -r path; do
		[[ -n $path && $path != \#* ]] && allow+=(":(exclude)$path")
	done <scripts/leak-allow.txt
fi
self=':(exclude)scripts/leak-check.sh'
check "pattern hex-32 matches" -E '[0-9a-f]{32}' -- . "$self" "${allow[@]}"
declare -A patterns=(
	[api-key-assignment]='api[_-]?key[[:space:]]*[=:][[:space:]]*["'"'"']?[A-Za-z0-9]{16,}'
	[session-cookie]='PHPSESSID=[A-Za-z0-9]{8,}'
	[private-key]='BEGIN [A-Z ]*PRIVATE KEY'
)
for name in "${!patterns[@]}"; do
	check "pattern $name matches" -E "${patterns[$name]}" -- . "$self"
done

if ((found)); then
	echo "leak check: FAILED" >&2
	exit 1
fi
echo "leak check: clean"
