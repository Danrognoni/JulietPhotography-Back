package service

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/julietamarateo/photography-backend/internal/config"
)

var (
	ErrStorage     = errors.New("storage error")
	ErrInvalidFile = errors.New("Tipo de archivo no permitido. Solo se aceptan imágenes JPG, PNG, WebP, GIF o AVIF.")
	versionPattern = regexp.MustCompile(`^v[0-9]+/`)
)

// ValidateImageBytes checks actual magic bytes so attackers cannot upload SVG/HTML/scripts disguised as images.
func ValidateImageBytes(data []byte) error {
	if len(data) < 12 {
		return ErrInvalidFile
	}
	detected := http.DetectContentType(data)
	switch detected {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return nil
	}
	// Detect ISO BMFF / AVIF / HEIC container signatures ("ftypavif", "ftypavis", "ftypheic", "ftypmif1")
	if string(data[4:8]) == "ftyp" {
		brand := string(data[8:12])
		if brand == "avif" || brand == "avis" || brand == "heic" || brand == "heix" || brand == "mif1" {
			return nil
		}
	}
	return ErrInvalidFile
}

type StorageService struct {
	cfg        *config.Config
	httpClient *http.Client
}

func NewStorageService(cfg *config.Config) *StorageService {
	return &StorageService{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 45 * time.Second,
		},
	}
}

func (s *StorageService) StoreFile(ctx context.Context, filename string, data []byte, subfolder string) (string, error) {
	if len(data) == 0 {
		return "", errors.New("No se puede almacenar un archivo vacío")
	}
	if err := ValidateImageBytes(data); err != nil {
		return "", err
	}

	if !s.cfg.IsCloudinaryConfigured() {
		slog.Warn("Cloudinary not configured; falling back to local disk storage", "subfolder", subfolder)
		return s.storeLocally(filename, data, subfolder)
	}

	return s.uploadToCloudinary(ctx, filename, data, subfolder)
}

