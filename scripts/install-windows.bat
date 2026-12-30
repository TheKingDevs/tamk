@echo off
REM =============================================================================
REM T.A.M.K - Toolkit for Android Management and Compilation - Windows Installer
REM Supports: Windows 10/11 (x64)
REM
REM Installs the single self-contained binary into
REM %LocalAppData%\Programs\tamk and adds that directory to the user
REM PATH. No assets are deployed and no TAMK_HOME variable is set:
REM templates and the library catalog are embedded in the binary, and
REM per-user state lives in %USERPROFILE%\.tamk.
REM =============================================================================

setlocal enabledelayedexpansion

REM Same version derivation as the shell installers: git describe
REM of this checkout, with the version in code as the fallback.
set VERSION=1.0.0
where git >nul 2>&1
if %ERRORLEVEL% EQU 0 (
    for /f "delims=" %%v in ('git -C "%~dp0.." describe --tags --always --dirty 2^>nul') do set VERSION=%%v
    if "!VERSION:~0,1!"=="v" set VERSION=!VERSION:~1!
)
set INSTALL_DIR=%LocalAppData%\Programs\tamk
set STATE_DIR=%USERPROFILE%\.tamk

echo.
echo ========================================
echo  T.A.M.K Installer v%VERSION%
echo  Windows (x64)
echo ========================================
echo.

REM Check Go
where go >nul 2>&1
if %ERRORLEVEL% NEQ 0 (
    echo [ERROR] Go not found
    echo   Download from: https://go.dev/dl/
    echo   Then run this installer again
    exit /b 1
)
REM Fail early when Go is older than go.mod requires.
for /f "tokens=2" %%v in ('findstr /b "go " "%~dp0..\go.mod"') do set MIN_GO=%%v
for /f "tokens=3" %%v in ('go version') do set GO_VER=%%v
set GO_VER=%GO_VER:go=%
powershell -NoProfile -Command "try { if ([version]'%GO_VER%' -lt [version]'%MIN_GO%') { exit 1 } } catch { exit 0 }"
if %ERRORLEVEL% NEQ 0 (
    echo [ERROR] Go %GO_VER% is too old: tamk needs Go %MIN_GO% or newer ^(see go.mod^)
    echo   Download from: https://go.dev/dl/
    echo   Then run this installer again
    exit /b 1
)
echo [OK] Go %GO_VER% found ^(needs %MIN_GO%+^)

if not exist "%INSTALL_DIR%" mkdir "%INSTALL_DIR%"

REM Build to a staging name first so a failed build never leaves a
REM truncated tamk.exe on the PATH, then replace the installed binary.
echo.
echo Building T.A.M.K v%VERSION%...
set CGO_ENABLED=0
pushd "%~dp0.."
go build -trimpath -ldflags="-s -w -X 'github.com/TheKingDevs/tamk/internal/config.Version=%VERSION%'" -o "%INSTALL_DIR%\tamk.exe.new" .\cmd\tamk
set BUILD_RC=%ERRORLEVEL%
popd
if %BUILD_RC% NEQ 0 (
    echo [ERROR] Build failed
    if exist "%INSTALL_DIR%\tamk.exe.new" del /q "%INSTALL_DIR%\tamk.exe.new"
    exit /b 1
)
move /y "%INSTALL_DIR%\tamk.exe.new" "%INSTALL_DIR%\tamk.exe" >nul
if %ERRORLEVEL% NEQ 0 (
    echo [ERROR] Could not replace %INSTALL_DIR%\tamk.exe - is tamk running?
    exit /b 1
)
echo [OK] Binary installed at %INSTALL_DIR%\tamk.exe

REM Older installers deployed templates and the catalog into the state
REM directory. Those files are now user overrides and keep winning
REM over the embedded assets; warn, but never delete them.
if exist "%STATE_DIR%\templates" (
    echo [WARN] %STATE_DIR%\templates exists: those files are template overrides and win over the embedded templates.
    echo [WARN] If you did not customize them, delete that directory to use the embedded templates.
)
if exist "%STATE_DIR%\libs\libraries.json" (
    echo [WARN] %STATE_DIR%\libs\libraries.json overrides the embedded library catalog.
    echo [WARN] If you did not customize it, delete that file to use the embedded catalog.
)
if exist "%STATE_DIR%\bin\tamk.exe" (
    echo [WARN] An older copy exists at %STATE_DIR%\bin\tamk.exe; the global binary above replaces it.
)

REM Add the install directory to the user PATH exactly once. Reading
REM and writing the user value through PowerShell avoids the setx
REM truncation and session-PATH duplication of the old installer.
powershell -NoProfile -Command "$dir = '%INSTALL_DIR%'; $path = [Environment]::GetEnvironmentVariable('Path', 'User'); if (($path -split ';') -notcontains $dir) { [Environment]::SetEnvironmentVariable('Path', ($path.TrimEnd(';') + ';' + $dir).TrimStart(';'), 'User') }"
if %ERRORLEVEL% EQU 0 (
    echo [OK] PATH configured - open a new terminal to use tamk
) else (
    echo [WARN] Could not update the user PATH; add %INSTALL_DIR% to it manually
)

echo.
echo ========================================
echo  INSTALLATION COMPLETE
echo ========================================
echo.
echo   Next steps:
echo     tamk setup     Build tools + debug keystore
echo     tamk create    Create a project
echo     tamk build     Build APK
echo.
echo   https://github.com/TheKingDevs/tamk
echo.

endlocal
