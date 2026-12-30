package middleware

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/julietamarateo/photography-backend/internal/service"
)

type ctxKey string

const userClaimsKey ctxKey = "userClaims"

func ClaimsFromContext(ctx context.Context) (*service.JWTClaims, bool) {
	c, ok := ctx.Value(userClaimsKey).(*service.JWTClaims)
	return c, ok
}

// CORS matches configured origin patterns (supporting wildcards like https://*.vercel.app or http://localhost:*)
// and echoes the concrete Origin header so Access-Control-Allow-Credentials: true works per spec.
func CORS(allowedPatterns []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin != "" && MatchOrigin(origin, allowedPatterns) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Add("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, PATCH, OPTIONS, HEAD")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, X-Requested-With, Origin, Access-Control-Request-Method, Access-Control-Request-Headers")
				w.Header().Set("Access-Control-Expose-Headers", "Authorization, Content-Disposition")
				w.Header().Set("Access-Control-Max-Age", "3600")
			}

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusOK)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func MatchOrigin(origin string, patterns []string) bool {
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if p == "*" || strings.EqualFold(p, origin) {
			return true
		}
		if strings.Contains(p, "*") {
			if matchWildcard(strings.ToLower(p), strings.ToLower(origin)) {
				return true
			}
		}
	}
	return false
}

func matchWildcard(pattern, s string) bool {
	// Convert wildcard pattern to segment matching (supports multiple * including port/subdomain).
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	rest := s[len(parts[0]):]
	for i := 1; i < len(parts)-1; i++ {
		idx := strings.Index(rest, parts[i])
		if idx < 0 {
			return false
		}
		rest = rest[idx+len(parts[i]):]
	}
	return strings.HasSuffix(rest, parts[len(parts)-1])
}

// Authenticate validates Bearer JWT if present and populates request context.
func Authenticate(authSvc *service.AuthService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if strings.HasPrefix(authHeader, "Bearer ") {
				token := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
				if token != "" {
					if claims, err := authSvc.ValidateToken(token); err == nil {
						ctx := context.WithValue(r.Context(), userClaimsKey, claims)
						r = r.WithContext(ctx)
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAuth ensures the request carries a valid authenticated JWT.
func RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := ClaimsFromContext(r.Context()); !ok {
			writeUnauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireAdmin ensures the request carries a valid JWT with ROLE_ADMIN.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, ok := ClaimsFromContext(r.Context())
		if !ok {
			writeUnauthorized(w)
			return
		}
		if claims.Role != "ROLE_ADMIN" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "Acceso denegado",
				"message": "Se requiere rol de administrador",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   "No autorizado",
		"message": "Token JWT ausente o inválido",
	})
}

// Recovery catches panics and returns a clean 500 JSON payload.
func Recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic recovered", "err", rec, "path", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status":  500,
					"error":   "Error Interno del Servidor",
					"message": fmt.Sprintf("%v", rec),
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// GzipAndETag provides conditional ETag (304 Not Modified) for GET/HEAD requests
// and Gzip compression for responses >= 1024 bytes when client supports gzip.
func GzipAndETag(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip buffering for large binary uploads or non-compressible streaming
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}

		rec := &bufferedResponseWriter{
			header: make(http.Header),
			status: http.StatusOK,
		}
		next.ServeHTTP(rec, r)

		// Copy headers
		for k, vals := range rec.header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}

		body := rec.buf.Bytes()
		if rec.status == http.StatusOK && len(body) > 0 {
			sum := sha256.Sum256(body)
			etag := `"` + hex.EncodeToString(sum[:12]) + `"`
			w.Header().Set("ETag", etag)
			if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}

		if r.Method == http.MethodHead {
			w.WriteHeader(rec.status)
			return
		}

		ct := w.Header().Get("Content-Type")
		if len(body) >= 1024 &&
			strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") &&
			isCompressible(ct, r.URL.Path) {
			w.Header().Del("Content-Length")
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
			w.WriteHeader(rec.status)
			gz := gzip.NewWriter(w)
			_, _ = gz.Write(body)
			_ = gz.Close()
			return
		}

		w.WriteHeader(rec.status)
		_, _ = io.Copy(w, bytes.NewReader(body))
	})
}

func isCompressible(contentType, urlPath string) bool {
	ct := strings.ToLower(contentType)
	for _, prefix := range []string{
		"application/json",
		"text/html",
		"text/xml",
		"text/plain",
		"application/javascript",
		"text/css",
		"image/svg+xml",
	} {
		if strings.HasPrefix(ct, prefix) {
			return true
		}
	}
	ext := strings.ToLower(path.Ext(urlPath))
	return ext == ".json" || ext == ".css" || ext == ".js" || ext == ".svg" || ext == ".html"
}

type bufferedResponseWriter struct {
	header http.Header
	buf    bytes.Buffer
	status int
}

func (b *bufferedResponseWriter) Header() http.Header { return b.header }
func (b *bufferedResponseWriter) WriteHeader(code int) {
	b.status = code
}
func (b *bufferedResponseWriter) Write(p []byte) (int, error) {
	return b.buf.Write(p)
}
