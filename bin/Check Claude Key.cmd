@echo off
setlocal
title LLMR - Check Claude API key
python -I -S -B "%~dp0check_claude_key.py"
echo.
pause
