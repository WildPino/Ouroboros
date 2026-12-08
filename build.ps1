<#
.SYNOPSIS
    Build, test and lint Ouroboros.

.DESCRIPTION
    Targets run in the order given. Default: lint, test, build.

      build             Build bin\ouroboros.exe and the development build of
                        bin\app\Ouroboros.exe, which embeds no restic.
      test              Run all unit tests.
      race              Run all unit tests with the race detector (needs cgo and gcc).
      lint              gofmt, go vet and staticcheck.
      release-snapshot  Build the command line zip and Ouroboros.exe, with the
                        pinned restic, and their SHA-256 checksums into dist\.
                        The same as release-cli, release-app, release-checksums.
      release-cli       Stage the command line and its documents in
                        dist\ouroboros_<version>_windows_amd64\.
      release-app       Zip that folder and build dist\Ouroboros.exe embedding
                        its ouroboros.exe, so a signed one can replace it first.
      release-checksums Write dist\checksums.txt, after any signing.

.EXAMPLE
    .\build.ps1 lint test
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0, ValueFromRemainingArguments = $true)]
    [ValidateSet('build', 'test', 'race', 'lint', 'release-snapshot', 'release-cli', 'release-app', 'release-checksums')]
    [string[]] $Target = @('lint', 'test', 'build')
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
Set-Location -LiteralPath $PSScriptRoot

$CliPkg = './cmd/ouroboros'
$AppPkg = './cmd/ouroboros-app'
$NotifyPkg = './cmd/ouroboros-notify'
$PayloadDir = 'internal/payload/files'
# Build tool only: run with "go run", never a dependency of the program.
$Winres = 'github.com/tc-hib/go-winres@v0.3.3'

function Invoke-Native {
    param([string] $Exe, [string[]] $Arguments)
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$Exe $($Arguments -join ' ') failed with exit code $LASTEXITCODE"
    }
}

function Get-Version {
    $v = & git describe --tags --always --dirty 2>$null
    if ($LASTEXITCODE -ne 0 -or -not $v) { return 'dev' }
    return $v.Trim()
}

function Get-LdFlags {
    param([string] $Version, [switch] $Windowed)
    $flags = "-s -w -X main.version=$Version"
    if ($Windowed) { $flags += ' -H windowsgui' }
    return $flags
}

# Write the manifest, icon and version information of the command in $Dir
# as a .syso file that "go build" links in.
function Invoke-Winres {
    param([string] $Dir, [string] $Version)
    # The version resource needs a number first; untagged builds get 0.0.0.
    $rv = if ($Version -match '^v\d') { $Version } else { "0.0.0-$Version" }
    Invoke-Native go @('run', $Winres, 'make', '--in', "$Dir/winres/winres.json", '--out', "$Dir/rsrc",
        '--arch', 'amd64', '--product-version', $rv, '--file-version', $rv)
}

function Invoke-GoBuild {
    param([string] $Version, [string] $Out, [string] $Pkg, [switch] $Windowed, [string] $Tags = '')
    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    try {
        Invoke-Winres $Pkg $Version
        $a = @('build', '-trimpath', '-ldflags', (Get-LdFlags $Version -Windowed:$Windowed), '-o', $Out)
        if ($Tags) { $a += @('-tags', $Tags) }
        Invoke-Native go ($a + $Pkg)
    } finally {
        Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
        # "go test" would link the resources too, and a test binary with the
        # administrator manifest cannot start from a console that is not
        # elevated.
        Remove-Item -Path "$Pkg/rsrc_windows_*.syso" -ErrorAction SilentlyContinue
    }
}

function Get-Sha256 {
    param([string] $Path)
    return (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant()
}

# Stage the files that Ouroboros.exe embeds, gzip-compressed, with the
# manifest read by internal/payload. Each entry has Path (inside the
# installation folder), Source and Version.
function Write-Payload {
    param([object[]] $Entries)
    if (Test-Path -LiteralPath $PayloadDir) { Remove-Item -LiteralPath $PayloadDir -Recurse -Force }
    $files = @()
    foreach ($e in $Entries) {
        $dst = Join-Path $PayloadDir "$($e.Path).gz"
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $dst) | Out-Null
        $in = [IO.File]::OpenRead((Resolve-Path -LiteralPath $e.Source).Path)
        try {
            $out = [IO.File]::Create((Join-Path $PSScriptRoot $dst))
            try {
                $gz = New-Object IO.Compression.GZipStream($out, [IO.Compression.CompressionLevel]::Optimal)
                try { $in.CopyTo($gz) } finally { $gz.Dispose() }
            } finally { $out.Dispose() }
        } finally { $in.Dispose() }
        $files += [ordered]@{
            path    = $e.Path
            version = $e.Version
            size    = (Get-Item -LiteralPath $e.Source).Length
            sha256  = Get-Sha256 $e.Source
        }
    }
    $json = ConvertTo-Json -Depth 4 @{ files = $files }
    # UTF-8 without a byte order mark, which the JSON decoder rejects.
    [IO.File]::WriteAllText((Join-Path $PSScriptRoot "$PayloadDir/manifest.json"), $json, (New-Object Text.UTF8Encoding($false)))
}

