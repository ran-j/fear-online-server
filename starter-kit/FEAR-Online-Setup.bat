@echo off
setlocal EnableExtensions EnableDelayedExpansion
title F.E.A.R. Online - setup and fixes
rem ---------------------------------------------------------------------------
rem  F.E.A.R. Online community server - setup helper
rem  1. finds Steam and starts it
rem  2. adds F.E.A.R. Online (Steam app 223650) to your library and installs it
rem  3. installs the community launcher files (game-files\) and fixes Steam's
rem     "Installing..." that never finishes (Visual C++ 2005)
rem  4. makes a desktop shortcut that always starts the game through Steam
rem  5. starts the game
rem  Safe to run again at any time. Nothing is downloaded except by Steam.
rem ---------------------------------------------------------------------------

set "APPID=223650"
echo.
echo  ==============================================================
echo   F.E.A.R. Online - setup and fixes
echo  ==============================================================
echo.

rem --- 1. Steam ----------------------------------------------------------------
set "STEAMDIR="
for /f "tokens=2,*" %%A in ('reg query "HKCU\Software\Valve\Steam" /v SteamPath 2^>nul ^| "%SystemRoot%\System32\find.exe" /i "SteamPath"') do set "STEAMDIR=%%B"
if not defined STEAMDIR for /f "tokens=2,*" %%A in ('reg query "HKLM\SOFTWARE\WOW6432Node\Valve\Steam" /v InstallPath 2^>nul ^| "%SystemRoot%\System32\find.exe" /i "InstallPath"') do set "STEAMDIR=%%B"
if defined STEAMDIR goto :steam_found
echo  [x] Steam is not installed. Get it from https://store.steampowered.com/about/
echo      and then run this file again.
start "" "https://store.steampowered.com/about/"
goto :end

:steam_found
set "STEAMDIR=%STEAMDIR:/=\%"
echo  [ok] Steam found: %STEAMDIR%
tasklist /fi "imagename eq steam.exe" 2>nul | "%SystemRoot%\System32\find.exe" /i "steam.exe" >nul
if not errorlevel 1 goto :steam_running
echo  [..] Starting Steam. Log in if it asks, then come back to this window.
start "" "%STEAMDIR%\steam.exe"
timeout /t 15 /nobreak >nul
:steam_running

rem --- 2. the game in your library -------------------------------------------
call :findgame
if defined GAMEDIR goto :game_found
echo.
echo  [..] Adding F.E.A.R. Online to your Steam library and installing it.
echo       The game is no longer on the Steam store, so this link is the way in.
echo       In the Steam window that opens, press Install and then Next.
echo.
echo       If Steam says the game is "not available in your region"
echo       - Russia and some other countries - connect a VPN to another
echo       country, for example Germany, run this file again, and turn the
echo       VPN off once the game is in your library.
start "" "steam://install/%APPID%"
echo.
echo  When the download has FINISHED in Steam, press any key here.
pause >nul
call :findgame
if defined GAMEDIR goto :game_found
echo  [x] Still not found. Check the Downloads page in Steam, then run this file again.
goto :end

:game_found
echo  [ok] F.E.A.R. Online is installed: !GAMEDIR!

