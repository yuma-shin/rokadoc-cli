$ErrorActionPreference = 'Stop'

try {
    $existing = Get-Command rokadoc-cli.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($existing) {
        Write-Output $existing.Source
        exit 0
    }

    $installDir = Join-Path $env:LOCALAPPDATA 'rokadoc-cli\bin'
    $binary = Join-Path $installDir 'rokadoc-cli.exe'
    if (Test-Path -LiteralPath $binary -PathType Leaf) {
        Write-Output $binary
        exit 0
    }

    $github = Get-Command gh.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $github) {
        throw 'GitHub CLI (gh) with access to yuma-shin/rokadoc-cli is required to download rokadoc-cli.'
    }
    $arch = switch ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
        'X64' { 'amd64' }
        'Arm64' { 'arm64' }
        default { throw 'There is no rokadoc-cli package for this CPU architecture.' }
    }
    $package = "rokadoc-cli-windows-$arch.zip"
    $version = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'cli-version.txt')).Trim()
    if ($version -cnotmatch '\A[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?\z') {
        throw 'Invalid bundled CLI version.'
    }

    [void][IO.Directory]::CreateDirectory($installDir)
    $stage = Join-Path $installDir ('.rokadoc-cli-' + [guid]::NewGuid().ToString('N'))
    [void][IO.Directory]::CreateDirectory($stage)
    $archivePath = Join-Path $stage $package
    $manifest = Join-Path $stage 'SHA256SUMS'
    $stagedBinary = Join-Path $stage 'rokadoc-cli.exe'
    try {
        & $github.Source release download "v$version" --repo github.com/yuma-shin/rokadoc-cli `
            --pattern $package --pattern SHA256SUMS --dir $stage | Out-Null
        if ($LASTEXITCODE -ne 0) {
            throw 'Could not download the release package. Check GitHub CLI authentication and release availability.'
        }

        $checksums = @(Get-Content -LiteralPath $manifest | ForEach-Object {
            if ($_ -cmatch ('\A([a-fA-F0-9]{64})\s+' + [regex]::Escape($package) + '\z')) {
                $Matches[1]
            }
        })
        if ($checksums.Count -ne 1) {
            throw 'The release has no unique checksum for this package.'
        }
        $algorithm = [Security.Cryptography.SHA256]::Create()
        try {
            $stream = [IO.File]::OpenRead($archivePath)
            try { $digest = [BitConverter]::ToString($algorithm.ComputeHash($stream)).Replace('-', '') }
            finally { $stream.Dispose() }
        } finally { $algorithm.Dispose() }
        if ($digest -ine $checksums[0]) {
            throw 'Package SHA-256 checksum mismatch.'
        }

        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $archive = [IO.Compression.ZipFile]::OpenRead($archivePath)
        try {
            $entries = @($archive.Entries | Where-Object { $_.FullName -ceq 'rokadoc-cli.exe' })
            if ($entries.Count -ne 1 -or $entries[0].Length -eq 0 -or
                (($entries[0].ExternalAttributes -shr 16) -band 0xf000) -eq 0xa000) {
                throw 'The package has no regular CLI binary.'
            }
            $inputFile = $entries[0].Open()
            try {
                $outputFile = [IO.File]::Open($stagedBinary, [IO.FileMode]::CreateNew)
                try { $inputFile.CopyTo($outputFile) } finally { $outputFile.Dispose() }
            } finally { $inputFile.Dispose() }
        } finally { $archive.Dispose() }

        try {
            [IO.File]::Move($stagedBinary, $binary)
        } catch [IO.IOException] {
            if (-not (Test-Path -LiteralPath $binary -PathType Leaf)) { throw }
        }
    } finally {
        foreach ($file in @($archivePath, $manifest, $stagedBinary)) {
            [IO.File]::Delete($file)
        }
        [IO.Directory]::Delete($stage)
    }
    Write-Output $binary
} catch {
    [Console]::Error.WriteLine('rokadoc: ' + $_.Exception.Message)
    exit 1
}
