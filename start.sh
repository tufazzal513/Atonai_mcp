#!/bin/sh
set -eu
: "${PORT:=8080}"
: "${WORKSPACE_DIR:=./workspace}"
: "${SQLITE_PATH:=./data/app.db}"
: "${IMAGE_SQLITE_PATH:=./data/image-intelligence.db}"
mkdir -p "$WORKSPACE_DIR" "$(dirname "$SQLITE_PATH")" "$(dirname "$IMAGE_SQLITE_PATH")"
if ! command -v "${TESSERACT_BIN:-tesseract}" >/dev/null 2>&1; then
  echo "WARNING: Tesseract not found. MCP will start, but local OCR tools will return an install-required error."
else
  echo "Image OCR executable found: ${TESSERACT_BIN:-tesseract}"
fi
if ! command -v "${PDFTOPPM_BIN:-pdftoppm}" >/dev/null 2>&1; then
  echo "WARNING: pdftoppm not found. PDF page extraction is unavailable."
fi
exec "${ATONAI_BINARY:-./atonai_mcp}"
