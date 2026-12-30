package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/julietamarateo/photography-backend/internal/config"
	"github.com/julietamarateo/photography-backend/internal/service"
)

type MercadoPagoHandler struct {
	cfg      *config.Config
	mp       *service.MercadoPagoService
	orderHdl *OrderHandler
}

func NewMercadoPagoHandler(cfg *config.Config, mp *service.MercadoPagoService, orderHdl *OrderHandler) *MercadoPagoHandler {
	return &MercadoPagoHandler{cfg: cfg, mp: mp, orderHdl: orderHdl}
}

func (h *MercadoPagoHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
	setPublicCache(w, 300)
	writeJSON(w, http.StatusOK, map[string]string{
		"publicKey":   h.cfg.MPPublicKey,
		"collectorId": h.cfg.MPCollectorID,
	})
}

func (h *MercadoPagoHandler) CreateOrderPreference(w http.ResponseWriter, r *http.Request) {
	orderID := chi.URLParam(r, "id")
	order, err := h.orderHdl.GetOrderByID(r.Context(), orderID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Orden no encontrada: "+orderID)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	pref, err := h.mp.CreateOrderPreference(r.Context(), order)
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "ítem") || strings.Contains(lower, "precio") {
			writeError(w, http.StatusBadRequest, "Parámetro Inválido", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, pref)
}

func (h *MercadoPagoHandler) Webhook(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	qType := q.Get("type")
	qTopic := q.Get("topic")
	paymentID := q.Get("data.id")
	if paymentID == "" {
		paymentID = q.Get("id")
	}

	var body struct {
		Type   string `json:"type"`
		Action string `json:"action"`
		ID     any    `json:"id"`
		Data   struct {
			ID any `json:"id"`
		} `json:"data"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	if paymentID == "" && body.Data.ID != nil {
		paymentID = fmt.Sprintf("%v", body.Data.ID)
	}
	if paymentID == "" && body.ID != nil {
		paymentID = fmt.Sprintf("%v", body.ID)
	}

	isPayment := qType == "payment" || qTopic == "payment" ||
		body.Type == "payment" || strings.HasPrefix(body.Action, "payment.") ||
		(qType == "" && qTopic == "")

	if paymentID != "" && isPayment {
		if !h.mp.VerifyWebhookSignature(r.Header.Get("x-signature"), r.Header.Get("x-request-id"), paymentID) {
			slog.Warn("mercadopago webhook signature mismatch", "paymentId", paymentID)
			w.WriteHeader(http.StatusOK)
			return
		}
		if err := h.mp.ProcessPaymentWebhook(r.Context(), paymentID); err != nil {
			slog.Error("mercadopago webhook processing error", "paymentId", paymentID, "err", err)
		}
	}

	// Always return 200 OK per Mercado Pago webhook spec
	w.WriteHeader(http.StatusOK)
}