function Get-CliVersion {
    param([string] $Exe)
    $out = & $Exe version
    if ($LASTEXITCODE -ne 0 -or $out -notmatch '^ouroboros (\S+)$') { throw "$Exe version printed '$out'" }
    return $Matches[1]
}

# Download the restic release pinned in third_party/restic/restic.json,
# check its SHA-256 and return the path of restic.exe.
function Get-PinnedRestic {
    $pin = Get-Content -Raw -LiteralPath 'third_party/restic/restic.json' | ConvertFrom-Json
    $cache = 'bin/cache'
    New-Item -ItemType Directory -Force -Path $cache | Out-Null
    $zip = Join-Path $cache (Split-Path -Leaf $pin.url)
    if (-not (Test-Path -LiteralPath $zip) -or (Get-Sha256 $zip) -ne $pin.sha256) {
        [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
        Invoke-WebRequest -UseBasicParsing -Uri $pin.url -OutFile $zip
    }
    $got = Get-Sha256 $zip
    if ($got -ne $pin.sha256) {
        Remove-Item -LiteralPath $zip -Force
        throw "$($pin.url) has SHA-256 $got, expected $($pin.sha256)"
    }
    $dir = Join-Path $cache "restic_$($pin.version)"
    if (Test-Path -LiteralPath $dir) { Remove-Item -LiteralPath $dir -Recurse -Force }
    Expand-Archive -LiteralPath $zip -DestinationPath $dir
    $exe = Join-Path $dir 'restic.exe'
    Move-Item -LiteralPath (Join-Path $dir $pin.exe) -Destination $exe
    return [pscustomobject]@{ Exe = $exe; Version = $pin.version }
}

# Write to $Out the licenses of everything compiled into the three
# programs: the Go standard library, every module they link and the copy of
# go-webview2. Their licenses ask for the notices to travel with the
# binaries. A module without a license file stops the build, so a new
# dependency cannot be shipped without its notice.
function Write-ThirdPartyNotices {
    param([string] $Out)
    $env:GOOS = 'windows'
    try {
        $mods = & go list -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}' $CliPkg $AppPkg $NotifyPkg
        if ($LASTEXITCODE -ne 0) { throw 'go list of the modules failed' }
        $pkgs = & go list -deps -f '{{.ImportPath}}' $CliPkg $AppPkg $NotifyPkg
        if ($LASTEXITCODE -ne 0) { throw 'go list of the packages failed' }
    } finally {
        Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    }
    $entries = @([pscustomobject]@{ Name = "Go standard library, $((& go env GOVERSION).Trim())"; Dir = (& go env GOROOT).Trim() })
    if ($pkgs | Where-Object { $_ -like 'github.com/WildPino/ouroboros/third_party/go-webview2*' }) {
        $entries += [pscustomobject]@{ Name = 'github.com/jchv/go-webview2, copied in third_party/go-webview2'; Dir = 'third_party/go-webview2' }
    }
    foreach ($m in ($mods | Where-Object { $_ } | Sort-Object -Unique)) {
        $path, $ver, $dir = $m -split '\|', 3
        $entries += [pscustomobject]@{ Name = "$path $ver"; Dir = $dir }
    }
    $sb = New-Object Text.StringBuilder
    [void]$sb.AppendLine('Ouroboros includes the software listed below, under the licenses that follow.')
    [void]$sb.AppendLine('restic, which Ouroboros.exe installs, has its own license in restic\LICENSE.')
    foreach ($e in $entries) {
        $files = @(Get-ChildItem -LiteralPath $e.Dir -File | Where-Object { $_.Name -match '^(LICEN[CS]E|COPYING|NOTICE|PATENTS)' } | Sort-Object Name)
        if ($files.Count -eq 0) { throw "no license file for $($e.Name) in $($e.Dir)" }
        foreach ($f in $files) {
            [void]$sb.AppendLine()
            [void]$sb.AppendLine('=' * 72)
            [void]$sb.AppendLine("$($e.Name): $($f.Name)")
            [void]$sb.AppendLine('=' * 72)
            [void]$sb.AppendLine()
            [void]$sb.AppendLine(([IO.File]::ReadAllText($f.FullName)).TrimEnd())
        }
    }
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Out) | Out-Null
    # CRLF, so that Notepad shows it as written.
    $text = $sb.ToString().Replace("`r`n", "`n").Replace("`n", "`r`n")
    [IO.File]::WriteAllText((Join-Path $PSScriptRoot $Out), $text, (New-Object Text.UTF8Encoding($false)))
}

