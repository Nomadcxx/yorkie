# One-line installer for Yorkie on Windows: fetches the release zip for this
# machine, verifies its checksum, and starts the bundled yorkie-installer in
# this console. Run it in PowerShell as your own user:
#
#   irm https://raw.githubusercontent.com/Nomadcxx/yorkie/main/install.ps1 | iex
#
# Environment: YORKIE_VERSION pins the release; YORKIE_RELEASE_BASE replaces
# the download URL (used by scripts/install_test.ps1). The YORKIE_TEST_*
# variables are test-only overrides read by that same script; leave them unset.
#
# The whole body sits inside Install-Yorkie, which only the very last line
# calls: a download cut off mid-file is then an unfinished function that
# PowerShell refuses to parse, so a partial script runs nothing. Failures
# throw rather than exit, because exit would close the window of a user who
# piped this into iex.

function Install-Yorkie {
	$ErrorActionPreference = 'Stop'
	# Windows PowerShell 5.1 redraws a progress bar per chunk, which slows
	# downloads tenfold, and may not offer TLS 1.2 to GitHub on its own.
	$ProgressPreference = 'SilentlyContinue'
	[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

	$repo = 'Nomadcxx/yorkie'
	$releaseBase = "https://github.com/$repo/releases/download"
	if ($env:YORKIE_RELEASE_BASE) { $releaseBase = $env:YORKIE_RELEASE_BASE }
	$latestApi = "https://api.github.com/repos/$repo/releases/latest"
	$manual = "download a build from https://github.com/$repo/releases and run yorkie-installer.exe from the unpacked folder."

	$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
	if ($env:YORKIE_TEST_ADMIN) { $admin = $env:YORKIE_TEST_ADMIN -eq '1' }
	if ($admin) {
		throw 'yorkie: run this as your own user, not as administrator: Yorkie installs into your user folder.'
	}

	# Map this machine onto the release matrix: windows × amd64|arm64. A
	# 32-bit PowerShell on 64-bit Windows reports the real CPU in
	# PROCESSOR_ARCHITEW6432.
	$cpu = $env:PROCESSOR_ARCHITECTURE
	if ($env:PROCESSOR_ARCHITEW6432) { $cpu = $env:PROCESSOR_ARCHITEW6432 }
	if ($env:YORKIE_TEST_ARCH) { $cpu = $env:YORKIE_TEST_ARCH }
	switch ($cpu) {
		'AMD64' { $arch = 'amd64' }
		'ARM64' { $arch = 'arm64' }
		default { throw "yorkie: unsupported platform: windows/$cpu; Yorkie ships Windows builds for amd64 and arm64." }
	}

	# The pinned version wins; otherwise ask GitHub for the latest tag.
	if ($env:YORKIE_VERSION) {
		$version = $env:YORKIE_VERSION
	} else {
		try {
			$tag = (Invoke-RestMethod -UseBasicParsing -Uri $latestApi).tag_name
		} catch {
			throw "yorkie: could not reach the GitHub release API; $manual"
		}
		if (-not $tag) { throw "yorkie: no published release yet; $manual" }
		$version = $tag -replace '^v', ''
	}
	$archive = "yorkie_${version}_windows_${arch}.zip"
	Write-Host "yorkie: installing Yorkie $version for windows/$arch."

	# Everything fetched lives here, and it is gone when the install ends.
	$work = Join-Path ([IO.Path]::GetTempPath()) ('yorkie-' + [guid]::NewGuid())
	New-Item -ItemType Directory -Path $work | Out-Null
	try {
		$zip = Join-Path $work $archive
		$sums = Join-Path $work 'SHA256SUMS'
		try {
			Invoke-WebRequest -UseBasicParsing -Uri "$releaseBase/v$version/$archive" -OutFile $zip
		} catch {
			throw "yorkie: no release archive for $version on windows/$arch; $manual"
		}
		try {
			Invoke-WebRequest -UseBasicParsing -Uri "$releaseBase/v$version/SHA256SUMS" -OutFile $sums
		} catch {
			throw "yorkie: no SHA256SUMS published for release $version; $manual"
		}

		# Verify exactly this archive against its one line in SHA256SUMS.
		$expected = $null
		foreach ($line in Get-Content -Path $sums) {
			$fields = $line.Trim() -split '\s+'
			if ($fields.Count -eq 2 -and $fields[1] -eq $archive) { $expected = $fields[0].ToLowerInvariant(); break }
		}
		if (-not $expected) { throw "yorkie: SHA256SUMS has no checksum for $archive; refusing to install." }
		$actual = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLowerInvariant()
		if ($actual -ne $expected) {
			throw "yorkie: the download failed its checksum; refusing to install. Expected $expected, got $actual."
		}

		$unpacked = Join-Path $work 'unpacked'
		Expand-Archive -Path $zip -DestinationPath $unpacked
		& (Join-Path $unpacked 'yorkie-installer.exe') --from $unpacked
	} finally {
		Remove-Item -Recurse -Force -Path $work -ErrorAction SilentlyContinue
	}
}

Install-Yorkie
