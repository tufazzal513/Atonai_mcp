#!/bin/sh
set -eu
if [ "$(id -u)" -ne 0 ]; then
  echo "This installer needs root inside a Debian/Ubuntu environment. Pterodactyl users may not have package-install permission." >&2
  exit 1
fi
if ! command -v apt-get >/dev/null 2>&1; then
  echo "apt-get was not found. Use the package manager for your runtime image." >&2
  exit 1
fi
apt-get update
DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends tesseract-ocr tesseract-ocr-ben tesseract-ocr-eng poppler-utils
apt-get clean
rm -rf /var/lib/apt/lists/*
tesseract --list-langs
