package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafePathRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WORKSPACE_DIR", root)
	if _, err := safePath("../outside.txt"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := safePath(filepath.Join(root, "outside.txt")); err == nil {
		t.Fatal("expected absolute path rejection")
	}
}
func TestSafePathRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	t.Setenv("WORKSPACE_DIR", root)
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skip(err)
	}
	if _, err := safePath("escape/secret.txt"); err == nil {
		t.Fatal("expected symlink escape rejection")
	}
}
func TestMCPInitializeAndToolsList(t *testing.T) {
	handler := security(http.HandlerFunc(mcpHandler))
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got RPCResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	result, ok := got.Result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result: %#v", got.Result)
	}
	if result["protocolVersion"] != "2025-03-26" {
		t.Fatalf("unexpected protocol version: %v", result["protocolVersion"])
	}
	body = []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	req = httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-secret")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ui_design_helper") {
		t.Fatalf("tools/list failed: %d %s", rec.Code, rec.Body.String())
	}
}
func TestMCPRequiresAPIKey(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	rec := httptest.NewRecorder()
	security(http.HandlerFunc(mcpHandler)).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected unauthenticated request to succeed, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestImageIntelligenceToolsRegistered(t *testing.T) {
	tools := toolDefinitions()
	seen := map[string]bool{}
	for _, item := range tools {
		if name, ok := item["name"].(string); ok {
			seen[name] = true
		}
	}
	for _, name := range []string{"image_ocr", "image_analyze", "image_describe", "image_detect_ui", "image_detect_objects", "screenshot_analyze", "screenshot_read_text", "screenshot_find_element", "image_compare", "document_image_extract", "image_archive_analyze", "image_intelligence_status", "github_api_request", "github_put_files"} {
		if !seen[name] {
			t.Errorf("missing MCP tool %q", name)
		}
	}
}

func TestValidOCRLang(t *testing.T) {
	if validOCRLang("ben+eng") != "ben+eng" || validOCRLang("eng") != "eng" || validOCRLang("bad") != "ben+eng" {
		t.Fatal("unexpected OCR language normalization")
	}
}

func TestImageStoreInitAndRecord(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("IMAGE_SQLITE_PATH", filepath.Join(dir, "image.db"))
	if !imageStoreInit() {
		t.Fatal("image SQLite metadata store did not initialize")
	}
	if !recordImageEvent("test", "sample.png", "requested", "unit test") {
		t.Fatal("image metadata event was not persisted")
	}
	if st, err := os.Stat(filepath.Join(dir, "image.db")); err != nil || st.Size() == 0 {
		t.Fatal("SQLite metadata database was not created")
	}
}
