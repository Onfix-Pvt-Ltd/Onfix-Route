@echo off
setlocal
title LLMR - Native Agents
if not exist "%~dp0bin\llmr.exe" (
    echo Build LLMR first. See README.md for the Go build command.
    pause
    exit /b 1
)
"%~dp0bin\llmr.exe" start -port 0 -agents
if errorlevel 1 pause
