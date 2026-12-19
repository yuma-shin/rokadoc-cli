$ErrorActionPreference = 'Stop'

& {
    $curl = Get-Command curl.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $curl) {
        throw 'rokadoc-cli: curl.exe is required to download rokadoc-cli.'
    }

    $arch = switch ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
        'X64' { 'amd64' }
        'Arm64' { 'arm64' }
        default { throw 'rokadoc-cli: there is no package for this CPU architecture.' }
    }
    $package = "rokadoc-cli-windows-$arch.zip"

    $requested = if ($env:ROKADOC_VERSION) { $env:ROKADOC_VERSION.Trim() } else { '' }
    if (-not $requested -or $requested -ieq 'latest') {
        $releaseBase = 'https://github.com/yuma-shin/rokadoc-cli/releases/latest/download'
    } else {
        $version = $requested -creplace '^v', ''
        if ($version -cnotmatch '\A[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?\z') {
            throw "rokadoc-cli: invalid version '$requested'."
        }
        $releaseBase = "https://github.com/yuma-shin/rokadoc-cli/releases/download/v$version"
    }

    $installDir = Join-Path $env:LOCALAPPDATA 'rokadoc-cli\bin'
    $binary = Join-Path $installDir 'rokadoc-cli.exe'
    [void][IO.Directory]::CreateDirectory($installDir)
    $stage = Join-Path $installDir ('.rokadoc-cli-' + [guid]::NewGuid().ToString('N'))
    [void][IO.Directory]::CreateDirectory($stage)
    $archivePath = Join-Path $stage $package
    $manifest = Join-Path $stage 'SHA256SUMS'
    $stagedBinary = Join-Path $stage 'rokadoc-cli.exe'
    $backupBinary = Join-Path $stage 'rokadoc-cli.exe.bak'

    try {
        foreach ($asset in @(
            @{ Name = $package; Destination = $archivePath },
            @{ Name = 'SHA256SUMS'; Destination = $manifest }
        )) {
            & $curl.Source --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL `
                --output $asset.Destination -- "$releaseBase/$($asset.Name)" | Out-Null
            if ($LASTEXITCODE -ne 0) {
                throw 'rokadoc-cli: could not download the release package. Check network connectivity and release availability.'
            }
        }

        $checksums = @(Get-Content -LiteralPath $manifest | ForEach-Object {
            if ($_ -cmatch ('\A([a-fA-F0-9]{64})\s+' + [regex]::Escape($package) + '\z')) {
                $Matches[1]
            }
        })
        if ($checksums.Count -ne 1) {
            throw 'rokadoc-cli: the release has no unique checksum for this package.'
        }

        $algorithm = [Security.Cryptography.SHA256]::Create()
        try {
            $stream = [IO.File]::OpenRead($archivePath)
            try { $digest = [BitConverter]::ToString($algorithm.ComputeHash($stream)).Replace('-', '') }
            finally { $stream.Dispose() }
        } finally { $algorithm.Dispose() }
        if ($digest -ine $checksums[0]) {
            throw 'rokadoc-cli: package SHA-256 checksum mismatch.'
        }

        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $archive = [IO.Compression.ZipFile]::OpenRead($archivePath)
        try {
            $entries = @($archive.Entries | Where-Object { $_.FullName -ceq 'rokadoc-cli.exe' })
            if ($entries.Count -ne 1 -or $entries[0].Length -eq 0 -or
                (($entries[0].ExternalAttributes -shr 16) -band 0xf000) -eq 0xa000) {
                throw 'rokadoc-cli: the package has no regular CLI binary.'
            }
            $inputFile = $entries[0].Open()
            try {
                $outputFile = [IO.File]::Open($stagedBinary, [IO.FileMode]::CreateNew)
                try { $inputFile.CopyTo($outputFile) } finally { $outputFile.Dispose() }
            } finally { $inputFile.Dispose() }
        } finally { $archive.Dispose() }

        if (Test-Path -LiteralPath $binary -PathType Leaf) {
            [IO.File]::Replace($stagedBinary, $binary, $backupBinary)
        } else {
            [IO.File]::Move($stagedBinary, $binary)
        }
    } finally {
        foreach ($file in @($archivePath, $manifest, $stagedBinary, $backupBinary)) {
            if (Test-Path -LiteralPath $file) {
                [IO.File]::Delete($file)
            }
        }
        if (Test-Path -LiteralPath $stage) {
            [IO.Directory]::Delete($stage)
        }
    }

    if ($env:ROKADOC_NO_MODIFY_PATH -ne '1') {
        $normalizedInstallDir = $installDir.TrimEnd('\')
        $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        $userEntries = @()
        if ($userPath) {
            $userEntries = @($userPath -split ';' | Where-Object { $_.Trim() -ne '' })
        }
        $hasUserPath = $false
        foreach ($entry in $userEntries) {
            if ($entry.Trim().TrimEnd('\') -ieq $normalizedInstallDir) {
                $hasUserPath = $true
                break
            }
        }
        if (-not $hasUserPath) {
            $newUserPath = (@($userEntries) + @($installDir)) -join ';'
            [Environment]::SetEnvironmentVariable('Path', $newUserPath, 'User')
            Write-Host "Added $installDir to your user PATH."
        }

        $sessionEntries = @()
        if ($env:Path) {
            $sessionEntries = @($env:Path -split ';' | Where-Object { $_.Trim() -ne '' })
        }
        $hasSessionPath = $false
        foreach ($entry in $sessionEntries) {
            if ($entry.Trim().TrimEnd('\') -ieq $normalizedInstallDir) {
                $hasSessionPath = $true
                break
            }
        }
        if (-not $hasSessionPath) {
            $env:Path = if ($env:Path) { "$installDir;$env:Path" } else { $installDir }
        }
    }

    Write-Host "Installed rokadoc-cli to $binary"
    Write-Host "Run 'rokadoc-cli auth login' to configure credentials."
}