func (s *StorageService) uploadToCloudinary(ctx context.Context, filename string, data []byte, subfolder string) (string, error) {
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	params := map[string]string{
		"timestamp":    timestamp,
		"quality":      "auto",
		"fetch_format": "auto",
	}
	if strings.TrimSpace(subfolder) != "" {
		params["folder"] = strings.TrimSpace(subfolder)
	}
	signature := signCloudinaryParams(params, s.cfg.CloudinaryAPISecret)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", sanitizeFilename(filename))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrStorage, err)
	}
	if _, err := part.Write(data); err != nil {
		return "", fmt.Errorf("%w: %v", ErrStorage, err)
	}

	for k, v := range params {
		_ = writer.WriteField(k, v)
	}
	_ = writer.WriteField("api_key", s.cfg.CloudinaryAPIKey)
	_ = writer.WriteField("signature", signature)
	_ = writer.Close()

	endpoint := fmt.Sprintf("https://api.cloudinary.com/v1_1/%s/auto/upload", s.cfg.CloudinaryCloudName)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrStorage, err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: Error al subir archivo a Cloudinary: %v", ErrStorage, err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.ToLower(string(respBytes))
		if strings.Contains(msg, "quota") || strings.Contains(msg, "limit") {
			return "", fmt.Errorf("%w: Límite de cuota en Cloudinary alcanzado.", ErrStorage)
		}
		if strings.Contains(msg, "file size") || strings.Contains(msg, "too large") {
			return "", fmt.Errorf("%w: El archivo excede el tamaño permitido por Cloudinary.", ErrStorage)
		}
		return "", fmt.Errorf("%w: Error al subir archivo a Cloudinary (%d): %s", ErrStorage, resp.StatusCode, string(respBytes))
	}

	var parsed struct {
		SecureURL string `json:"secure_url"`
		URL       string `json:"url"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("%w: respuesta inválida de Cloudinary: %v", ErrStorage, err)
	}
	if parsed.SecureURL != "" {
		return parsed.SecureURL, nil
	}
	if parsed.URL != "" {
		return parsed.URL, nil
	}
	return "", fmt.Errorf("%w: Cloudinary no devolvió URL pública", ErrStorage)
}

func (s *StorageService) storeLocally(filename string, data []byte, subfolder string) (string, error) {
	base := s.cfg.UploadDir
	if strings.TrimSpace(base) == "" {
		base = "uploads"
	}
	relFolder := base
	if strings.TrimSpace(subfolder) != "" {
		relFolder = filepath.Join(base, filepath.FromSlash(subfolder))
	}
	absDir, err := filepath.Abs(relFolder)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrStorage, err)
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return "", fmt.Errorf("%w: Error al crear directorio de uploads: %v", ErrStorage, err)
	}

	ext := filepath.Ext(filename)
	if ext == "" {
		ext = ".jpg"
	}
	newName := uuid.NewString() + ext
	dest := filepath.Join(absDir, newName)
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		return "", fmt.Errorf("%w: Error al almacenar archivo en disco: %v", ErrStorage, err)
	}

	relURL := "/" + filepath.ToSlash(filepath.Join(relFolder, newName))
	return relURL, nil
}

func (s *StorageService) DeleteFile(ctx context.Context, fileURL string) bool {
	fileURL = strings.TrimSpace(fileURL)
	if fileURL == "" {
		return false
	}

	if strings.Contains(fileURL, "cloudinary.com") && s.cfg.IsCloudinaryConfigured() {
		publicID := ExtractCloudinaryPublicID(fileURL)
		if publicID == "" {
			return false
		}
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		params := map[string]string{
			"public_id": publicID,
			"timestamp": timestamp,
		}
		sig := signCloudinaryParams(params, s.cfg.CloudinaryAPISecret)

		form := url.Values{}
		form.Set("public_id", publicID)
		form.Set("timestamp", timestamp)
		form.Set("api_key", s.cfg.CloudinaryAPIKey)
		form.Set("signature", sig)

		endpoint := fmt.Sprintf("https://api.cloudinary.com/v1_1/%s/image/destroy", s.cfg.CloudinaryCloudName)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			return false
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := s.httpClient.Do(req)
		if err != nil {
			slog.Warn("failed to delete cloudinary asset", "publicId", publicID, "err", err)
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode >= 200 && resp.StatusCode < 300
	}

	if strings.HasPrefix(fileURL, "/uploads/") || strings.HasPrefix(fileURL, "uploads/") {
		rel := strings.TrimPrefix(fileURL, "/")
		abs, err := filepath.Abs(filepath.FromSlash(rel))
		if err != nil {
			return false
		}
		_ = os.Remove(abs)
		thumb := GetThumbnailURL(fileURL)
		if thumb != "" && thumb != fileURL {
			tRel := strings.TrimPrefix(thumb, "/")
			if tAbs, err := filepath.Abs(filepath.FromSlash(tRel)); err == nil {
				_ = os.Remove(tAbs)
			}
		}
		return true
	}

	return false
}

func GetThumbnailURL(fileURL string) string {
	if strings.TrimSpace(fileURL) == "" {
		return fileURL
	}
	if strings.Contains(fileURL, "cloudinary.com") && strings.Contains(fileURL, "/upload/") {
		const transform = "/upload/c_scale,w_480,q_auto,f_auto/"
		if strings.Contains(fileURL, transform) {
			return fileURL
		}
		return strings.Replace(fileURL, "/upload/", transform, 1)
	}
	if strings.HasPrefix(fileURL, "/uploads/") {
		if strings.Contains(fileURL, "_thumb.") {
			return fileURL
		}
		if dot := strings.LastIndex(fileURL, "."); dot > 0 {
			return fileURL[:dot] + "_thumb.jpg"
		}
		return fileURL + "_thumb.jpg"
	}
	return fileURL
}

func ExtractCloudinaryPublicID(fileURL string) string {
	idx := strings.Index(fileURL, "/upload/")
	if idx == -1 {
		return ""
	}
	rest := fileURL[idx+len("/upload/"):]

	for strings.HasPrefix(rest, "c_") || strings.HasPrefix(rest, "w_") ||
		strings.HasPrefix(rest, "h_") || strings.HasPrefix(rest, "q_") ||
		strings.HasPrefix(rest, "f_") {
		slash := strings.Index(rest, "/")
		if slash == -1 {
			break
		}
		rest = rest[slash+1:]
	}

	if versionPattern.MatchString(rest) {
		if slash := strings.Index(rest, "/"); slash != -1 {
			rest = rest[slash+1:]
		}
	}

	if dot := strings.LastIndex(rest, "."); dot > 0 {
		rest = rest[:dot]
	}
	return rest
}

func signCloudinaryParams(params map[string]string, apiSecret string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	payload := strings.Join(parts, "&") + apiSecret
	sum := sha1.Sum([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func sanitizeFilename(name string) string {
	base := filepath.Base(name)
	if base == "" || base == "." || base == "/" {
		return "upload.jpg"
	}
	return base
}
