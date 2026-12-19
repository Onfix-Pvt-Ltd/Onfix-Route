@echo off
setlocal
title LLMR - Claude token count only
python -I -S -B "%~dp0check_claude_key.py" --count
echo.
pause
