package httpserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestWallpaperComesFromTheDataDir(t *testing.T) {
	dir := t.TempDir()
	serve := wallpaperHandler(dir)
	rec := httptest.NewRecorder()
	serve(rec, httptest.NewRequest(http.MethodGet, "/wallpaper", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("without a file: %d", rec.Code)
	}
	if err := os.WriteFile(filepath.Join(dir, "wallpaper.webp"), []byte("RIFF....WEBP"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	serve(rec, httptest.NewRequest(http.MethodGet, "/wallpaper", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" || rec.Body.String() != "RIFF....WEBP" {
		t.Fatalf("with a file: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	rec = httptest.NewRecorder()
	wallpaperHandler("")(rec, httptest.NewRequest(http.MethodGet, "/wallpaper", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("no data dir: %d", rec.Code)
	}
}
