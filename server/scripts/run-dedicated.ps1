<#
Keeps a pool of LokiServer.exe dedicated match servers connected to the lobby.

Each LokiServer hosts one match and exits when the lobby releases it; this
restarts it so a fresh one rejoins the pool. Needs, in the game's FEAR_Online
folder: LokiServer.exe and EngineServer.dll (from df.arch01), an options file
(default DediOptions\Dedi.txt), and the repo's ZNetwork.dll proxy in Game\
(its engine adapter lets EngineServer.dll run the game's GameServer.dll).

  .\run-dedicated.ps1 -GameDir "C:/Program Files (x86)/Steam/steamapps\common\FEAR Online\FEAR_Online" `
      -LobbyIP 127.0.0.1 -PublicIP 203.0.113.9 -Ports 27901,27902

Open each port (UDP) to players. Stop with Ctrl+C; running servers are left
alone, close them from their windows or with Stop-Process -Name LokiServer.
Use -ShowWindow to keep the LokiServer window visible.
#>
param(
    [Parameter(Mandatory = $true)][string]$GameDir,
    [string]$LobbyIP = "127.0.0.1",
    [int]$LobbyPort = 30003,
    # Address players are told to connect to.
    [string]$PublicIP = "127.0.0.1",
    [int[]]$Ports = @(27901),
    [string]$OptionsFile = "DediOptions\Dedi.txt",
    [int]$RestartDelaySeconds = 5,
    [switch]$ShowWindow
)

$exe = Join-Path $GameDir "LokiServer.exe"
if (-not (Test-Path $exe)) { throw "LokiServer.exe not found in $GameDir" }
if (-not (Test-Path (Join-Path $GameDir $OptionsFile))) { throw "options file $OptionsFile not found in $GameDir" }

$running = @{}
$windowStyle = if ($ShowWindow) { 'Normal' } else { 'Hidden' }
Write-Host "Dedicated pool: $($Ports.Count) server(s) -> lobby ${LobbyIP}:$LobbyPort, players connect to ${PublicIP}"
while ($true) {
    foreach ($port in $Ports) {
        $p = $running[$port]
        if ($p -and -not $p.HasExited) { continue }
        if ($p) {
            Write-Host ("{0:HH:mm:ss} port {1}: LokiServer exited ({2}), restarting in {3}s" -f (Get-Date), $port, $p.ExitCode, $RestartDelaySeconds)
            Start-Sleep -Seconds $RestartDelaySeconds
        }
        $args = "-port $port +GAMEIP $LobbyIP +GAMEPORT $LobbyPort +DEDIIP ${PublicIP}:$port -optionsfile $OptionsFile +errorlog 1"
        $running[$port] = Start-Process -FilePath $exe -ArgumentList $args -WorkingDirectory $GameDir -WindowStyle $windowStyle -PassThru
        Write-Host ("{0:HH:mm:ss} port {1}: started LokiServer pid {2}" -f (Get-Date), $port, $running[$port].Id)
    }
    Start-Sleep -Seconds 2
}
