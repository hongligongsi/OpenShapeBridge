@echo off
rem ============================================================
rem  OpenShapeBridge / OpenShapeBridge STP launcher (ASCII-only wrapper)
rem  Usage: start-openshapebridge.bat [port]
rem  All real logic lives in scripts\start-openshapebridge.ps1 (UTF-8).
rem ============================================================
chcp 65001 >nul
cd /d "%~dp0"

where powershell >nul 2>nul
if errorlevel 1 (
  echo [ERROR] Windows PowerShell not found. Please run go-backend\dist\OpenShapeBridge.exe directly.
  pause
  exit /b 1
)

if "%~1"=="" (
  powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\start-openshapebridge.ps1"
) else (
  powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\start-openshapebridge.ps1" -Port %~1
)
exit /b %ERRORLEVEL%