# Build Ouroboros.exe embedding the command line at $Cli, the notifier at
# $Notifier, the licenses (third-party notices at $Notices) and, when given,
# restic; then check the embedded files with the hidden diagnostic argument.
function Invoke-AppBuild {
    param([string] $Version, [string] $Cli, [string] $Notifier, [string] $Notices, [string] $Out, $Restic)
    $entries = @(
        @{ Path = 'bin/ouroboros.exe'; Source = $Cli; Version = (Get-CliVersion $Cli) },
        @{ Path = 'bin/ouroboros-notify.exe'; Source = $Notifier; Version = '' },
        @{ Path = 'LICENSE'; Source = 'LICENSE'; Version = '' },
        @{ Path = 'THIRD-PARTY-NOTICES.txt'; Source = $Notices; Version = '' }
    )
    if ($Restic) {
        $entries += @{ Path = 'restic/restic.exe'; Source = $Restic.Exe; Version = $Restic.Version }
        $entries += @{ Path = 'restic/LICENSE'; Source = 'third_party/restic/LICENSE'; Version = '' }
    }
    Write-Payload $entries
    Invoke-GoBuild -Version $Version -Out $Out -Pkg $AppPkg -Windowed -Tags 'payload'
    # The check needs no privileges: RunAsInvoker lets it start from a
    # console that is not elevated despite the administrator manifest. A
    # windowed program returns at once unless its output is captured.
    $env:__COMPAT_LAYER = 'RunAsInvoker'
    try {
        $report = & $Out --embedded-versions | Out-String
        $code = $LASTEXITCODE
    } finally {
        Remove-Item Env:__COMPAT_LAYER -ErrorAction SilentlyContinue
    }
    if ($code -ne 0) { throw "embedded file check failed:`n$report" }
    Write-Host $report.TrimEnd()
}

function Invoke-Build {
    $v = Get-Version
    Invoke-GoBuild -Version $v -Out 'bin/ouroboros.exe' -Pkg $CliPkg
    Write-Host "built bin\ouroboros.exe ($v)"
    Invoke-GoBuild -Version $v -Out 'bin/ouroboros-notify.exe' -Pkg $NotifyPkg -Windowed
    Write-Host "built bin\ouroboros-notify.exe ($v)"
    Write-ThirdPartyNotices 'bin/THIRD-PARTY-NOTICES.txt'
    Invoke-AppBuild -Version $v -Cli 'bin/ouroboros.exe' -Notifier 'bin/ouroboros-notify.exe' -Notices 'bin/THIRD-PARTY-NOTICES.txt' -Out 'bin/app/Ouroboros.exe'
    Write-Host "built bin\app\Ouroboros.exe ($v, development build without restic)"
}

function Invoke-Test {
    $env:CGO_ENABLED = '0'
    Invoke-Native go @('test', './...')
}

function Invoke-Race {
    $env:CGO_ENABLED = '1'
    Invoke-Native go @('test', '-race', './...')
}

