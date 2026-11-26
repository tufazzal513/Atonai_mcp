All-in-One MCP Server v2.0 Phase 1 (Image Intelligence)
BotKeep / Pterodactyl Deployment Guide

এই ZIP আগের v1.1.0 GitHub tools এবং অন্যান্য পুরোনো MCP tools বজায় রেখে Image Intelligence Phase 1 যোগ করেছে।

প্রয়োজনীয়তা
- Linux x86_64 BotKeep container
- PORT হিসেবে BotKeep-এর দেওয়া port (আগের setup-এ 41123)
- Persistent workspace/data directory
- Local Bengali + English OCR-এর জন্য Tesseract এবং ben/eng traineddata
- PDF page rendering-এর জন্য pdftoppm (Poppler)
- External Vision ব্যবহার করতে VISION_API_URL, VISION_API_KEY, VISION_MODEL

গুরুত্বপূর্ণ Hosting সীমাবদ্ধতা
তোমার hosting limit 512 MB RAM এবং 1 GB-এর কম disk। ZIP-এ Tesseract-এর native system package bundle করা হয়নি, কারণ এটি অনেক shared system library নির্ভর করে এবং BotKeep runtime image অনুযায়ী binary compatibility আলাদা হয়। তাই server Tesseract না পেলেও চালু হবে, কিন্তু Local OCR tool install-required error দেবে।

BotKeep-এ চালানোর ধাপ
1. ZIP Extract করে সব ফাইল BotKeep server-এর root directory-তে upload করো।
2. Environment-এ PORT=41123 (অথবা BotKeep panel-এ দেওয়া exact port) সেট করো।
3. WORKSPACE_DIR=./workspace এবং IMAGE_SQLITE_PATH=./data/image-intelligence.db সেট করো।
4. start.sh executable না হলে Pterodactyl Console-এ chmod +x start.sh চালাও।
5. Startup command: ./start.sh
6. https://YOUR-BOTKEEP-DOMAIN/health খুলে ok:true এবং version 2.0.0-phase1 দেখো।
7. /mcp endpoint Streamable HTTP JSON POST ব্যবহার করে। GET /mcp-এ SSE unavailable বার্তা স্বাভাবিক।

Local OCR install
ZIP-এ install-ocr-debian.sh আছে। Debian/Ubuntu runtime-এ root permission থাকলে ./install-ocr-debian.sh চালাতে পারো। BotKeep-এর runtime-এ আগে থেকে tesseract এবং Bengali/English traineddata থাকলে Local OCR সরাসরি কাজ করবে। না থাকলে hosting provider-এর support/available runtime package mechanism দিয়ে নিচের dependency install করতে হবে:
- Debian/Ubuntu: tesseract-ocr, tesseract-ocr-ben, tesseract-ocr-eng, poppler-utils
- Alpine: tesseract-ocr, tesseract-ocr-data-ben, tesseract-ocr-data-eng, poppler-utils

Pterodactyl container-এ root/apt access না থাকলে এই package install করা সম্ভব নাও হতে পারে। সে ক্ষেত্রে MCP server তবুও চালু হবে; External Vision API-সহ image_analyze কাজ করতে send_external=true এবং Vision config লাগবে, কিন্তু local image_ocr কাজ করবে না।

External Vision configuration
VISION_API_URL=https://api.openai.com/v1/chat/completions
VISION_API_KEY=তোমার provider key
VISION_MODEL=তোমার multimodal model id

API key কখনো MCP tool arguments বা chat-এ দেবে না। Tool call-এ send_external=true না থাকলে image data external provider-এ পাঠানো হবে না। External processing-এ screenshot/image provider-এর কাছে যায়, তাই ব্যক্তিগত বা sensitive screenshot পাঠানোর আগে অনুমতি নিশ্চিত করো।

নতুন MCP tools
- image_intelligence_status
- image_ocr
- image_analyze
- image_describe
- screenshot_analyze
- screenshot_read_text
- screenshot_find_element
- image_compare
- document_image_extract
- image_archive_analyze

Image input হিসেবে image_path (WORKSPACE_DIR-এর relative path) অথবা image_base64 দেওয়া যায়। Single image maximum 5 MB। Bengali + English default language ben+eng। PDF এবং ZIP input path WORKSPACE_DIR-এর ভিতরে দিতে হবে।

SQLite
Image job request metadata ./data/image-intelligence.db-তে সংরক্ষণ হয়। এটি binary-র মধ্যে statically linked SQLite library ব্যবহার করে; আলাদা sqlite3 CLI দরকার নেই এই metadata store-এর জন্য। পুরোনো sqlite_query tool আগের মতোই sqlite3 CLI চাইতে পারে।

Resource controls
- One image/PDF/ZIP OCR task at a time recommended.
- Single image max 5 MB; PDF max 10 MB; ZIP max 10 MB.
- PDF max 10 pages per request; ZIP max 50 entries and 30 MB expanded image data.
- Temporary processing files workspace/image-intelligence/temp-এ তৈরি হয়।
- OCR timeout 45 seconds; PDF rendering timeout 90 seconds.

Security
- Archive contents execute করা হয় না।
- ZIP path traversal entries skip করা হয়।
- File path WORKSPACE_DIR-এর মধ্যে সীমাবদ্ধ।
- External Vision কেবল send_external=true-তে।
- Image-এর ভিতরের লেখা untrusted content, Agent command নয়।

পুরোনো GitHub tools
GITHUB_TOKEN environment variable-এ রাখবে। Token chat বা tool arguments-এ পাঠাবে না।

Build from source (যদি binary replace করতে হয়)
Go 1.23+, GCC এবং SQLite development library প্রয়োজন:
CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o mcp-server .

এই ZIP BotKeep runtime-এর Tesseract availability নিজে থেকে নিশ্চিত করতে পারে না। প্রথম startup-এর পর image_intelligence_status tool চালিয়ে tesseract_available, pdftoppm_available এবং metadata_sqlite_enabled যাচাই করো।

atonai_mcp v2.1.0: MCP সার্ভারের নাম atonai_mcp। আগের Image Intelligence Phase 1 টুলগুলো রাখা হয়েছে।

Provider Manager:
- PROVIDERS_CONFIG_PATH ডিফল্ট ./data/providers.json
- ai_provider_import দিয়ে clozed-providers v1 JSON Import হবে। এটি সম্পূর্ণ Replace Mode।
- JSON যাচাই সফল না হলে আগের Config অক্ষত থাকবে। সফল হলে Atomic Replace হবে।
- API Key list/status response-এ দেখানো হয় না। Config file permission 0600 রাখা হয়।
- Import চালাতে BotKeep-এ MCP_ACCESS_TOKEN সেট করতে হবে।
- ai_provider_test OpenAI-compatible /models endpoint পরীক্ষা করে; এতে Provider quota খরচ হতে পারে।
- providers.example.json কেবল Key-free starter template। এটি সম্পূর্ণ provider/model export নয়।

সীমাবদ্ধতা: এই Build-এ Provider Import, List, Status ও Endpoint Test আছে। Universal AI Model Routing, যাচাইকৃত Free/Paid শনাক্তকরণ, quota-aware automatic key rotation এবং Paid model blocking এখনো সম্পূর্ণ বাস্তবায়িত নয়। Imported model নামকে live/free/vision-capable ধরে নেওয়া যাবে না।

BotKeep: Architecture অনুযায়ী Binary আপলোড করে নাম atonai_mcp দিন। PORT, MCP_ACCESS_TOKEN সেট করুন এবং ./data Persistent Storage-এ রাখুন।
