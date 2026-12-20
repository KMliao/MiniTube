#!/bin/sh
set -eu
cd "$(dirname "$0")"
if [ ! -f backend/deploy/.env.demo ]; then
  docker run --rm -u "$(id -u):$(id -g)" -v "$PWD/backend/deploy:/deploy" node:22-alpine node /deploy/demo/init.mjs
fi
docker compose up -d --build
echo 'MiniTube: http://localhost:8188'