function Invoke-Lint {
    $unformatted = & gofmt -l .
    if ($LASTEXITCODE -ne 0) { throw 'gofmt failed' }
    if ($unformatted) {
        throw "files not formatted with gofmt:`n$($unformatted -join "`n")"
    }
    Invoke-Native go @('vet', './...')
    if (-not (Get-Command staticcheck -ErrorAction SilentlyContinue)) {
        throw 'staticcheck not found; install it with: go install honnef.co/go/tools/cmd/staticcheck@latest'
    }
    Invoke-Native staticcheck @('./...')
}

# The release is built in three steps so that a signing service can sign
# ouroboros.exe before Ouroboros.exe embeds it, and Ouroboros.exe before the
# checksums are written. Each step finds the previous one's output by the
# version, so all of them must run on the same commit.
function Get-ReleaseNames {
    $v = Get-Version
    $name = "ouroboros_${v}_windows_amd64"
    return [pscustomobject]@{
        Version = $v
        Stage   = Join-Path 'dist' $name
        Cli     = Join-Path (Join-Path 'dist' $name) 'ouroboros.exe'
        Notify  = Join-Path (Join-Path 'dist' $name) 'ouroboros-notify.exe'
        Notices = Join-Path (Join-Path 'dist' $name) 'THIRD-PARTY-NOTICES.txt'
        Zip     = Join-Path 'dist' "$name.zip"
        ZipName = "$name.zip"
        App     = Join-Path 'dist' 'Ouroboros.exe'
        Sums    = Join-Path 'dist' 'checksums.txt'
    }
}

function Invoke-ReleaseCli {
    $r = Get-ReleaseNames
    if (Test-Path -LiteralPath $r.Stage) { Remove-Item -LiteralPath $r.Stage -Recurse -Force }
    New-Item -ItemType Directory -Force -Path $r.Stage | Out-Null
    Invoke-GoBuild -Version $r.Version -Out $r.Cli -Pkg $CliPkg
    # Next to ouroboros.exe, "ouroboros install" also sets up notifications.
    Invoke-GoBuild -Version $r.Version -Out $r.Notify -Pkg $NotifyPkg -Windowed
    Write-ThirdPartyNotices $r.Notices
    Copy-Item -LiteralPath 'ouroboros.example.toml', 'LICENSE', 'README.md', 'CHANGELOG.md' -Destination $r.Stage
    # The restore guide must be at hand when the machine that made the
    # backups is not, and the zip is the command line without the window.
    New-Item -ItemType Directory -Force -Path (Join-Path $r.Stage 'docs') | Out-Null
    Copy-Item -LiteralPath 'docs/RESTORE.md', 'docs/COMMAND-LINE.md', 'docs/JSON.md' -Destination (Join-Path $r.Stage 'docs')
    Write-Host "created $($r.Cli)"
}

function Invoke-ReleaseApp {
    $r = Get-ReleaseNames
    foreach ($f in @($r.Cli, $r.Notify, $r.Notices)) {
        if (-not (Test-Path -LiteralPath $f)) { throw "$f is missing; run release-cli first" }
    }
    # A command line from another commit would be embedded under the wrong
    # version.
    $cv = Get-CliVersion $r.Cli
    if ($cv -ne $r.Version) { throw "$($r.Cli) is version $cv, expected $($r.Version)" }
    if (Test-Path -LiteralPath $r.Zip) { Remove-Item -LiteralPath $r.Zip -Force }
    Compress-Archive -Path (Join-Path $r.Stage '*') -DestinationPath $r.Zip
    Invoke-AppBuild -Version $r.Version -Cli $r.Cli -Notifier $r.Notify -Notices $r.Notices -Out $r.App -Restic (Get-PinnedRestic)
    Write-Host "created $($r.Zip)"
    Write-Host "created $($r.App)"
}

function Invoke-ReleaseChecksums {
    $r = Get-ReleaseNames
    foreach ($f in @($r.App, $r.Zip)) {
        if (-not (Test-Path -LiteralPath $f)) { throw "$f is missing; run release-app first" }
    }
    @(
        "$(Get-Sha256 $r.App)  Ouroboros.exe",
        "$(Get-Sha256 $r.Zip)  $($r.ZipName)"
    ) | Out-File -LiteralPath $r.Sums -Encoding ascii
    Write-Host "created $($r.Sums)"
}

foreach ($t in $Target) {
    Write-Host "==> $t"
    switch ($t) {
        'build'             { Invoke-Build }
        'test'              { Invoke-Test }
        'race'              { Invoke-Race }
        'lint'              { Invoke-Lint }
        'release-snapshot'  { Invoke-ReleaseCli; Invoke-ReleaseApp; Invoke-ReleaseChecksums }
        'release-cli'       { Invoke-ReleaseCli }
        'release-app'       { Invoke-ReleaseApp }
        'release-checksums' { Invoke-ReleaseChecksums }
    }
}
