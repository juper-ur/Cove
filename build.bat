@echo off
setlocal
rem Thin wrapper so the one-click build script can run from cmd.exe or by double-click.
rem All logic lives in build.ps1; arguments are passed through unchanged.
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build.ps1" %*
set "EXITCODE=%ERRORLEVEL%"
if not "%EXITCODE%"=="0" (
    echo Build failed with exit code %EXITCODE%.
)
exit /b %EXITCODE%
