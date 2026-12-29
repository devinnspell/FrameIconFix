@echo off
set APP=%~dp0frameiconfix\bin\win64\FrameIconFix.exe
if not exist "%APP%" (
  echo Extract the whole zip to a folder first, then run this again.
  pause
  exit /b 1
)
start "" "%APP%" --driver-install
