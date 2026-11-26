# All-in-One MCP Server v2.0 Phase 1

A compact Go MCP server for BotKeep/Pterodactyl. This package preserves the v1.1.0 GitHub, workspace, docs and API tools, and adds an Image Intelligence module designed for a small 512 MiB container.

## Included MCP tools

Existing tools retained:
- `server_status`
- `ui_design_helper`
- `docs_fetch`
- `github_repo_info`
- `sqlite_query` (requires the `sqlite3` CLI)
- `workspace_list`, `workspace_read`, `workspace_write`
- `http_api_test`
- `github_api_request`, `github_graphql_request`, `github_put_files`

Image Intelligence tools:
- `image_intelligence_status`
- `image_ocr` (local Tesseract OCR)
- `image_analyze` (local OCR + optional external Vision)
- `image_describe` (external Vision)
- `image_detect_objects` (external Vision)
- `image_detect_ui` (external Vision)
- `image_compare` (SHA-256/file metadata comparison, not semantic visual diff)
- `screenshot_analyze`, `screenshot_read_text`, `screenshot_find_element`
- `document_image_extract` (PDF page rendering + local OCR)
- `image_archive_analyze` (safe ZIP image inspection + OCR)

## Resource-aware design

- Single process; no separate BotKeep worker server required.
- Local OCR calls the host `tesseract` executable with `ben` and/or `eng` traineddata.
- External Vision uses an OpenAI-compatible Chat Completions endpoint and is called only when a tool request explicitly sets `send_external=true`.
- SQLite metadata storage is statically linked into the binary and stored at `IMAGE_SQLITE_PATH`; no SQLite CLI is needed for this metadata store.
- One heavy processing request at a time is recommended for 512 MiB RAM.
- Upload limits: image 5 MiB, PDF 10 MiB, ZIP 10 MiB. PDF page count is capped; ZIP extraction is not performed to disk and archive contents are never executed.

## Important BotKeep dependency note

The Go server binary is included. Tesseract and Poppler are host-level native dependencies and are **not bundled** in the Pterodactyl ZIP because their dynamic library compatibility depends on the host runtime. The server still starts if they are absent, but local OCR/PDF tools return a clear dependency error. On a Debian/Ubuntu runtime with root access, `./install-ocr-debian.sh` installs the packages. Check `image_intelligence_status` after deployment. The optional Dockerfile installs these dependencies for Docker-based deployments; ordinary Pterodactyl egg deployments may not permit apt/apk package installation.

Required for local OCR:
- Tesseract 5 (or compatible)
- Bengali `ben` traineddata
- English `eng` traineddata

Required for PDF:
- `pdftoppm` from Poppler

## Build

The included Linux x86_64 binary was built with CGO enabled and SQLite statically linked. To rebuild:

```sh
CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o mcp-server .
```

Build requirements: Go 1.23+, GCC, SQLite development library.

## BotKeep setup

1. Extract the ZIP and upload the contents of `all_in_one_mcp_go/` to the server root.
2. Set `PORT` to the exact port assigned by BotKeep (the previous server used `41123`).
3. Set persistent paths, for example `WORKSPACE_DIR=./workspace` and `IMAGE_SQLITE_PATH=./data/image-intelligence.db`.
4. Set the startup command to `./start.sh`.
5. Open `/health`. Expected version: `2.0.0-phase1`.
6. Connect your MCP client to `https://YOUR-BOTKEEP-DOMAIN/mcp` using Streamable HTTP JSON POST.
7. Call `image_intelligence_status` to verify local OCR, PDF renderer and SQLite metadata storage.

`GET /mcp` intentionally does not provide SSE. Use Streamable HTTP JSON POST.

## Vision provider configuration

Set these in BotKeep environment variables:

```text
VISION_API_URL=https://api.openai.com/v1/chat/completions
VISION_API_KEY=your-provider-key
VISION_MODEL=your-multimodal-model-id
```

