@echo off
setlocal
title LLMR - Group Chat
if not exist "%~dp0bin\llmr.exe" (
    echo Build LLMR first. See README.md for the Go build command.
    pause
    exit /b 1
)
"%~dp0bin\llmr.exe" start -port 0 -groups
if errorlevel 1 pause
