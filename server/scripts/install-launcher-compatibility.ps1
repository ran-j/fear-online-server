param(
    [Parameter(Mandatory)]
    [string]$GameDir,

    [Parameter(Mandatory)]
    [string]$ReplacementDll
)

$ErrorActionPreference = 'Stop'
$expectedHash = '0115923424058E4559D39FFC0A7E444CA7FFB41BD15EF035400399737D02A9C4'
$game = (Resolve-Path -LiteralPath $GameDir).ProviderPath
$source = (Resolve-Path -LiteralPath $ReplacementDll).ProviderPath
if (-not (Test-Path -LiteralPath (Join-Path $game 'Launcher.exe') -PathType Leaf)) {
    throw 'GameDir must be the main FEAR Online folder containing Launcher.exe.'
}
if ((Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ne $expectedHash) {
    throw 'The supplied DLL does not match the compatibility build used by the server host.'
}
$folders = @($game)
$cache = Join-Path $game 'LauncherData\Temp'
if (Test-Path -LiteralPath $cache -PathType Container) {
    $folders += $cache
}
$launcherPaths = @($folders | ForEach-Object { Join-Path $_ 'Launcher.exe' })
if (Get-Process -Name Launcher -ErrorAction SilentlyContinue | Where-Object Path -In $launcherPaths) {
    throw 'Close FEAR Online Launcher before updating the DLL.'
}

foreach ($folder in $folders) {
    $target = Join-Path $folder 'ZLauncher.dll'
    $installed = Test-Path -LiteralPath $target -PathType Leaf
    if ($installed -and (Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -eq $expectedHash) {
        Write-Output "Already verified $target"
        continue
    }
    $stage = "$target.staging-$([guid]::NewGuid().ToString('N'))"
    try {
        Copy-Item -LiteralPath $source -Destination $stage
        if ((Get-FileHash -LiteralPath $stage -Algorithm SHA256).Hash -ne $expectedHash) {
            throw "The copy did not pass verification: $target"
        }
        if ($installed) {
            $backup = "$target.backup-$([guid]::NewGuid().ToString('N'))"
            [IO.File]::Replace($stage, $target, $backup)
            Write-Output "Saved $backup"
        } else {
            [IO.File]::Move($stage, $target)
        }
    } finally {
        if (Test-Path -LiteralPath $stage -PathType Leaf) {
            Remove-Item -LiteralPath $stage
        }
    }
    Write-Output "Installed and verified $target"
}
