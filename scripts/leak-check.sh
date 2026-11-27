#!/usr/bin/env bash
# Check the git index for secrets before a push.
#
# Every secret value (passwords, API keys, tokens, cookies, usernames, library
# IDs) of six or more characters in .env and .env.* is searched for literally,
# and key-shaped patterns are searched for too. Output names only files and
# the key or pattern that matched, never a value. Paths listed in
# scripts/leak-allow.txt (one per line) are exempt from the pattern search,
# for test fixtures with fake keys. Exit status: 0 clean, 1 found something.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
chmod 700 "$work"
found=0

for env in .env .env.*; do
	[[ -f $env ]] || continue
	while IFS= read -r line; do
		[[ $line =~ ^[[:space:]]*(export[[:space:]]+)?([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*=(.*)$ ]] || continue
		key=${BASH_REMATCH[2]} value=${BASH_REMATCH[3]}
		[[ $key =~ (PASSWORD|API_KEY|TOKEN|SECRET|COOKIE|USERNAME|LIBRARY_ID) ]] || continue
		((${#value} >= 6)) || continue
		printf '%s' "$value" >"$work/value"
		if files=$(git grep -F -l -f "$work/value" -- . 2>/dev/null); then
			while IFS= read -r file; do
				echo "value of $key ($env) appears in $file"
			done <<<"$files"
			found=1
		fi
	done <"$env"
done

allow=()
if [[ -f scripts/leak-allow.txt ]]; then
	while IFS= read -r path; do
		[[ -n $path && $path != \#* ]] && allow+=(":(exclude)$path")
	done <scripts/leak-allow.txt
fi
declare -A patterns=(
	[hex-32]='[0-9a-f]{32}'
	[api-key-assignment]='api[_-]?key[[:space:]]*[=:][[:space:]]*["'"'"']?[A-Za-z0-9]{16,}'
	[session-cookie]='PHPSESSID=[A-Za-z0-9]{8,}'
	[private-key]='BEGIN [A-Z ]*PRIVATE KEY'
)
for name in "${!patterns[@]}"; do
	if files=$(git grep -I -l -E "${patterns[$name]}" -- . ':(exclude)scripts/leak-check.sh' "${allow[@]}" 2>/dev/null); then
		while IFS= read -r file; do
			echo "pattern $name matches in $file"
		done <<<"$files"
		found=1
	fi
done

if ((found)); then
	echo "leak check: FAILED" >&2
	exit 1
fi
echo "leak check: clean"
