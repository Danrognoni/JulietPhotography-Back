package handler

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type HealthHandler struct {
	uploadDir string
}

func NewHealthHandler(uploadDir string) *HealthHandler {
	return &HealthHandler{uploadDir: uploadDir}
}

func (h *HealthHandler) Health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("OK"))
}

func (h *HealthHandler) Ping(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	accept := strings.ToLower(r.Header.Get("Accept"))
	if strings.Contains(accept, "text/plain") && !strings.Contains(accept, "application/json") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("pong"))
		}
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(`{"status":"UP","message":"pong"}`))
	}
}

func (h *HealthHandler) ServeUploads() http.Handler {
	dir := h.uploadDir
	if strings.TrimSpace(dir) == "" {
		dir = "uploads"
	}
	_ = os.MkdirAll(dir, 0o755)
	absDir, _ := filepath.Abs(dir)
	fs := http.StripPrefix("/uploads/", http.FileServer(http.Dir(absDir)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=31536000, public, immutable")
		fs.ServeHTTP(w, r)
	})
}
