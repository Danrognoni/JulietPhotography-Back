package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/julietamarateo/photography-backend/internal/config"
)

type BrevoService struct {
	cfg        *config.Config
	httpClient *http.Client
}

func NewBrevoService(cfg *config.Config) *BrevoService {
	return &BrevoService{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

func (s *BrevoService) SendContactEmail(ctx context.Context, name, email, message string) error {
	if strings.TrimSpace(s.cfg.BrevoAPIKey) == "" {
		return errors.New("BREVO_API_KEY no configurada")
	}

	escName := html.EscapeString(name)
	escEmail := html.EscapeString(email)
	escMsg := strings.ReplaceAll(strings.ReplaceAll(html.EscapeString(message), "\r\n", "<br>"), "\n", "<br>")

	payload := map[string]any{
		"sender": map[string]string{
			"name":  "Portfolio Contacto",
			"email": s.cfg.MailTo,
		},
		"to": []map[string]string{
			{"email": s.cfg.MailTo},
		},
		"replyTo": map[string]string{
			"email": email,
			"name":  name,
		},
		"subject": "Nuevo mensaje de contacto en el Portfolio",
		"htmlContent": fmt.Sprintf(
			"<p><strong>Nombre:</strong> %s</p><p><strong>Email:</strong> %s</p><p><strong>Mensaje:</strong><br>%s</p>",
			escName, escEmail, escMsg,
		),
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.BrevoAPIURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("api-key", s.cfg.BrevoAPIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("brevo status %d: %s", resp.StatusCode, string(body))
	}
	return nil
}
