package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/julietamarateo/photography-backend/internal/config"
	"github.com/julietamarateo/photography-backend/internal/model"
)

type MercadoPagoService struct {
	pool       *pgxpool.Pool
	cfg        *config.Config
	httpClient *http.Client
}

func NewMercadoPagoService(pool *pgxpool.Pool, cfg *config.Config) *MercadoPagoService {
	return &MercadoPagoService{
		pool: pool,
		cfg:  cfg,
		httpClient: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

type mpItem struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Quantity    int     `json:"quantity"`
	UnitPrice   float64 `json:"unit_price"`
	CurrencyID  string  `json:"currency_id"`
}

type mpPreferenceRequest struct {
	Items             []mpItem          `json:"items"`
	BackURLs          map[string]string `json:"back_urls"`
	AutoReturn        string            `json:"auto_return"`
	ExternalReference string            `json:"external_reference"`
	NotificationURL   string            `json:"notification_url,omitempty"`
}

type mpPreferenceAPIResponse struct {
	ID               string `json:"id"`
	InitPoint        string `json:"init_point"`
	SandboxInitPoint string `json:"sandbox_init_point"`
}

func (s *MercadoPagoService) CreateOrderPreference(ctx context.Context, order *model.OrderDto) (*model.PreferenceResponseDto, error) {
	if len(order.Items) == 0 {
		return nil, errors.New("La orden no contiene ítems")
	}

	items := make([]mpItem, 0, len(order.Items))
	for _, it := range order.Items {
		if it.UnitPrice <= 0 {
			return nil, errors.New("Precio de ítem inválido")
		}
		title := strings.TrimSpace(it.PhotoTitle)
		if title == "" {
			title = "Fotografía Juliet Photography"
		}
		items = append(items, mpItem{
			ID:         it.PhotoID,
			Title:      title,
			Quantity:   it.Quantity,
			UnitPrice:  it.UnitPrice,
			CurrencyID: "ARS",
		})
	}

	notifURL := s.cfg.MPNotificationURL
	if strings.TrimSpace(notifURL) == "" || strings.Contains(notifURL, "tu-dominio.com") {
		notifURL = ""
	}

	reqBody := mpPreferenceRequest{
		Items: items,
		BackURLs: map[string]string{
			"success": s.cfg.MPBackURLSuccess,
			"failure": s.cfg.MPBackURLFailure,
			"pending": s.cfg.MPBackURLPending,
		},
		AutoReturn:        "approved",
		ExternalReference: order.ID,
		NotificationURL:   notifURL,
	}
	return s.createPreference(ctx, reqBody)
}

func (s *MercadoPagoService) CreatePhysicalPhotoPreference(ctx context.Context, photo *model.PhysicalPhotoDto, quantity int) (*model.PreferenceResponseDto, error) {
	if photo.IsSoldOut {
		return nil, errors.New("Esta obra física se encuentra agotada")
	}
	if photo.Price <= 0 {
		return nil, errors.New("Precio de la obra inválido")
	}
	if quantity < 1 {
		quantity = 1
	}
	if quantity > 2 {
		quantity = 2
	}

	if photo.MercadoPagoURL != nil && strings.TrimSpace(*photo.MercadoPagoURL) != "" {
		manualURL := strings.TrimSpace(*photo.MercadoPagoURL)
		return &model.PreferenceResponseDto{
			PreferenceID:     "manual-" + photo.ID,
			ID:               "manual-" + photo.ID,
			InitPoint:        manualURL,
			SandboxInitPoint: manualURL,
		}, nil
	}

	currency := strings.TrimSpace(photo.Currency)
	if currency == "" {
		currency = "ARS"
	}

	reqBody := mpPreferenceRequest{
		Items: []mpItem{
			{
				ID:          photo.ID,
				Title:       "Copia Física: " + photo.Title,
				Description: "Impresión fotográfica Fine Art de autor firmada",
				Quantity:    quantity,
				UnitPrice:   photo.Price,
				CurrencyID:  currency,
			},
		},
		BackURLs: map[string]string{
			"success": s.cfg.MPBackURLSuccess,
			"failure": s.cfg.MPBackURLFailure,
			"pending": s.cfg.MPBackURLPending,
		},
		AutoReturn:        "approved",
		ExternalReference: fmt.Sprintf("PHYSICAL-%s-%d", photo.ID, time.Now().UnixMilli()),
	}
	return s.createPreference(ctx, reqBody)
}

func (s *MercadoPagoService) createPreference(ctx context.Context, payload mpPreferenceRequest) (*model.PreferenceResponseDto, error) {
	if s.cfg.MPAccessToken == "" {
		return nil, errors.New("Mercado Pago access token no configurado")
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.mercadopago.com/checkout/preferences", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.MPAccessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error conectando con Mercado Pago: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("error Mercado Pago (%d): %s", resp.StatusCode, string(body))
	}

	var parsed mpPreferenceAPIResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}

	return &model.PreferenceResponseDto{
		PreferenceID:     parsed.ID,
		ID:               parsed.ID,
		InitPoint:        parsed.InitPoint,
		SandboxInitPoint: parsed.SandboxInitPoint,
	}, nil
}

