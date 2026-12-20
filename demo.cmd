@echo off
setlocal
cd /d "%~dp0"
if not exist "backend\deploy\.env.demo" (
  docker run --rm -v "%cd%\backend\deploy:/deploy" node:22-alpine node /deploy/demo/init.mjs
  if errorlevel 1 (
    pause
    exit /b 1
  )
)
docker compose up -d --build
if errorlevel 1 (
  docker compose logs --tail 20 clips seed refresh
  pause
  exit /b 1
)
start "" "http://localhost:8188"
