@echo off
setlocal
title LLMR - API key tests
if not exist "%~dp0bin\llmr.exe" (
    echo Build LLMR first. See README.md for the Go build command.
    pause
    exit /b 1
)
if not defined LOCALAPPDATA (
    echo LLMR needs your Windows local app data folder for this test profile.
    pause
    exit /b 1
)
echo In Chat, choose Providers and select your provider.
echo Review the hosted data policy, then sign in or enter a key in the masked field.
echo Leave Remember unchecked for temporary access. Listing models sends no prompt.
echo Sending a message or verifying a gateway model may incur charges.
echo.
echo Keep this window open during tests. Ctrl+C stops LLMR and clears
echo temporary keys. Connection names and model settings stay on this PC.
echo.
"%~dp0bin\llmr.exe" start -dir "%LOCALAPPDATA%\LLMR\KeyTests" -port 0 -chat
if errorlevel 1 pause