// VerifyWebhookSignature validates Mercado Pago's x-signature header when MP_WEBHOOK_SECRET is configured.
func (s *MercadoPagoService) VerifyWebhookSignature(xSignature, xRequestID, dataID string) bool {
	if s.cfg.MPWebhookSecret == "" {
		return true
	}
	if xSignature == "" || dataID == "" {
		return false
	}
	var ts, v1 string
	for _, part := range strings.Split(xSignature, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "ts":
			ts = kv[1]
		case "v1":
			v1 = kv[1]
		}
	}
	if ts == "" || v1 == "" {
		return false
	}
	manifest := fmt.Sprintf("id:%s;request-id:%s;ts:%s;", strings.ToLower(dataID), xRequestID, ts)
	mac := hmac.New(sha256.New, []byte(s.cfg.MPWebhookSecret))
	_, _ = mac.Write([]byte(manifest))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(v1))
}

func (s *MercadoPagoService) ProcessPaymentWebhook(ctx context.Context, paymentIDStr string) error {
	paymentID, err := strconv.ParseInt(strings.TrimSpace(paymentIDStr), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid payment id %q: %w", paymentIDStr, err)
	}
	if s.cfg.MPAccessToken == "" {
		return errors.New("MERCADOPAGO_ACCESS_TOKEN not configured")
	}

	endpoint := fmt.Sprintf("https://api.mercadopago.com/v1/payments/%d", paymentID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.MPAccessToken)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("mp payment fetch failed (%d): %s", resp.StatusCode, string(body))
	}

	var payment struct {
		ID                 int64   `json:"id"`
		Status             string  `json:"status"`
		StatusDetail       string  `json:"status_detail"`
		PaymentMethodID    string  `json:"payment_method_id"`
		ExternalReference  string  `json:"external_reference"`
		TransactionAmount  float64 `json:"transaction_amount"`
		DateApproved       string  `json:"date_approved"`
		TransactionDetails struct {
			NetReceivedAmount float64 `json:"net_received_amount"`
		} `json:"transaction_details"`
	}
	if err := json.Unmarshal(body, &payment); err != nil {
		return err
	}

	orderID := strings.TrimSpace(payment.ExternalReference)
	if orderID == "" {
		orderID = "UNKNOWN"
	}
	status := strings.TrimSpace(payment.Status)
	if status == "" {
		status = "unknown"
	}

	// Update order status if matching order exists
	switch status {
	case "approved":
		_, _ = s.pool.Exec(ctx, `UPDATE orders SET status = 'CONFIRMED' WHERE id = $1`, orderID)
	case "rejected", "cancelled":
		_, _ = s.pool.Exec(ctx, `UPDATE orders SET status = 'CANCELLED' WHERE id = $1`, orderID)
	}

	var dateApproved *time.Time
	if payment.DateApproved != "" {
		if t, err := time.Parse(time.RFC3339, payment.DateApproved); err == nil {
			dateApproved = &t
		}
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO payments (
			order_id, mercadopago_payment_id, status, status_detail, payment_method,
			transaction_amount, net_received_amount, date_approved, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
		ON CONFLICT (mercadopago_payment_id) DO UPDATE SET
			order_id = EXCLUDED.order_id,
			status = EXCLUDED.status,
			status_detail = EXCLUDED.status_detail,
			payment_method = EXCLUDED.payment_method,
			transaction_amount = EXCLUDED.transaction_amount,
			net_received_amount = EXCLUDED.net_received_amount,
			date_approved = EXCLUDED.date_approved
	`,
		orderID,
		strconv.FormatInt(paymentID, 10),
		status,
		payment.StatusDetail,
		payment.PaymentMethodID,
		payment.TransactionAmount,
		payment.TransactionDetails.NetReceivedAmount,
		dateApproved,
	)
	if err != nil {
		slog.Error("failed upserting payment record", "paymentId", paymentID, "err", err)
		return err
	}
	return nil
}
