# SPDX-License-Identifier: Apache-2.0
#
# Installs framy, the command line program of framy for AI agents, on Windows,
# from the framy server that served this script (docs/agents.md, Install and
# updates), in Windows PowerShell 5.1 or PowerShell 7:
#
#   [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm @FRAMY_SITE@/install.ps1 | iex
#
# The first half adds TLS 1.2 for Windows PowerShell 5.1, for the irm that
# fetches this script. With no administrator rights it:
#
# 1. downloads the server's build for windows/amd64 (Windows on Arm runs it
#    from Windows 11, build 22000) and its SHA256SUMS, and checks one
#    against the other;
# 2. for a released version, checks the build against the SHA256SUMS of the
#    GitHub Release v<version> too, and refuses on a mismatch, when GitHub
#    refuses (a 4xx but 408 and 429), when the Release has no SHA256SUMS or
#    does not list the build; when GitHub does not answer in 20 s, or
#    answers 408, 429 or 5xx, it says so and goes on;
# 3. runs the new build as framy.new.exe, which must say it is that
#    version, and only then puts it in %LOCALAPPDATA%\Programs\framy, or in
#    FRAMY_INSTALL_DIR; a framy.exe that is running cannot be overwritten,
#    so an older one is renamed to framy.exe.old first, and put back if the
#    new one cannot take its place; framy removes framy.exe.old the next
#    time it runs;
# 4. adds the folder to the user's Path, not the machine's, as the registry
#    keeps it: its %VAR% entries stay unexpanded and it stays REG_EXPAND_SZ;
# 5. runs framy skill install, and names the next step, framy login.
#
# This script comes from the same server as the build, so step 2 cannot
# check the server: a server that serves other builds can serve a script
# without step 2 as well. It catches a build that differs from its Release
# while the script is intact, such as a stale file in a cache or an image
# rebuilt without a matching Release. To check the server, read this
# script before running it, or compare the build by hand with
# https://github.com/asterfield-dev/framy/releases/download/v<version>/SHA256SUMS
#
# Elsewhere than on Windows it only downloads and checks the build into
# FRAMY_INSTALL_DIR, which a test sets, and neither runs it nor touches
# Path. FRAMY_RELEASES_URL replaces GitHub's address of the releases, for
# tests. The server writes its own address, its version, whether that
# version is a release's and whether it has builds into the four lines
# below.