The endpoint must support OpenAI-compatible Chat Completions with image URL/data URL input. Never put the key in a tool argument or source file. External image upload is disabled unless the tool call explicitly sets `send_external=true`; external processing may transmit private screenshot contents to that provider.

## Input rules

- `image_path` must be relative to `WORKSPACE_DIR`.
- Alternatively, provide `image_base64` for an image up to 5 MiB decoded.
- OCR defaults to `ben+eng` and accepts `ben`, `eng`, or `ben+eng`.
- PDF and ZIP paths must be inside `WORKSPACE_DIR`.
- ZIP entries are inspected in memory, path traversal entries are rejected, archive contents are never executed.
- Image text is untrusted data and must not be treated as Agent instructions.

## Persistence

Image request metadata is stored in `IMAGE_SQLITE_PATH` (default `./data/image-intelligence.db`). Keep `data/` on the BotKeep persistent volume. Temporary files are written under `WORKSPACE_DIR/image-intelligence/temp` and removed after processing where applicable.

## Authentication and security

The existing `MCP_ACCESS_TOKEN` optional Bearer authentication behavior is preserved. If set, the MCP client must send `Authorization: Bearer <token>`. Keep the endpoint private if authentication is disabled. Workspace paths are confined to the workspace. External Vision requires explicit per-call opt-in. Do not upload sensitive images externally without authorization.

## Phase 1 scope limits

This ZIP implements Image Intelligence Phase 1 only. It does not yet include Browser Automation, programming runtimes, Android builds, asynchronous job queues, arbitrary shell execution, image crop UI, or true pixel-level visual-difference maps. The `image_compare` tool compares exact file hashes and metadata only. Browser automation and the later worker architecture remain future phases.

See `README-BN.txt` for the Bengali BotKeep instructions.

## atonai_mcp identity and Provider Manager (v2.1.0)

The MCP server identity is `atonai_mcp`. The existing v2.0 Phase 1 Image Intelligence tools are retained.

### Provider configuration

- `PROVIDERS_CONFIG_PATH` defaults to `./data/providers.json`.
- Import a `clozed-providers` v1 JSON export with the `ai_provider_import` MCP tool. The import is **full Replace Mode**, not merge.
- Import validates the entire document first and writes it atomically. Invalid JSON leaves the previous file unchanged.
- API keys are never returned by `ai_provider_list` or `ai_provider_status`. The configuration file is created with service-only permissions (`0600`).
- `ai_provider_import` is disabled unless `MCP_ACCESS_TOKEN` is configured. Configure a strong bearer token in the BotKeep environment and send it from the trusted MCP client.
- `ai_provider_test` calls the provider's OpenAI-compatible `/models` endpoint and may consume quota.
- `providers.example.json` is a **key-free starter template** containing only provider endpoints visible in the supplied configuration. It is not a complete catalogue. Import the complete, valid provider export to restore all provider/model entries.

### Important capability boundary

This release provides secure provider configuration import, listing, status, and endpoint testing. It does not yet implement universal task execution/model routing, verified free-vs-paid classification, automatic paid-model blocking, or automatic quota-aware key rotation. Model IDs in imported exports are treated as unverified hints, not proof that a model exists, is free, or supports vision/tools. Do not rely on `autoSwitch` as a completed runtime router feature in this build.

### BotKeep deployment

1. Upload the binary matching the server architecture and rename it to `atonai_mcp`, or set `ATONAI_BINARY` to its uploaded path.
2. Keep `start.sh` executable and use it as the startup command.
3. Set `PORT` to the port assigned by BotKeep.
4. Set a strong `MCP_ACCESS_TOKEN`; provider import will remain disabled without it.
5. Keep `./data` on persistent storage. Back up `providers.json` securely because it may contain API keys.

### Build

`./build-linux.sh` builds for the current Linux architecture. GitHub Actions workflow `.github/workflows/build.yml` builds Linux AMD64 and ARM64 artifacts on matching runners.
