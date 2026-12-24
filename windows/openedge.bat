@echo off
setlocal
rem  The console must show the accents of the names in the output.
chcp 65001 >nul
cd /d "%~dp0.."

rem  OpenEdge: management script for Windows.
rem  Usage:  openedge.bat [start|stop|restart|logs|status|backup|backup-full|restore|update|rollback|clean]
rem          Double-click to open the menu.
rem
rem  backup, restore and update run the same scripts as on Linux (scripts\*.sh)
rem  with the bash of Git for Windows. See windows\README.md.

if "%~1"=="" goto :menu
call :run %*
exit /b %errorlevel%

:run
if /i "%~1"=="start"       goto :do_start
if /i "%~1"=="stop"        goto :do_stop
if /i "%~1"=="restart"     goto :do_restart
if /i "%~1"=="logs"        goto :do_logs
if /i "%~1"=="status"      goto :do_status
if /i "%~1"=="backup"      goto :do_backup
if /i "%~1"=="backup-full" goto :do_backup_full
if /i "%~1"=="restore"     goto :do_restore
if /i "%~1"=="update"      goto :do_update
if /i "%~1"=="rollback"    goto :do_rollback
if /i "%~1"=="clean"       goto :do_clean
echo Unknown command: %~1
echo Usage: openedge.bat [start^|stop^|restart^|logs^|status^|backup^|backup-full^|restore^|update^|rollback^|clean]
exit /b 1

:menu
cls
echo.
echo   OpenEdge
echo   --------------------------------------------
echo    1. Start         (build and start everything)
echo    2. Stop
echo    3. Restart
echo    4. Logs          (live, Ctrl+C to leave)
echo    5. Status
echo    6. Backup        (database)
echo    7. Full backup   (everything, encrypted, to rebuild the PC)
echo    8. Restore       (the database, from a backup)
echo    9. Update        (with a backup first)
echo   10. Clean         (WARNING: deletes all data)
echo    0. Exit
echo.
set "choice="
set /p "choice=  Select [0-10]: "
if "%choice%"=="1" call :do_start
if "%choice%"=="2" call :do_stop
if "%choice%"=="3" call :do_restart
if "%choice%"=="4" call :do_logs
if "%choice%"=="5" call :do_status
if "%choice%"=="6" call :do_backup
if "%choice%"=="7" call :do_backup_full
if "%choice%"=="8" call :do_restore
if "%choice%"=="9" call :do_update
if "%choice%"=="10" call :do_clean
if "%choice%"=="0" exit /b 0
echo.
pause
goto :menu

:check_docker
docker info >nul 2>&1
if errorlevel 1 (
    echo  ERROR: Docker is not running. Start Docker Desktop and try again.
    exit /b 1
)
docker compose version >nul 2>&1
if errorlevel 1 (
    echo  ERROR: this Docker has no "docker compose". Update Docker Desktop.
    exit /b 1
)
exit /b 0

:setup_env
powershell -NoProfile -ExecutionPolicy Bypass -File "windows\setup-env.ps1"
exit /b %errorlevel%

rem  Not the "bash" of the PATH: that one can be WSL, with other paths and another Docker.
:find_bash
set "GIT_BASH="
for /f "delims=" %%i in ('where git 2^>nul') do if not defined GIT_BASH if exist "%%~dpi..\bin\bash.exe" set "GIT_BASH=%%~dpi..\bin\bash.exe"
if not defined GIT_BASH if exist "%ProgramFiles%\Git\bin\bash.exe" set "GIT_BASH=%ProgramFiles%\Git\bin\bash.exe"
if not defined GIT_BASH (
    echo  ERROR: this needs Git for Windows ^(https://git-scm.com/download/win^), which brings bash.
    exit /b 1
)
rem  Paths inside the containers must reach Docker as they are written.
set "MSYS_NO_PATHCONV=1"
exit /b 0

:do_start
call :check_docker || exit /b 1
echo  [1/3] Settings...
call :setup_env || exit /b 1
echo  [2/3] Building the images (the first time takes several minutes)...
docker compose --profile drivers build
if errorlevel 1 (
    echo  ERROR: the build failed. Look at the output above.
    exit /b 1
)
echo  [3/3] Starting...
docker compose up -d
if errorlevel 1 (
    echo  ERROR: the services did not start.
    exit /b 1
)
echo.
echo  OpenEdge is running.
echo    Web UI:   http://localhost:3000
echo    Core API: http://localhost:8081
echo    Login:    admin, with the password that .env has here (first start only):
findstr /b "OPENEDGE_INITIAL_ADMIN_PASSWORD=" .env
exit /b 0

:do_stop
call :check_docker || exit /b 1
docker compose down
exit /b %errorlevel%

:do_restart
call :check_docker || exit /b 1
docker compose down
docker compose up -d
exit /b %errorlevel%

:do_logs
docker compose logs -f --tail 200
exit /b 0

:do_status
docker compose ps
exit /b %errorlevel%

:do_backup
call :check_docker || exit /b 1
call :find_bash || exit /b 1
"%GIT_BASH%" ./scripts/backup.sh
exit /b %errorlevel%

:do_backup_full
call :check_docker || exit /b 1
call :find_bash || exit /b 1
"%GIT_BASH%" ./scripts/backup-full.sh
exit /b %errorlevel%

:do_restore
call :check_docker || exit /b 1
call :find_bash || exit /b 1
"%GIT_BASH%" ./scripts/restore.sh --list
set "file=%~2"
if not defined file set /p "file=  Backup to restore (the file name): "
if not defined file exit /b 1
echo  The database of this PC is replaced by that backup. The current one is kept aside.
set "confirm="
set /p "confirm=  Type YES to confirm: "
if not "%confirm%"=="YES" (
    echo  Nothing was done.
    exit /b 0
)
"%GIT_BASH%" ./scripts/restore.sh "%file%" --yes-i-have-a-recent-backup
exit /b %errorlevel%

:do_update
call :check_docker || exit /b 1
call :find_bash || exit /b 1
"%GIT_BASH%" ./scripts/update-onprem.sh
exit /b %errorlevel%

:do_rollback
call :check_docker || exit /b 1
call :find_bash || exit /b 1
"%GIT_BASH%" ./scripts/update-onprem.sh --rollback
exit /b %errorlevel%

:do_clean
call :check_docker || exit /b 1
echo.
echo  WARNING: this DELETES ALL DATA: database, history, alarms, and the backups
echo  made from the web page. It cannot be undone.
set "confirm="
set /p "confirm=  Type YES to confirm: "
if not "%confirm%"=="YES" (
    echo  Nothing was done.
    exit /b 0
)
docker compose down -v
exit /b %errorlevel%
