#!/bin/bash
set -e

cd "$(dirname "$0")"
rm -rf bin ai-bot-gateway.zip
mkdir -p bin

echo "Building ai-bot-gateway binaries..."
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "-s -w" -o bin/gateway-linux-amd64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "-s -w" -o bin/gateway-linux-arm64 .
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "-s -w" -o bin/gateway-darwin-arm64 .
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "-s -w" -o bin/gateway-win-amd64.exe .

echo "Packaging ai-bot-gateway.zip..."
zip -r ai-bot-gateway.zip manifest.json main.js style.css bin/
echo "Done: ai-bot-gateway.zip ($(du -h ai-bot-gateway.zip | cut -f1))"
