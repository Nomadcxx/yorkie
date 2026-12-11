#!/usr/bin/env bash
# Test install.sh against a fake release server on loopback. It builds its own
# archives (with a stub yorkie-installer that records its arguments in a marker
# file, never the real installer), serves them with python3, and drives
# install.sh through its test-only overrides. The real $HOME is untouched: every
# run gets a temporary HOME, and a case that reaches the installer must leave a
# marker behind.
#
#   scripts/install_test.sh
#
# Cases: a good archive reaches the installer with --from; a tampered archive
# fails the checksum and installs nothing; an unknown architecture exits 1 with
# an "unsupported" message; root is refused with the home-directory notice; a
# truncated copy of the script runs nothing at all; a Windows shell is pointed
# at install.ps1.
# Needs setsid (to run cases without a controlling terminal) and, for the one
# case that needs a terminal, either a tty or util-linux script.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
install_sh="$root/install.sh"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/yorkie-install-test.XXXXXX")"
server=""

cleanup() {
	[ -n "$server" ] && kill "$server" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT

version="0.0.0-test"
archive="yorkie_${version}_linux_amd64.tar.gz"
dist="$tmp/dist"
stage="$tmp/stage"
marker="$tmp/marker"
test_home="$tmp/home"
mkdir -p "$dist/v$version" "$stage" "$test_home"

# The stub records its arguments, then confirms the bundled yorkie sits in the
# directory it was handed: $1 is --from, $2 the directory.
cat >"$stage/yorkie-installer" <<EOF
#!/bin/sh
printf '%s\n' "\$*" >"$marker"
[ -x "\$2/yorkie" ] && printf 'bundled\n' >>"$marker"
EOF
chmod +x "$stage/yorkie-installer"
printf '#!/bin/sh\necho yorkie\n' >"$stage/yorkie"
chmod +x "$stage/yorkie"
tar -czf "$dist/v$version/$archive" -C "$stage" yorkie yorkie-installer
(cd "$dist/v$version" && sha256sum "$archive" >SHA256SUMS)

# Serve the fake releases until the first GET answers.
port="$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
python3 -m http.server "$port" --bind 127.0.0.1 --directory "$dist" >/dev/null 2>&1 &
server=$!
ready=0
for _ in $(seq 50); do
	if curl -fs -o /dev/null "http://127.0.0.1:$port/v$version/SHA256SUMS"; then ready=1; break; fi
	sleep 0.1
done
curl -fs -o /dev/null "http://127.0.0.1:$port/v$version/SHA256SUMS" || {
	echo "FAIL: test server never answered on port $port" >&2
	exit 1
}

# The runner install.sh goes through: the fake release base, a temporary HOME,
# and a pinned linux/amd64 machine. stdout and stderr go to the given files.
cat >"$tmp/run_install" <<EOF
#!/usr/bin/env bash
export YORKIE_RELEASE_BASE="http://127.0.0.1:$port"
export YORKIE_VERSION="$version"
export HOME="$test_home"
export YORKIE_TEST_UNAME_S=Linux
export YORKIE_TEST_UNAME_M=x86_64
exec bash "$install_sh" >"\$1" 2>"\$2"
EOF
chmod +x "$tmp/run_install"

# with_tty runs a command on a controlling terminal, the way curl | bash has
# one; the case that launches the installer needs it. A file path, not a shell
# function, because script(1) starts a fresh shell.
with_tty() {
	if [ -e /dev/tty ] && ( : </dev/tty ) 2>/dev/null; then
		"$@"
	elif command -v script >/dev/null 2>&1; then
		script -qefc "$(printf '%q ' "$@")" /dev/null
	else
		echo "FAIL: no controlling terminal and no script(1) to fake one" >&2
		exit 1
	fi
}

# no_tty runs a command stripped of any controlling terminal, so install.sh
# cannot block asking for one.
no_tty() {
	command -v setsid >/dev/null 2>&1 || {
		echo "FAIL: setsid is required to run without a terminal" >&2
		exit 1
	}
	setsid -w "$@" </dev/null
}

passes=0

# bail reports a failed case with the stderr install.sh produced.
bail() {
	printf 'FAIL: %s\n' "$1" >&2
	[ -s "$2" ] && sed "s/^/  stderr: /" "$2" >&2
	exit 1
}

# 1. A good archive reaches the installer: marker written with --from.
rm -f "$marker"
status=0
with_tty bash "$tmp/run_install" "$tmp/good.out" "$tmp/good.err" || status=$?
[ "$status" -eq 0 ] || bail "good archive: exit $status" "$tmp/good.err"
[ -f "$marker" ] || bail "good archive: the installer never ran" "$tmp/good.err"
grep -q '^--from /' "$marker" || bail "good archive: --from missing from $(cat "$marker")" "$tmp/good.err"
grep -qx 'bundled' "$marker" || bail "good archive: --from dir lacked a bundled yorkie" "$tmp/good.err"
passes=$((passes + 1))
echo "ok $passes - good archive reaches the installer with --from"

# 2. A tampered archive fails the checksum and installs nothing. The archive
# bytes change after SHA256SUMS was written, so a good check cannot be racing.
printf 'tampered\n' >>"$dist/v$version/$archive"
rm -f "$marker"
status=0
bash "$tmp/run_install" "$tmp/tampered.out" "$tmp/tampered.err" || status=$?
[ "$status" -ne 0 ] || bail "tampered archive: install.sh exited 0" "$tmp/tampered.err"
grep -qi 'checksum' "$tmp/tampered.err" || bail "tampered archive: no checksum in stderr" "$tmp/tampered.err"
[ ! -e "$marker" ] || bail "tampered archive: the installer ran anyway" "$tmp/tampered.err"
passes=$((passes + 1))
echo "ok $passes - tampered archive fails the checksum, installs nothing"

# 3. An unknown machine is unsupported: exit 1, no install. The machine has go
# and git, so only a terminal would allow the source-build fallback; without a
# terminal the refusal must stand.
rm -f "$marker"
status=0
no_tty env YORKIE_RELEASE_BASE="http://127.0.0.1:$port" YORKIE_VERSION="$version" \
	HOME="$test_home" YORKIE_TEST_UNAME_S=Linux YORKIE_TEST_UNAME_M=mips \
	bash "$install_sh" >"$tmp/mips.out" 2>"$tmp/mips.err" || status=$?
[ "$status" -eq 1 ] || bail "unknown arch: exit $status" "$tmp/mips.err"
grep -qi 'unsupported' "$tmp/mips.err" || bail "unknown arch: no unsupported in stderr" "$tmp/mips.err"
[ ! -e "$marker" ] || bail "unknown arch: the installer ran anyway" "$tmp/mips.err"
passes=$((passes + 1))
echo "ok $passes - unknown architecture exits 1 as unsupported"

# 4. Root is refused before anything is downloaded.
rm -f "$marker"
status=0
no_tty env YORKIE_TEST_EUID=0 HOME="$test_home" \
	bash "$install_sh" >"$tmp/root.out" 2>"$tmp/root.err" || status=$?
[ "$status" -eq 1 ] || bail "root: exit $status" "$tmp/root.err"
grep -qF 'Run this as your own user, not root: Yorkie installs into your home directory.' "$tmp/root.err" ||
	bail "root: refusal message missing" "$tmp/root.err"
[ ! -e "$marker" ] || bail "root: the installer ran anyway" "$tmp/root.err"
passes=$((passes + 1))
echo "ok $passes - root is refused with the home-directory notice"

# 5. A download cut off mid-script must run nothing (curl | bash can truncate).
# Cut at 60% of the file and run it as root: a script whose body executes
# top-level prints the root refusal before the cut matters, while a script
# wrapped in a main() called on its last line is only a broken definition and
# stays silent.
size="$(wc -c <"$install_sh")"
head -c "$((size * 60 / 100))" "$install_sh" >"$tmp/truncated.sh"
rm -f "$marker"
status=0
no_tty env YORKIE_TEST_EUID=0 HOME="$test_home" \
	bash "$tmp/truncated.sh" >"$tmp/truncated.out" 2>"$tmp/truncated.err" || status=$?
[ "$status" -ne 0 ] || bail "truncated: install.sh exited 0" "$tmp/truncated.err"
! grep -qF 'Run this as your own user' "$tmp/truncated.err" ||
	bail "truncated: a partial script ran the root check" "$tmp/truncated.err"
[ ! -e "$marker" ] || bail "truncated: the installer ran anyway" "$tmp/truncated.err"
passes=$((passes + 1))
echo "ok $passes - a truncated install.sh runs nothing"

# 6. Git Bash and MSYS on Windows are pointed at install.ps1 before anything
# is downloaded.
rm -f "$marker"
status=0
no_tty env YORKIE_RELEASE_BASE="http://127.0.0.1:$port" YORKIE_VERSION="$version" \
	HOME="$test_home" YORKIE_TEST_UNAME_S=MINGW64_NT-10.0-26100 YORKIE_TEST_UNAME_M=x86_64 \
	bash "$install_sh" >"$tmp/windows.out" 2>"$tmp/windows.err" || status=$?
[ "$status" -eq 1 ] || bail "windows shell: exit $status" "$tmp/windows.err"
grep -qF 'install.ps1 | iex' "$tmp/windows.err" || bail "windows shell: no pointer to install.ps1" "$tmp/windows.err"
[ ! -e "$marker" ] || bail "windows shell: the installer ran anyway" "$tmp/windows.err"
passes=$((passes + 1))
echo "ok $passes - a Windows shell is pointed at install.ps1"

echo "install_test: $passes cases passed"
