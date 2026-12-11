#!/usr/bin/env bash
# One-line installer for Yorkie: fetches the release archive for this machine,
# verifies its checksum, and starts the bundled yorkie-installer on the
# terminal. Run it as your own user, directly or piped from the network
# (curl ... | bash); Yorkie installs into your home directory.
#
# Environment: YORKIE_VERSION pins the release; YORKIE_RELEASE_BASE replaces
# the download URL (used by scripts/install_test.sh). The YORKIE_TEST_*
# variables are test-only overrides read by that same script; leave them unset.
#
# The whole body sits inside main(), which only the very last line calls: a
# download cut off mid-file is then just a broken function definition, and a
# piped-to-bash install cannot run a partial script.
set -euo pipefail

main() {
	REPO="Nomadcxx/yorkie"
	RELEASE_BASE="${YORKIE_RELEASE_BASE:-https://github.com/${REPO}/releases/download}"
	LATEST_API="https://api.github.com/repos/${REPO}/releases/latest"

	if [ "${YORKIE_TEST_EUID:-$EUID}" -eq 0 ]; then
		printf '%s\n' "Run this as your own user, not root: Yorkie installs into your home directory." >&2
		exit 1
	fi

	# Every download goes through curl, or wget where curl is absent.
	if command -v curl >/dev/null 2>&1; then
		fetch() { curl -fsSL -o "$2" "$1"; }
	elif command -v wget >/dev/null 2>&1; then
		fetch() { wget -q -O "$2" "$1"; }
	else
		printf 'yorkie: need curl or wget to download the release; install one and run this again.\n' >&2
		exit 1
	fi

	# Everything fetched lives here, and it is gone when the script ends.
	workdir="$(mktemp -d)"
	trap 'rm -rf "$workdir"' EXIT

	# ask_source_build prints why the archive path failed ($1) and, where a
	# toolchain and a terminal exist, offers to build from a checkout instead. It
	# only returns when the machine cannot build or the user declines, so callers
	# follow it with advice to fetch a build by hand.
	ask_source_build() {
		printf 'yorkie: %s\n' "$1" >&2
		command -v go >/dev/null 2>&1 || return 0
		command -v git >/dev/null 2>&1 || return 0
		( : </dev/tty ) 2>/dev/null || return 0 # cannot ask without a terminal
		printf 'Build from source instead? [y/N] ' >&2
		answer=""
		read -r answer </dev/tty || return 0
		case "$answer" in
		[yY]*) ;;
		*) return 0 ;;
		esac
		if ! git clone --depth 1 "https://github.com/${REPO}.git" "$workdir/yorkie"; then
			printf 'yorkie: cloning https://github.com/%s failed.\n' "$REPO" >&2
			exit 1
		fi
		if (cd "$workdir/yorkie" && go run ./cmd/installer --source . </dev/tty); then
			exit 0
		fi
		exit 1
	}

	# no_archive is the single exit route for "there is nothing to install here".
	no_archive() {
		ask_source_build "$1"
		printf 'yorkie: download a build from https://github.com/%s/releases, or run "make build" from a checkout.\n' "$REPO" >&2
		exit 1
	}

	# Map this machine onto the release matrix: linux|darwin × amd64|arm64.
	uname_s="${YORKIE_TEST_UNAME_S:-$(uname -s)}"
	uname_m="${YORKIE_TEST_UNAME_M:-$(uname -m)}"
	target_os=""
	case "$uname_s" in
	Linux) target_os=linux ;;
	Darwin) target_os=darwin ;;
	MINGW* | MSYS* | CYGWIN*)
		printf 'yorkie: on Windows, run this in PowerShell instead: irm https://raw.githubusercontent.com/%s/main/install.ps1 | iex\n' "$REPO" >&2
		exit 1
		;;
	esac
	target_arch=""
	case "$uname_m" in
	x86_64 | amd64) target_arch=amd64 ;;
	aarch64 | arm64) target_arch=arm64 ;;
	esac
	if [ -z "$target_os" ] || [ -z "$target_arch" ]; then
		no_archive "unsupported platform: $uname_s/$uname_m; Yorkie ships linux and macOS builds for amd64 and arm64."
	fi

	# The pinned version wins; otherwise ask GitHub for the latest tag.
	if [ -n "${YORKIE_VERSION:-}" ]; then
		version="$YORKIE_VERSION"
	else
		if ! fetch "$LATEST_API" "$workdir/latest.json"; then
			no_archive "could not reach the GitHub release API."
		fi
		# tag_name arrives as JSON; take it with sed rather than requiring jq.
		tag="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$workdir/latest.json" | head -n 1)"
		[ -n "$tag" ] || no_archive "no published release yet."
		version="${tag#v}"
	fi
	archive="yorkie_${version}_${target_os}_${target_arch}.tar.gz"
	printf 'yorkie: installing Yorkie %s for %s/%s.\n' "$version" "$target_os" "$target_arch"

	if ! fetch "${RELEASE_BASE}/v${version}/${archive}" "$workdir/$archive"; then
		no_archive "no release archive for ${version} on $target_os/$target_arch."
	fi
	if ! fetch "${RELEASE_BASE}/v${version}/SHA256SUMS" "$workdir/SHA256SUMS"; then
		no_archive "no SHA256SUMS published for release ${version}."
	fi

	# Verify exactly this archive: take its one line out of SHA256SUMS first and
	# check only that. No --ignore-missing: with a one-line checksum file there
	# is nothing missing to ignore, and older macOS shasum releases reject it.
	line="$(awk -v name="$archive" '$2 == name { print $1 "  " $2; exit }' "$workdir/SHA256SUMS")"
	if [ -z "$line" ]; then
		printf 'yorkie: SHA256SUMS has no checksum for %s; refusing to install.\n' "$archive" >&2
		exit 1
	fi
	printf '%s\n' "$line" >"$workdir/checksum"
	sha_cmd=(sha256sum)
	[ "$target_os" = darwin ] && sha_cmd=(shasum -a 256)
	if ! (cd "$workdir" && "${sha_cmd[@]}" -c checksum >"$workdir/check.out" 2>&1); then
		printf 'yorkie: the download failed its checksum; refusing to install.\n' >&2
		cat "$workdir/check.out" >&2
		exit 1
	fi

	mkdir "$workdir/unpacked"
	tar -xzf "$workdir/$archive" -C "$workdir/unpacked"

	# The installer is interactive, so its stdin comes from the terminal: the
	# script itself may be arriving over a pipe (curl | bash) and must not steal
	# it. Without a terminal, hand the user the manual route instead.
	if ! ( : </dev/tty ) 2>/dev/null; then
		printf 'yorkie: no terminal to run the installer on; download the archive from https://github.com/%s/releases and run ./yorkie-installer directly.\n' "$REPO" >&2
		exit 1
	fi
	"$workdir/unpacked/yorkie-installer" --from "$workdir/unpacked" </dev/tty
}

main "$@"
