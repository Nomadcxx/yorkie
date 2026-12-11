# Test install.ps1 against a fake release server on loopback. It builds its
# own archive (with a stub yorkie-installer.exe that records its arguments in
# a marker file, never the real installer), serves it with Python, and drives
# install.ps1 through its test-only overrides, each case in a fresh copy of
# the PowerShell running this script.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts/install_test.ps1
#
# Cases: a good archive reaches the installer with --from; a tampered archive
# fails the checksum and installs nothing; an unknown architecture fails as
# unsupported; an administrator is refused; a truncated copy of the script
# runs nothing at all. Needs go and python on PATH.
$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
$installPs1 = Join-Path $root 'install.ps1'
$shell = (Get-Process -Id $PID).Path
$tmp = Join-Path ([IO.Path]::GetTempPath()) ('yorkie-install-test-' + [guid]::NewGuid())
$version = '0.0.0-test'
$archive = "yorkie_${version}_windows_amd64.zip"
$release = Join-Path $tmp "dist\v$version"
$stage = Join-Path $tmp 'stage'
$marker = Join-Path $tmp 'marker'
New-Item -ItemType Directory -Path $release, $stage | Out-Null
$server = $null
$failure = $null
$passes = 0

# bail fails the run with what install.ps1 printed; the cleanup below still
# stops the server before the script exits.
function bail([string]$why, [string]$output) {
	$lines = @("FAIL: $why")
	foreach ($line in ($output -split "`r?`n")) { if ($line) { $lines += "  output: $line" } }
	throw ($lines -join [Environment]::NewLine)
}

function pass([string]$name) {
	$script:passes++
	Write-Host "ok $script:passes - $name"
}

# run starts install.ps1 (or the given copy) with the fake release base, a
# pinned windows/amd64 machine and a non-administrator user, plus any
# overrides, and returns its exit code and everything it printed.
function run([string]$script, [hashtable]$overrides = @{}) {
	$vars = @{
		YORKIE_RELEASE_BASE = "http://127.0.0.1:$port"
		YORKIE_VERSION      = $version
		YORKIE_TEST_ARCH    = 'AMD64'
		YORKIE_TEST_ADMIN   = '0'
	}
	foreach ($key in $overrides.Keys) { $vars[$key] = $overrides[$key] }
	$saved = @{}
	foreach ($key in $vars.Keys) {
		$saved[$key] = [Environment]::GetEnvironmentVariable($key)
		[Environment]::SetEnvironmentVariable($key, $vars[$key])
	}
	Remove-Item -Force -Path $marker -ErrorAction SilentlyContinue
	# Native stderr must not turn into a terminating error here.
	$ErrorActionPreference = 'Continue'
	try {
		$output = & $shell -NoProfile -ExecutionPolicy Bypass -File $script 2>&1 | Out-String
		return @{ Code = $LASTEXITCODE; Output = $output }
	} finally {
		foreach ($key in $saved.Keys) { [Environment]::SetEnvironmentVariable($key, $saved[$key]) }
	}
}

