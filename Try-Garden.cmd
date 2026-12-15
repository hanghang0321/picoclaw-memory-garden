@echo off
setlocal DisableDelayedExpansion
title PicoClaw Memory Garden
echo.
echo    PicoClaw  /  Memory Garden
echo    A tiny plant with two names
echo.
where.exe go.exe >nul 2>&1
if errorlevel 1 (
  echo Please install Go from https://go.dev/dl/ and try again.
  echo See go.mod for the minimum version.
  pause
  exit /b 1
)
pushd "%~dp0" || exit /b 1
set "PICOCLAW_CONFIG=%CD%\config\memory.example.json"
if not exist "%PICOCLAW_CONFIG%" goto fail
if not defined TEMP goto fail
set "PICOCLAW_HOME=%TEMP%\PicoClaw-Garden-%RANDOM%-%RANDOM%"
mkdir "%PICOCLAW_HOME%" || goto fail
mkdir "%PICOCLAW_HOME%\workspace" || goto fail
set "CGO_ENABLED=0"
set "GOWORK=off"
set "app=%PICOCLAW_HOME%\picoclaw.exe"
echo Building the demo. Go may download dependencies on the first run.
go.exe build -trimpath -tags goolm,stdjson -o "%app%" ./cmd/picoclaw || goto fail
echo.
echo    [1/4] Say hello to Pip.
"%app%" memory --workspace "%PICOCLAW_HOME%\workspace" --json add "My windowsill tomato plant is called Pip." --subject plant.name --session day1 >nul || goto fail
"%app%" memory --workspace "%PICOCLAW_HOME%\workspace" --json search "Pip" >"%PICOCLAW_HOME%\search.json" || goto fail
echo    [2/4] Next day, rename the plant to Poppy.
"%app%" memory --workspace "%PICOCLAW_HOME%\workspace" --json add "My windowsill tomato plant goes by Poppy now." --subject plant.name --session day2 >nul || goto fail
"%app%" memory --workspace "%PICOCLAW_HOME%\workspace" --json list --subject plant.name --status all >"%PICOCLAW_HOME%\names.json" || goto fail
echo    [3/4] Reopen the local database and check both names.
"%app%" memory --workspace "%PICOCLAW_HOME%\workspace" --json doctor >"%PICOCLAW_HOME%\health.json" || goto fail
powershell.exe -NoProfile -NonInteractive -Command "$ErrorActionPreference='Stop'; Set-Location -LiteralPath $env:PICOCLAW_HOME; $hits=Get-Content search.json -Raw | ConvertFrom-Json; $rows=Get-Content names.json -Raw | ConvertFrom-Json; $health=Get-Content health.json -Raw | ConvertFrom-Json; if (!$health.ok -or !($hits.content -match 'Pip') -or !($rows | Where-Object {$_.status -eq 'active' -and $_.content -match 'Poppy'}) -or !($rows | Where-Object {$_.status -eq 'superseded' -and $_.content -match 'Pip'})) { exit 1 }; $rows | Format-Table status,content -AutoSize" || goto fail
echo    Success! Poppy is current. Pip stays in the history.
echo.
echo    [4/4] One person, two ways to reply.
"%app%" memory --workspace "%PICOCLAW_HOME%\workspace" --json prefer - <"examples\memory\response-zh.txt" >nul || goto fail
"%app%" memory --workspace "%PICOCLAW_HOME%\workspace" --json style "How do Python generators work?" >"%PICOCLAW_HOME%\technical.json" || goto fail
"%app%" memory --workspace "%PICOCLAW_HOME%\workspace" --json style "Good morning!" >"%PICOCLAW_HOME%\chat.json" || goto fail
powershell.exe -NoProfile -NonInteractive -Command "$ErrorActionPreference='Stop'; Set-Location -LiteralPath $env:PICOCLAW_HOME; $tech=Get-Content -Encoding UTF8 technical.json -Raw | ConvertFrom-Json; $chat=Get-Content -Encoding UTF8 chat.json -Raw | ConvertFrom-Json; if ($tech.Scene -ne 'technical' -or $chat.Scene -ne 'casual' -or $tech.Text -eq $chat.Text) { exit 1 }; $tech,$chat | Format-Table Scene,Aspect,Text -AutoSize" || goto fail
echo    Python gets a detailed answer. Everyday chat stays short.
echo    Temporary demo files are in
echo    "%PICOCLAW_HOME%"
popd
if /i not "%~1"=="--test" pause
exit /b 0
:fail
echo.
echo Demo did not finish. Check Go, network access and the messages above.
popd
if /i not "%~1"=="--test" pause
exit /b 1