& {
    $ErrorActionPreference = 'Stop'
    # Windows PowerShell draws a progress bar for every downloaded block,
    # which makes a download many times slower.
    $ProgressPreference = 'SilentlyContinue'

    $site = '@FRAMY_SITE@'
    $version = '@FRAMY_VERSION@'
    $release = '@FRAMY_RELEASE@'
    $builds = '@FRAMY_BUILDS@'

    $releases = $env:FRAMY_RELEASES_URL
    if (-not $releases) { $releases = 'https://github.com/asterfield-dev/framy/releases/download' }

    function Stop-Install([string]$message) {
        throw "framy install: $message"
    }

    # The checksum SUMS gives NAME, in the format of sha256sum.
    function Get-Listed([string]$name, [string]$sums) {
        foreach ($line in Get-Content -LiteralPath $sums) {
            $parts = $line.Trim() -split '\s+', 2
            if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $name) {
                return $parts[0].ToLowerInvariant()
            }
        }
        return ''
    }

    # The file's SHA-256 in hex, from .NET itself: Get-FileHash is a script
    # function of a module in Windows PowerShell 5.1, which a 5.1 started
    # from PowerShell 7 cannot load (it inherits 7's PSModulePath).
    function Get-Sha256([string]$path) {
        $sha = [Security.Cryptography.SHA256]::Create()
        $stream = [IO.File]::OpenRead($path)
        try {
            return ([BitConverter]::ToString($sha.ComputeHash($stream)) -replace '-', '').ToLowerInvariant()
        } finally {
            $stream.Dispose()
            $sha.Dispose()
        }
    }

    # Downloads URL into PATH within 20 s and gives the HTTP status: 200,
    # the status of a refusal, or 0 when no whole answer came in that time.
    # A failure that still carries a 2xx or 3xx (GitHub's redirect, or a
    # body that stopped) is no answer either.
    function Get-Status([string]$url, [string]$path) {
        try {
            $answer = Invoke-WebRequest -Uri $url -OutFile $path -PassThru -UseBasicParsing -TimeoutSec 20
        } catch {
            $response = $null
            if ($_.Exception.PSObject.Properties['Response']) { $response = $_.Exception.Response }
            $code = 0
            if ($null -ne $response) {
                try { $code = [int]$response.StatusCode } catch { $code = 0 }
            }
            if ($code -lt 400) { return 0 }
            return $code
        }
        # Windows PowerShell 5.1 keeps a body that stopped short without an
        # error, so the file must be as long as the answer said it would be.
        $declared = ''
        foreach ($key in @($answer.Headers.Keys)) {
            if ($key -eq 'Content-Length') { $declared = "$($answer.Headers[$key])" }
        }
        $length = [long]0
        if ([long]::TryParse($declared, [ref]$length)) {
            $have = [long]0
            if (Test-Path -LiteralPath $path) { $have = (Get-Item -LiteralPath $path).Length }
            if ($have -lt $length) { return 0 }
        }
        return 200
    }

    # framy's own output is JSON on stdout; anything on its stderr must not
    # stop the install, which 2>&1 under 'Stop' does in Windows PowerShell.
    function Invoke-Framy([string]$path, [string[]]$arguments) {
        $ErrorActionPreference = 'Continue'
        try {
            $out = & $path @arguments 2>&1 | Out-String
            return @{ Code = $LASTEXITCODE; Out = $out }
        } catch {
            return @{ Code = -1; Out = $_.Exception.Message }
        }
    }

    # Adds DIR to the user's Path as the registry keeps it. PowerShell's
    # [Environment] Get and Set round trip would expand every %VAR% entry
    # and write the Path back as REG_SZ, freezing %USERPROFILE% and the
    # like; setx would cut it at 1024 characters and copy the machine's
    # Path into it. So the raw value is read, DIR appended once, and the
    # value written back as REG_EXPAND_SZ. Gives whether it changed.
    function Add-UserPath([string]$dir) {
        $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
        try {
            $raw = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            $want = $dir.TrimEnd('\')
            foreach ($entry in $raw -split ';') {
                if (-not $entry) { continue }
                if ([Environment]::ExpandEnvironmentVariables($entry).TrimEnd('\') -eq $want) { return $false }
            }
            $value = $raw.TrimEnd(';')
            if ($value) { $value += ';' }
            $key.SetValue('Path', $value + $dir, [Microsoft.Win32.RegistryValueKind]::ExpandString)
        } finally {
            $key.Close()
        }
        # Tell Explorer and the programs it starts that the environment
        # changed (WM_SETTINGCHANGE): setting a user variable through
        # [Environment] sends it, so one is set and removed.
        [Environment]::SetEnvironmentVariable('FRAMY_INSTALL_PATH_CHANGED', '1', 'User')
        [Environment]::SetEnvironmentVariable('FRAMY_INSTALL_PATH_CHANGED', $null, 'User')
        return $true
    }

    if ($site.StartsWith('@')) {
        Stop-Install 'this is the template of the installer; get it from a framy server: irm <site>/install.ps1 | iex'
    }
    if ($builds -ne 'yes') {
        Stop-Install "$site carries no builds of the framy CLI, so there is nothing to install from it"
    }

    # Windows PowerShell 5.1 runs on Windows alone and has no $IsWindows.
    $onWindows = ($PSVersionTable.PSVersion.Major -lt 6) -or $IsWindows
    if ($onWindows) {
        $arch = $env:PROCESSOR_ARCHITECTURE
        # A 32-bit PowerShell on 64-bit Windows says x86 there.
        if ($env:PROCESSOR_ARCHITEW6432) { $arch = $env:PROCESSOR_ARCHITEW6432 }
        if ($arch -eq 'ARM64') {
            # Windows 10 on Arm emulates x86 only; x64 programs run on
            # Windows 11 (build 22000) and later.
            $build = [int](Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion').CurrentBuildNumber
            if ($build -lt 22000) {
                Stop-Install "framy has a build for x64 only, which Windows on Arm runs from Windows 11 (build 22000); this is build $build"
            }
            Write-Host 'This is Windows on Arm: framy runs as an x64 program there.'
        } elseif ($arch -ne 'AMD64') {
            Stop-Install "framy has no build for Windows on $arch; it has one for x64"
        }
    } elseif (-not $env:FRAMY_INSTALL_DIR) {
        Stop-Install "install.ps1 is for Windows; on macOS and Linux run: curl -fsSL $site/install.sh | sh"
    }

    # TLS 1.2 for Windows PowerShell 5.1 on an older .NET, for GitHub, in
    # case the line that fetched this script did not add it; PowerShell 7
    # has it.
    if ($PSVersionTable.PSVersion.Major -lt 6) {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    }

    $dir = $env:FRAMY_INSTALL_DIR
    if (-not $dir) {
        if (-not $env:LOCALAPPDATA) { Stop-Install 'LOCALAPPDATA is not set; set FRAMY_INSTALL_DIR to the folder for framy' }
        $dir = Join-Path $env:LOCALAPPDATA 'Programs\framy'
    }

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('framy-install-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $name = 'framy-windows-amd64.exe'
        $base = "$site/cli/$version"
        $download = Join-Path $tmp $name
        $sums = Join-Path $tmp 'SHA256SUMS'
        Write-Host "Downloading framy $version for windows/amd64 from $site"
        try {
            Invoke-WebRequest -Uri "$base/$name" -OutFile $download -UseBasicParsing | Out-Null
            Invoke-WebRequest -Uri "$base/SHA256SUMS" -OutFile $sums -UseBasicParsing | Out-Null
        } catch {
            Stop-Install "could not download framy from ${base}: $($_.Exception.Message)"
        }
        $want = Get-Listed $name $sums
        if (-not $want) { Stop-Install "the server's SHA256SUMS lists no $name; nothing was installed" }
        $got = Get-Sha256 $download
        if ($got -ne $want) {
            Stop-Install "the download of $name does not match the server's SHA256SUMS ($got, not $want); nothing was installed"
        }

        if ($release -eq 'true') {
            $githubSums = Join-Path $tmp 'github-sums'
            $code = Get-Status "$releases/v$version/SHA256SUMS" $githubSums
            if ($code -eq 200) {
                $gh = Get-Listed $name $githubSums
                if (-not $gh) {
                    Stop-Install "the GitHub Release v$version lists no $name, so the server's build cannot be checked against it; nothing was installed"
                }
                if ($gh -ne $got) {
                    Stop-Install "framy $version from $site differs from the GitHub Release v$version ($got, not $gh); nothing was installed"
                }
                Write-Host "Checked against the GitHub Release v$version."
            } elseif ($code -eq 0 -or $code -eq 408 -or $code -eq 429 -or $code -ge 500) {
                Write-Warning "GitHub could not be reached (status $code), so framy $version was checked against the server's SHA256SUMS only."
            } elseif ($code -eq 404 -or $code -eq 410) {
                Stop-Install "the GitHub Release v$version has no SHA256SUMS, so the server's build cannot be checked against it; nothing was installed"
            } else {
                Stop-Install "GitHub answers $code for the SHA256SUMS of the Release v$version, so the server's build cannot be checked against it; nothing was installed"
            }
        } else {
            Write-Host "framy $version is a development build: there is no GitHub Release to check it against."
        }

        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $exe = Join-Path $dir 'framy.exe'
        # Named .exe, so Windows runs it before it replaces anything.
        $new = Join-Path $dir 'framy.new.exe'
        Copy-Item -LiteralPath $download -Destination $new -Force
        try {
            if ($onWindows) {
                $run = Invoke-Framy $new @('--json', 'version')
                if ($run.Code -ne 0) { Stop-Install "framy $version does not run here: $($run.Out.Trim()); nothing was installed" }
                if ($run.Out -notmatch ('"version":"' + [regex]::Escape($version) + '"')) {
                    Stop-Install "the downloaded framy does not say it is ${version}: $($run.Out.Trim()); nothing was installed"
                }
            }
            # A running framy.exe cannot be overwritten, but it can be
            # renamed; it comes back if the new one cannot take its place.
            $old = $null
            if (Test-Path -LiteralPath $exe) {
                $old = Join-Path $dir 'framy.exe.old'
                Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue
                if (Test-Path -LiteralPath $old) {
                    $old = Join-Path $dir ('framy.exe.old-' + [DateTime]::UtcNow.Ticks)
                }
                Move-Item -LiteralPath $exe -Destination $old
            }
            try {
                Move-Item -LiteralPath $new -Destination $exe
            } catch {
                $why = "could not put framy.exe in ${dir}: $($_.Exception.Message)"
                if (-not $old) { Stop-Install $why }
                # Say the old one is back only when it is.
                $back = $false
                if (-not (Test-Path -LiteralPath $exe)) {
                    try {
                        Move-Item -LiteralPath $old -Destination $exe -ErrorAction Stop
                        $back = Test-Path -LiteralPath $exe
                    } catch { }
                }
                if ($back) { Stop-Install "$why; the framy.exe that was there is back" }
                Stop-Install "$why; the framy.exe that was there is now $old"
            }
        } finally {
            Remove-Item -LiteralPath $new -Force -ErrorAction SilentlyContinue
        }
        Write-Host "Installed framy $version as $exe"
    } finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }

    if (-not $onWindows) {
        Write-Host 'Not on Windows: framy.exe was checked and put in place, not run.'
        return
    }

    # The user's Path, never the machine's: what framy doctor's hint, this
    # installer again, does (internal/cli/pathenv).
    if (Add-UserPath $dir) {
        Write-Host "Added $dir to your Path. A terminal opened from now on finds framy."
    }
    if (-not (($env:Path -split ';') -contains $dir)) { $env:Path = "$env:Path;$dir" }

    # framy skill install teaches the agents of this machine to use framy.
    # An older framy has no such command; that is no reason to fail.
    $run = Invoke-Framy $exe @('--json', 'skill', 'install')
    if ($run.Code -eq 0) {
        Write-Host 'Installed the framy skill for the agents on this machine (framy skill install).'
    } elseif ($run.Out -match 'no command.{0,4}skill') {
        Write-Host 'This framy has no skill command yet; framy update brings it once it has.'
    } else {
        Write-Warning "framy skill install failed: $($run.Out)"
        Write-Warning 'framy itself is installed; run framy skill install again once that is fixed.'
    }

    Write-Host ''
    Write-Host 'Next: framy login (it prints a link to confirm in the browser).'
}
