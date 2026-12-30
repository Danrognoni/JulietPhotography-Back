package service

import (
	"testing"
	"time"

	"github.com/julietamarateo/photography-backend/internal/config"
)

func TestJWTCompatibilityAndHS384DefaultKey(t *testing.T) {
	// Default 64-char Base64 secret decodes to 48 bytes -> HS384 (matching JJWT Keys.hmacShaKeyFor)
	secret := "5367566B59703373367639792F423F4528482B4D6251655468576D5A71347437"
	keyBytes := config.DecodeJWTKey(secret)
	if len(keyBytes) != 48 {
		t.Fatalf("expected 48 decoded bytes for JJWT parity, got %d", len(keyBytes))
	}

	cfg := &config.Config{
		JWTKeyBytes:   keyBytes,
		JWTExpiration: time.Hour,
	}
	svc := NewAuthService(nil, cfg)

	tok, err := svc.GenerateToken("julietamarateo4@gmail.com", "ROLE_ADMIN")
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	claims, err := svc.ValidateToken(tok)
	if err != nil {
		t.Fatalf("ValidateToken failed: %v", err)
	}
	if claims.Subject != "julietamarateo4@gmail.com" || claims.Role != "ROLE_ADMIN" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestCloudinaryHelpers(t *testing.T) {
	raw := "https://res.cloudinary.com/xsfcv0a8/image/upload/v1788912387/site/hgfjbhijsam2hf78i3bb.jpg"
	thumb := GetThumbnailURL(raw)
	expectedThumb := "https://res.cloudinary.com/xsfcv0a8/image/upload/c_scale,w_480,q_auto,f_auto/v1788912387/site/hgfjbhijsam2hf78i3bb.jpg"
	if thumb != expectedThumb {
		t.Fatalf("expected %s, got %s", expectedThumb, thumb)
	}
	// Idempotent
	if GetThumbnailURL(thumb) != expectedThumb {
		t.Fatalf("GetThumbnailURL not idempotent")
	}

	pubID := ExtractCloudinaryPublicID(thumb)
	if pubID != "site/hgfjbhijsam2hf78i3bb" {
		t.Fatalf("expected publicId site/hgfjbhijsam2hf78i3bb, got %s", pubID)
	}
}
