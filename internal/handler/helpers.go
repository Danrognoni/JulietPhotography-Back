package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/julietamarateo/photography-backend/internal/model"
	"github.com/julietamarateo/photography-backend/internal/service"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

var (
	nonAlnumSlug = regexp.MustCompile(`[^a-z0-9]+`)
	emailRegex   = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func setPublicCache(w http.ResponseWriter, maxAgeSeconds int) {
	w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d, stale-while-revalidate=%d", maxAgeSeconds, maxAgeSeconds*5))
}

func writeError(w http.ResponseWriter, status int, errTitle, message string) {
	writeJSON(w, status, map[string]any{
		"timestamp": model.FormatTimestamp(time.Now()),
		"status":    status,
		"error":     errTitle,
		"message":   message,
	})
}

func writeValidationErrors(w http.ResponseWriter, details map[string]string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"timestamp": model.FormatTimestamp(time.Now()),
		"status":    http.StatusBadRequest,
		"error":     "Error de Validación",
		"details":   details,
	})
}

func writeStorageOrInternalError(w http.ResponseWriter, err error) {
	if errors.Is(err, service.ErrInvalidFile) {
		writeError(w, http.StatusBadRequest, "Archivo No Permitido", err.Error())
		return
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	if errors.Is(err, service.ErrStorage) ||
		strings.Contains(lower, "cloudinary") ||
		strings.Contains(lower, "almacenar") ||
		strings.Contains(lower, "almacenamiento") ||
		strings.Contains(lower, "archivo") {
		writeError(w, http.StatusBadGateway, "Error de Almacenamiento Multimedia", msg)
		return
	}
	writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", msg)
}

func isMultipart(r *http.Request) bool {
	return strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data")
}

// parseMultipartWithLimit parses multipart form enforcing maxBytes and writes HTTP 413 if exceeded.
func parseMultipartWithLimit(w http.ResponseWriter, r *http.Request, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1024*1024)
	if err := r.ParseMultipartForm(maxBytes); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "too large") ||
			strings.Contains(strings.ToLower(err.Error()), "body too large") {
			writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande",
				"El archivo excede el tamaño máximo permitido (15MB). Utilice la compresión automática en cliente.")
			return false
		}
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "Error procesando multipart/form-data: "+err.Error())
		return false
	}
	return true
}

func readUploadedFile(r *http.Request, fieldName string, maxBytes int64) (string, []byte, bool, error) {
	file, header, err := r.FormFile(fieldName)
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			return "", nil, false, nil
		}
		return "", nil, false, err
	}
	defer file.Close()

	if header.Size > maxBytes {
		return "", nil, true, fmt.Errorf("too large")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return "", nil, true, err
	}
	if int64(len(data)) > maxBytes {
		return "", nil, true, fmt.Errorf("too large")
	}
	return header.Filename, data, true, nil
}

func slugify(input string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	normalized, _, _ := transform.String(t, strings.ToLower(strings.TrimSpace(input)))
	slug := nonAlnumSlug.ReplaceAllString(normalized, "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "album"
	}
	if len(slug) > 56 {
		slug = slug[:56]
	}
	return slug
}

func formStringPtr(r *http.Request, keys ...string) *string {
	for _, k := range keys {
		if vals, ok := r.MultipartForm.Value[k]; ok && len(vals) > 0 {
			v := vals[0]
			return &v
		}
	}
	return nil
}

func formFloatPtr(r *http.Request, keys ...string) *float64 {
	if s := formStringPtr(r, keys...); s != nil && strings.TrimSpace(*s) != "" {
		if f, err := strconv.ParseFloat(strings.TrimSpace(*s), 64); err == nil {
			return &f
		}
	}
	return nil
}

func formIntPtr(r *http.Request, keys ...string) *int {
	if s := formStringPtr(r, keys...); s != nil && strings.TrimSpace(*s) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(*s)); err == nil {
			return &n
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(*s), 64); err == nil {
			n := int(f)
			return &n
		}
	}
	return nil
}

func formBoolPtr(r *http.Request, keys ...string) *bool {
	if s := formStringPtr(r, keys...); s != nil && strings.TrimSpace(*s) != "" {
		if b, err := strconv.ParseBool(strings.TrimSpace(*s)); err == nil {
			return &b
		}
	}
	return nil
}

func isValidEmail(email string) bool {
	return emailRegex.MatchString(strings.TrimSpace(email))
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
