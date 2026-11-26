package main

/*
#cgo LDFLAGS: -Wl,-Bstatic -lsqlite3 -Wl,-Bdynamic -lm
#include <sqlite3.h>
#include <stdlib.h>
static int image_store_init(const char *path) {
  sqlite3 *db = NULL;
  if (sqlite3_open(path, &db) != SQLITE_OK) { if (db) sqlite3_close(db); return 0; }
  const char *sql = "CREATE TABLE IF NOT EXISTS image_jobs (id INTEGER PRIMARY KEY AUTOINCREMENT, created_at TEXT NOT NULL, tool TEXT NOT NULL, input_name TEXT, status TEXT NOT NULL, detail TEXT);";
  char *err = NULL;
  int rc = sqlite3_exec(db, sql, NULL, NULL, &err);
  if (err) sqlite3_free(err);
  sqlite3_close(db);
  return rc == SQLITE_OK;
}
static int image_store_insert(const char *path, const char *created, const char *tool, const char *input, const char *status, const char *detail) {
  sqlite3 *db = NULL;
  if (sqlite3_open(path, &db) != SQLITE_OK) { if (db) sqlite3_close(db); return 0; }
  const char *sql = "INSERT INTO image_jobs(created_at,tool,input_name,status,detail) VALUES(?,?,?,?,?);";
  sqlite3_stmt *st = NULL;
  int rc = sqlite3_prepare_v2(db, sql, -1, &st, NULL);
  if (rc == SQLITE_OK) {
    sqlite3_bind_text(st, 1, created, -1, SQLITE_TRANSIENT);
    sqlite3_bind_text(st, 2, tool, -1, SQLITE_TRANSIENT);
    sqlite3_bind_text(st, 3, input, -1, SQLITE_TRANSIENT);
    sqlite3_bind_text(st, 4, status, -1, SQLITE_TRANSIENT);
    sqlite3_bind_text(st, 5, detail, -1, SQLITE_TRANSIENT);
    rc = sqlite3_step(st);
  }
  if (st) sqlite3_finalize(st);
  sqlite3_close(db);
  return rc == SQLITE_DONE;
}
*/
import "C"
import (
	"os"
	"path/filepath"
	"time"
	"unsafe"
)

func imageDBPath() string {
	p := env("IMAGE_SQLITE_PATH", "./data/image-intelligence.db")
	_ = os.MkdirAll(filepath.Dir(p), 0700)
	return p
}
func imageStoreInit() bool {
	p := C.CString(imageDBPath())
	defer C.free(unsafe.Pointer(p))
	return C.image_store_init(p) == 1
}
func recordImageEvent(tool, input, status, detail string) bool {
	p := C.CString(imageDBPath())
	defer C.free(unsafe.Pointer(p))
	c := C.CString(time.Now().UTC().Format(time.RFC3339))
	defer C.free(unsafe.Pointer(c))
	t := C.CString(tool)
	defer C.free(unsafe.Pointer(t))
	i := C.CString(input)
	defer C.free(unsafe.Pointer(i))
	s := C.CString(status)
	defer C.free(unsafe.Pointer(s))
	d := C.CString(detail)
	defer C.free(unsafe.Pointer(d))
	return C.image_store_insert(p, c, t, i, s, d) == 1
}