rem --- 3. community launcher files + Visual C++ 2005 -------------------------------
rem  game-files\ next to this .bat holds the launcher files the community server needs, in the
rem  game's own layout: Launcher.exe (runs without admin rights so Steam Input works, faster file
rem  checks, starts the game when ready), ZLauncher.dll (login through this server),
rem  FearLauncherChecks.dll, Launcher.ini and LauncherData\Config.xml (the server's address).
tasklist /fi "imagename eq Launcher.exe" 2>nul | "%SystemRoot%\System32\find.exe" /i "Launcher.exe" >nul
if errorlevel 1 goto :launcher_closed
echo.
echo  [x] The F.E.A.R. Online launcher is open. Close it, then press any key.
pause >nul
:launcher_closed
if not exist "%~dp0setup-helper.ps1" goto :kit_missing
if not exist "%~dp0game-files\Launcher.exe" goto :kit_missing
set "VCDIR="
for %%L in ("%STEAMDIR%" !LIBS!) do if exist "%%~L\steamapps\common\Steamworks Shared\_CommonRedist\vcredist\2005" set "VCDIR=%%~L\steamapps\common\Steamworks Shared\_CommonRedist\vcredist\2005"
set "KITDIR=%~dp0."
set "RUNPS=%TEMP%\fear-setup-run.ps1"
> "%RUNPS%" echo ^& '%KITDIR%\setup-helper.ps1' -GameDir '!GAMEDIR!' -KitDir '%KITDIR%' -VcDir '%VCDIR%'
echo.
echo  [..] Installing the community launcher files and the Visual C++ 2005 runtime.
echo       Windows asks for administrator rights: press Yes.
del "%TEMP%\fear-setup.log" >nul 2>&1
powershell -NoProfile -ExecutionPolicy Bypass -Command "Start-Process powershell -Verb RunAs -Wait -ArgumentList ('-NoProfile -ExecutionPolicy Bypass -File \"' + $env:RUNPS + '\"')"
if not exist "%TEMP%\fear-setup.log" goto :helper_refused
type "%TEMP%\fear-setup.log"
"%SystemRoot%\System32\find.exe" "DONE" "%TEMP%\fear-setup.log" >nul
if errorlevel 1 goto :helper_failed
echo       If Steam showed "Installing..." forever: close Steam completely
echo       with Steam - Exit, start it again, and press Play.
goto :files_end
:kit_missing
echo  [x] setup-helper.ps1 or the game-files folder is missing next to this file.
echo      Extract the WHOLE zip to a folder first, then run the .bat from there.
goto :end
:helper_refused
echo  [x] The installer did not run - administrator rights were refused.
echo      Run this file again and press Yes, or copy the contents of the game-files
echo      folder into the game folder by hand - see READ ME FIRST.txt.
goto :end
:helper_failed
echo  [x] Something went wrong - see the lines above.
goto :end
:files_end

rem --- 4. desktop shortcut that always goes through Steam -------------------------
set "LNK=%USERPROFILE%\Desktop\F.E.A.R. Online.url"
> "%LNK%" echo [InternetShortcut]
>> "%LNK%" echo URL=steam://rungameid/%APPID%
if exist "!GAMEDIR!\fearonline_install.ico" >> "%LNK%" echo IconFile=!GAMEDIR!\fearonline_install.ico
if exist "!GAMEDIR!\fearonline_install.ico" >> "%LNK%" echo IconIndex=0
echo  [ok] Desktop shortcut "F.E.A.R. Online" made. ALWAYS start the game with it
echo       or with Play in Steam, never with Launcher.exe directly: opened
echo       directly, the login fails with "Failed to connect the login server".

rem --- 5. play -----------------------------------------------------------------
echo.
echo  [..] Starting F.E.A.R. Online through Steam. The first time, the launcher
echo       downloads the server's updates: let it finish, then press Start.
start "" "steam://rungameid/%APPID%"
echo.
echo  Problems? See "READ ME FIRST.txt" in this folder.
goto :end

rem ---------------------------------------------------------------------------
:findgame
set "GAMEDIR="
set "LIBS="
set "VDF=%STEAMDIR%\steamapps\libraryfolders.vdf"
if not exist "%VDF%" goto :findgame_scan
for /f "usebackq tokens=1,*" %%A in (`findstr /i /c:"\"path\"" "%VDF%"`) do (
  set "P=%%~B"
  set "P=!P:\\=\!"
  set LIBS=!LIBS! "!P!"
)
:findgame_scan
for %%L in ("%STEAMDIR%" !LIBS!) do if exist "%%~L\steamapps\common\FEAR Online\Launcher.exe" set "GAMEDIR=%%~L\steamapps\common\FEAR Online"
exit /b 0

:end
echo.
echo  Press any key to close this window.
pause >nul
endlocal
