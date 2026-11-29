# F.E.A.R. Online community server - file installer (run by FEAR-Online-Setup.bat, as administrator).
#  - copies the community launcher files (game-files\) into the game folder, checking each against
#    CHECKSUMS.txt; an original file that differs is kept once as <name>.stock.bak
#  - sets up the Visual C++ 2005 runtime Steam waits for ("Installing..." forever)
#  - lets normal users write to a game folder under Program Files (the launcher runs without admin
#    rights so Steam Input reaches the game, and must still be able to save the server's updates)
# Writes what it did to %TEMP%\fear-setup.log.
param(
    [Parameter(Mandatory)] [string]$GameDir,
    [Parameter(Mandatory)] [string]$KitDir,
    [string]$VcDir = ''
)
$ErrorActionPreference = 'Stop'
$log = Join-Path $env:TEMP 'fear-setup.log'
function Say($text) { Add-Content -LiteralPath $log -Value $text -Encoding UTF8 }
Set-Content -LiteralPath $log -Value '' -Encoding UTF8
try {
    $files = Join-Path $KitDir 'game-files'
    $sums = @{}
    foreach ($line in Get-Content -LiteralPath (Join-Path $KitDir 'CHECKSUMS.txt')) {
        if ($line -match '^([0-9a-f]{64})\s+(.+)$') { $sums[$Matches[2].Replace('/', '\')] = $Matches[1].ToUpper() }
    }
    if ($sums.Count -eq 0) { throw 'CHECKSUMS.txt is missing or empty: extract the whole zip again.' }
    foreach ($rel in $sums.Keys) {
        $src = Join-Path $files $rel
        $dst = Join-Path $GameDir $rel
        if (-not (Test-Path -LiteralPath $src -PathType Leaf)) { throw "Missing from the kit: game-files\$rel (extract the whole zip again)" }
        if ((Get-FileHash -LiteralPath $src -Algorithm SHA256).Hash -ne $sums[$rel]) { throw "Damaged in the kit: game-files\$rel (download the zip again)" }
        if ((Test-Path -LiteralPath $dst -PathType Leaf) -and (Get-FileHash -LiteralPath $dst -Algorithm SHA256).Hash -eq $sums[$rel]) {
            Say "  [ok] $rel already up to date"
            continue
        }
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $dst) | Out-Null
        if ((Test-Path -LiteralPath $dst -PathType Leaf) -and -not (Test-Path -LiteralPath "$dst.stock.bak")) {
            Copy-Item -LiteralPath $dst -Destination "$dst.stock.bak"
        }
        $stage = "$dst.new"
        Copy-Item -LiteralPath $src -Destination $stage -Force
        Move-Item -LiteralPath $stage -Destination $dst -Force
        if ((Get-FileHash -LiteralPath $dst -Algorithm SHA256).Hash -ne $sums[$rel]) { throw "Could not install $rel" }
        Say "  [ok] installed $rel"
    }

    if (-not (Test-Path 'HKLM:\SOFTWARE\WOW6432Node\Valve\Steam\Apps\CommonRedist\vcredist\2005')) {
        foreach ($f in 'vcredist_x86.exe', 'vcredist_x64.exe') {
            $p = if ($VcDir) { Join-Path $VcDir $f } else { '' }
            if ($p -and (Test-Path -LiteralPath $p)) { Start-Process -FilePath $p -ArgumentList '/q:a' -Wait; Say "  [ok] ran $f" }
        }
        foreach ($k in 'HKLM:\SOFTWARE\WOW6432Node\Valve\Steam\Apps\CommonRedist\vcredist\2005', 'HKLM:\SOFTWARE\Valve\Steam\Apps\CommonRedist\vcredist\2005') {
            New-Item -Path $k -Force | Out-Null
            New-ItemProperty -Path $k -Name 'x86 SP1' -Value 1 -PropertyType DWord -Force | Out-Null
            New-ItemProperty -Path $k -Name 'x64 SP1' -Value 1 -PropertyType DWord -Force | Out-Null
        }
        Say '  [ok] Visual C++ 2005 runtime set up for Steam'
    } else {
        Say '  [ok] Visual C++ 2005 runtime already set up'
    }

    if ($GameDir -match '\\Program Files') {
        & icacls.exe $GameDir /grant '*S-1-5-32-545:(OI)(CI)M' /T /C /Q | Out-Null
        Say '  [ok] the game folder is under Program Files: normal users may now save updates there'
    }
    Say 'DONE'
} catch {
    Say "  [x] $($_.Exception.Message)"
    Say 'FAILED'
}
