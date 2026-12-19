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

    $curl = Get-Command curl.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $curl) {
        throw 'curl.exe is required to download rokadoc-cli.'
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
    $releaseBase = "https://github.com/yuma-shin/rokadoc-cli/releases/download/v$version"

    [void][IO.Directory]::CreateDirectory($installDir)
    $stage = Join-Path $installDir ('.rokadoc-cli-' + [guid]::NewGuid().ToString('N'))
    [void][IO.Directory]::CreateDirectory($stage)
    $archivePath = Join-Path $stage $package
    $manifest = Join-Path $stage 'SHA256SUMS'
    $stagedBinary = Join-Path $stage 'rokadoc-cli.exe'
    try {
        foreach ($asset in @(
            @{ Name = $package; Destination = $archivePath },
            @{ Name = 'SHA256SUMS'; Destination = $manifest }
        )) {
            & $curl.Source --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL `
                --output $asset.Destination -- "$releaseBase/$($asset.Name)" | Out-Null
            if ($LASTEXITCODE -ne 0) {
                throw 'Could not download the release package. Check network connectivity and release availability.'
            }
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
