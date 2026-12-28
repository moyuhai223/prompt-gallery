@echo off
setlocal EnableExtensions DisableDelayedExpansion
set "NoDefaultCurrentDirectoryInExePath=1"
set "PYAPP="
for %%P in (314 313 312 311 310) do (
  if not defined PYAPP if exist "%ProgramFiles%\Python%%P\python.exe" set "PYAPP=%ProgramFiles%\Python%%P\python.exe"
  if not defined PYAPP if exist "%LocalAppData%\Programs\Python\Python%%P\python.exe" set "PYAPP=%LocalAppData%\Programs\Python\Python%%P\python.exe"
  if not defined PYAPP if exist "%SystemDrive%\Python%%P\python.exe" set "PYAPP=%SystemDrive%\Python%%P\python.exe"
)
if not defined PYAPP (
  echo Python 3.10 to 3.14 not found. Please read README.txt.
  if /i not "%~1"=="--check" pause
  exit /b 1
)
if /i "%~1"=="--check" goto check
if not "%~1"=="" exit /b 2
"%PYAPP%" -I -B -X utf8 "%~dp0sign_offline.py"
set "rc=%errorlevel%"
if not "%rc%"=="0" pause
exit /b %rc%
:check
"%PYAPP%" -I -B -X utf8 "%~dp0sign_offline.py" --check
exit /b %errorlevel%