try {
	# The stub records its arguments, then confirms the bundled yorkie.exe
	# sits in the directory it was handed: Args[1] is --from, Args[2] the
	# directory.
	$stub = Join-Path $tmp 'stub.go'
	Set-Content -Path $stub -Encoding ASCII -Value @"
package main

import (
	"os"
	"path/filepath"
	"strings"
)

func main() {
	out := strings.Join(os.Args[1:], " ") + "\n"
	if len(os.Args) == 3 {
		if _, err := os.Stat(filepath.Join(os.Args[2], "yorkie.exe")); err == nil {
			out += "bundled\n"
		}
	}
	os.WriteFile(``$marker``, []byte(out), 0o644)
}
"@
	Push-Location $tmp
	try {
		& go build -o (Join-Path $stage 'yorkie-installer.exe') stub.go
		if ($LASTEXITCODE -ne 0) { throw 'building the stub installer failed' }
	} finally {
		Pop-Location
	}
	Set-Content -Path (Join-Path $stage 'yorkie.exe') -Value 'yorkie'
	$zip = Join-Path $release $archive
	Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zip
	$hash = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLowerInvariant()
	Set-Content -Path (Join-Path $release 'SHA256SUMS') -Value "$hash  $archive"

	# Serve the fake releases until the first GET answers.
	$listener = New-Object Net.Sockets.TcpListener ([Net.IPAddress]::Loopback, 0)
	$listener.Start()
	$port = $listener.LocalEndpoint.Port
	$listener.Stop()
	$server = Start-Process -FilePath python -PassThru -NoNewWindow `
		-ArgumentList '-m', 'http.server', $port, '--bind', '127.0.0.1', '--directory', (Join-Path $tmp 'dist') `
		-RedirectStandardOutput (Join-Path $tmp 'server.out') -RedirectStandardError (Join-Path $tmp 'server.err')
	$ready = $false
	for ($i = 0; $i -lt 50 -and -not $ready; $i++) {
		try {
			Invoke-WebRequest -UseBasicParsing -Uri "http://127.0.0.1:$port/v$version/SHA256SUMS" | Out-Null
			$ready = $true
		} catch {
			Start-Sleep -Milliseconds 100
		}
	}
	if (-not $ready) { bail "test server never answered on port $port" '' }

	# 1. A good archive reaches the installer: marker written with --from.
	$r = run $installPs1
	if ($r.Code -ne 0) { bail "good archive: exit $($r.Code)" $r.Output }
	if (-not (Test-Path $marker)) { bail 'good archive: the installer never ran' $r.Output }
	$recorded = Get-Content -Path $marker
	if (-not ($recorded -match '^--from [A-Za-z]:\\')) { bail "good archive: --from missing from $recorded" $r.Output }
	if (-not ($recorded -contains 'bundled')) { bail 'good archive: --from dir lacked a bundled yorkie.exe' $r.Output }
	pass 'good archive reaches the installer with --from'

	# 2. A tampered archive fails the checksum and installs nothing. The
	# archive bytes change after SHA256SUMS was written.
	Add-Content -Path $zip -Value 'tampered'
	$r = run $installPs1
	if ($r.Code -eq 0) { bail 'tampered archive: install.ps1 exited 0' $r.Output }
	if ($r.Output -notmatch 'checksum') { bail 'tampered archive: no checksum in the output' $r.Output }
	if (Test-Path $marker) { bail 'tampered archive: the installer ran anyway' $r.Output }
	pass 'tampered archive fails the checksum, installs nothing'

	# 3. An unknown machine is unsupported, with no install.
	$r = run $installPs1 @{ YORKIE_TEST_ARCH = 'x86' }
	if ($r.Code -eq 0) { bail 'unknown arch: install.ps1 exited 0' $r.Output }
	if ($r.Output -notmatch 'unsupported') { bail 'unknown arch: no unsupported in the output' $r.Output }
	if (Test-Path $marker) { bail 'unknown arch: the installer ran anyway' $r.Output }
	pass 'unknown architecture fails as unsupported'

	# 4. An administrator is refused before anything is downloaded.
	$r = run $installPs1 @{ YORKIE_TEST_ADMIN = '1' }
	if ($r.Code -eq 0) { bail 'administrator: install.ps1 exited 0' $r.Output }
	if ($r.Output -notmatch 'not as administrator') { bail 'administrator: refusal message missing' $r.Output }
	if (Test-Path $marker) { bail 'administrator: the installer ran anyway' $r.Output }
	pass 'an administrator is refused with the user-folder notice'

	# 5. A download cut off mid-script must run nothing. Cut at 60% of the
	# file and run it as an administrator: a body that ran top-level would
	# print the refusal, while an unfinished Install-Yorkie never parses.
	$text = Get-Content -Raw -Path $installPs1
	$truncated = Join-Path $tmp 'truncated.ps1'
	Set-Content -Path $truncated -NoNewline -Value $text.Substring(0, [int]($text.Length * 0.6))
	$r = run $truncated @{ YORKIE_TEST_ADMIN = '1' }
	if ($r.Code -eq 0) { bail 'truncated: install.ps1 exited 0' $r.Output }
	if ($r.Output -match 'not as administrator') { bail 'truncated: a partial script ran the administrator check' $r.Output }
	if (Test-Path $marker) { bail 'truncated: the installer ran anyway' $r.Output }
	pass 'a truncated install.ps1 runs nothing'

	Write-Host "install_test: $passes cases passed"
} catch {
	$failure = $_.Exception.Message
} finally {
	if ($server) { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
	Remove-Item -Recurse -Force -Path $tmp -ErrorAction SilentlyContinue
}
if ($failure) {
	Write-Host $failure
	exit 1
}
