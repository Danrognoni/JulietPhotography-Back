package handler

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/julietamarateo/photography-backend/internal/cache"
	"github.com/julietamarateo/photography-backend/internal/config"
	"github.com/julietamarateo/photography-backend/internal/middleware"
	"github.com/julietamarateo/photography-backend/internal/model"
	"github.com/julietamarateo/photography-backend/internal/service"
)

func TestHealthAndPingContract(t *testing.T) {
	cfg := &config.Config{
		UploadDir:      "uploads",
		JWTKeyBytes:    config.DecodeJWTKey("5367566B59703373367639792F423F4528482B4D6251655468576D5A71347437"),
		JWTExpiration:  time.Hour,
		AllowedOrigins: []string{"https://*.vercel.app", "http://localhost:*"},
	}
	r := NewRouter(nil, cache.New(time.Minute, 100), cfg)

	// 1. /api/health + Security Headers
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "OK" {
		t.Fatalf("expected 200 OK, got %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options DENY")
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("missing HSTS header on HTTPS")
	}

	// 2. /ping JSON + ETag 304
	req = httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("Origin", "https://juli-fotografia-front.vercel.app")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://juli-fotografia-front.vercel.app" {
		t.Fatalf("unexpected CORS origin: %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header")
	}

	// 3. Conditional 304
	req304 := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	r.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec304.Code)
	}

	// 4. Protected admin endpoint without token -> 401
	reqAuth := httptest.NewRequest(http.MethodPut, "/api/site-content", nil)
	recAuth := httptest.NewRecorder()
	r.ServeHTTP(recAuth, reqAuth)
	if recAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", recAuth.Code)
	}
}

func TestSecurityRateLimitAndHoneypot(t *testing.T) {
	cfg := &config.Config{
		UploadDir:      "uploads",
		JWTKeyBytes:    config.DecodeJWTKey("5367566B59703373367639792F423F4528482B4D6251655468576D5A71347437"),
		JWTExpiration:  time.Hour,
		AllowedOrigins: []string{"https://*.vercel.app"},
	}
	r := NewRouter(nil, cache.New(time.Minute, 100), cfg)

	// Brute-force login rate limit: burst 5 -> 6th request from same IP MUST return 429
	for i := 0; i < 6; i++ {
		body := bytes.NewBufferString(`{"email":"attacker@evil.com","password":"wrong"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("CF-Connecting-IP", "203.0.113.42")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if i < 5 && rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, rec.Code)
		}
		if i == 5 && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("attempt 6: expected 429 Too Many Requests, got %d", rec.Code)
		}
	}

	// Contact honeypot silently absorbs spam without hitting DB or Brevo
	spam := bytes.NewBufferString(`{"name":"Bot","email":"bot@spam.test","message":"buy now","website":"https://spam.link"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/contact", spam)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("CF-Connecting-IP", "203.0.113.99")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected honeypot 200 OK, got %d", rec.Code)
	}
}

func TestMagicBytesAndWebhookHMAC(t *testing.T) {
	// SVG / HTML script upload MUST be rejected
	svgPayload := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	if err := service.ValidateImageBytes(svgPayload); err == nil {
		t.Fatalf("expected SVG/XSS payload to be rejected")
	}

	// Valid PNG header MUST pass
	pngHeader := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	if err := service.ValidateImageBytes(pngHeader); err != nil {
		t.Fatalf("expected valid PNG header to pass, got %v", err)
	}

	// Mercado Pago HMAC webhook signature verification
	secret := "test-webhook-secret"
	mp := service.NewMercadoPagoService(nil, &config.Config{MPWebhookSecret: secret})
	manifest := "id:123456;request-id:req-abc;ts:1700000000;"
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(manifest))
	sig := "ts=1700000000,v1=" + hex.EncodeToString(mac.Sum(nil))

	if !mp.VerifyWebhookSignature(sig, "req-abc", "123456") {
		t.Fatalf("expected valid MP HMAC signature to verify")
	}
	if mp.VerifyWebhookSignature("ts=1700000000,v1=deadbeef", "req-abc", "123456") {
		t.Fatalf("expected forged MP HMAC signature to fail")
	}
}

func TestDTOJSONContractAndAliases(t *testing.T) {
	// ContactMessageDto must serialize "read" (matching Jackson boolean isRead)
	msg := model.ContactMessageDto{ID: 1, Name: "Ana", Email: "ana@test.com", Message: "Hola", Read: true}
	raw, _ := json.Marshal(msg)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m["read"] != true {
		t.Fatalf("expected JSON key 'read'=true, got %s", string(raw))
	}

	// AlbumLayoutDto alias parsing
	var layout model.AlbumLayoutDto
	if err := json.Unmarshal([]byte(`{"id":"paisajismo","x":10.5,"y_pos":20,"rotate":15,"zindex":5,"bgColor":"#f2ede4"}`), &layout); err != nil {
		t.Fatalf("unmarshal layout failed: %v", err)
	}
	if layout.XPos == nil || *layout.XPos != 10.5 || layout.YPos == nil || *layout.YPos != 20 ||
		layout.Rotation == nil || *layout.Rotation != 15 || layout.ZIndex == nil || *layout.ZIndex != 5 ||
		layout.BackgroundColor == nil || *layout.BackgroundColor != "#f2ede4" {
		t.Fatalf("unexpected parsed layout: %+v", layout)
	}

	// Origin wildcard matcher
	patterns := []string{"http://localhost:*", "https://*.vercel.app"}
	if !middleware.MatchOrigin("http://localhost:4321", patterns) {
		t.Fatalf("expected localhost wildcard match")
	}
	if !middleware.MatchOrigin("https://juli-preview-123.vercel.app", patterns) {
		t.Fatalf("expected vercel wildcard match")
	}
	if middleware.MatchOrigin("https://evil.example.com", patterns) {
		t.Fatalf("unexpected match for evil origin")
	}
}
