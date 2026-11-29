param(
    [Parameter(Mandatory)]
    [string]$GameDir
)

$ErrorActionPreference = 'Stop'
$install = (Resolve-Path -LiteralPath $GameDir).ProviderPath
$manifestDir = Join-Path $install 'LauncherData\Temp'
$manifest = Join-Path $manifestDir 'steam_prerequisitelist.xml'
if (-not (Test-Path -LiteralPath $manifest -PathType Leaf)) {
    $manifest = Join-Path $manifestDir 'PrerequisiteList.xml'
}
if (-not (Test-Path -LiteralPath $manifest -PathType Leaf)) {
    throw 'No downloaded prerequisite manifest was found under LauncherData\Temp.'
}

$client = (Resolve-Path -LiteralPath (Join-Path $install 'FEAR_Online')).ProviderPath.TrimEnd('\') + '\'
$catalog = [xml][IO.File]::ReadAllText($manifest)
$items = $catalog.SelectNodes('/FileDataList/Item')
if ($items.Count -eq 0) {
    throw 'The downloaded prerequisite manifest contains no files.'
}

$issues = foreach ($item in $items) {
    $name = $item.GetAttribute('Name')
    $filePath = [IO.Path]::GetFullPath((Join-Path $client $name))
    if (-not $filePath.StartsWith($client, [StringComparison]::OrdinalIgnoreCase)) {
        throw 'The prerequisite manifest contains a path outside the game folder.'
    }
    $file = Get-Item -LiteralPath $filePath -ErrorAction SilentlyContinue
    if (-not $file -or $file.PSIsContainer) {
        [pscustomobject]@{ Status = 'Missing file'; File = $name }
        continue
    }
    if ($file.Length -ne [long]$item.GetAttribute('Size')) {
        [pscustomobject]@{ Status = 'Wrong size'; File = $name }
        continue
    }
    $expectedTime = ([long]$item.GetAttribute('WriteTimeHigh') -shl 32) -bor [long]$item.GetAttribute('WriteTimeLow')
    if ($file.LastWriteTimeUtc.ToFileTimeUtc() -ne $expectedTime) {
        $digest = (Get-FileHash -LiteralPath $filePath -Algorithm MD5).Hash
        $status = 'Wrong checksum'
        if ($digest -eq $item.GetAttribute('CRC')) {
            $status = 'Timestamp differs, checksum matches'
        }
        [pscustomobject]@{ Status = $status; File = $name }
    }
}

Write-Output "Checked $($items.Count) prerequisite entries."
if (-not $issues) {
    Write-Output 'All files match their expected size and timestamp.'
    return
}

$issues | Group-Object Status | Select-Object Name, Count | Format-Table -AutoSize
$issues | Select-Object -First 20 | Format-Table -AutoSize
