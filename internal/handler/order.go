package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/julietamarateo/photography-backend/internal/model"
)

type OrderHandler struct {
	pool *pgxpool.Pool
}

func NewOrderHandler(pool *pgxpool.Pool) *OrderHandler {
	return &OrderHandler{pool: pool}
}

func (h *OrderHandler) loadOrderItems(ctx context.Context, orderID string) ([]model.OrderItemDto, error) {
	rows, err := h.pool.Query(ctx, `
		SELECT id, photo_id, photo_title, photo_category, photo_image_url, quantity, unit_price, subtotal
		FROM order_items WHERE order_id = $1 ORDER BY id ASC
	`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]model.OrderItemDto, 0)
	for rows.Next() {
		var it model.OrderItemDto
		if err := rows.Scan(&it.ID, &it.PhotoID, &it.PhotoTitle, &it.PhotoCategory, &it.PhotoImageURL, &it.Quantity, &it.UnitPrice, &it.Subtotal); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, nil
}

func (h *OrderHandler) GetOrderByID(ctx context.Context, id string) (*model.OrderDto, error) {
	var o model.OrderDto
	var created time.Time
	err := h.pool.QueryRow(ctx, `
		SELECT id, customer_name, customer_contact, notes, status, subtotal, total, total_items, created_at
		FROM orders WHERE id = $1
	`, id).Scan(&o.ID, &o.CustomerName, &o.CustomerContact, &o.Notes, &o.Status, &o.Subtotal, &o.Total, &o.TotalItems, &created)
	if err != nil {
		return nil, err
	}
	o.CreatedAt = model.FormatTimestamp(created)
	items, err := h.loadOrderItems(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	o.Items = items
	return &o, nil
}

func (h *OrderHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req model.OrderRequestDto
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}

	details := map[string]string{}
	if strings.TrimSpace(req.CustomerName) == "" {
		details["customerName"] = "El nombre es obligatorio"
	}
	if strings.TrimSpace(req.CustomerContact) == "" {
		details["customerContact"] = "El contacto es obligatorio"
	}
	if len(req.Items) == 0 {
		details["items"] = "Debe incluir al menos un ítem"
	}
	if len(details) > 0 {
		writeValidationErrors(w, details)
		return
	}

	tx, err := h.pool.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	defer tx.Rollback(r.Context())

	orderID := fmt.Sprintf("ORD-%d-%s", time.Now().UnixMilli(), strings.ToUpper(uuid.NewString()[:4]))
	var subtotal float64
	var totalItems int
	resolvedItems := make([]model.OrderItemDto, 0, len(req.Items))

	for _, it := range req.Items {
		if strings.TrimSpace(it.PhotoID) == "" || it.Quantity <= 0 {
			writeError(w, http.StatusBadRequest, "Parámetro Inválido", "Ítem de orden inválido")
			return
		}
		var title, cat, img string
		var price float64
		err := tx.QueryRow(r.Context(), `SELECT title, category, image_url, price FROM photos WHERE id = $1`, it.PhotoID).Scan(&title, &cat, &img, &price)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeError(w, http.StatusNotFound, "Recurso no encontrado", "Foto no encontrada: "+it.PhotoID)
				return
			}
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
		lineSub := float64(it.Quantity) * price
		subtotal += lineSub
		totalItems += it.Quantity
		resolvedItems = append(resolvedItems, model.OrderItemDto{
			PhotoID:       it.PhotoID,
			PhotoTitle:    title,
			PhotoCategory: &cat,
			PhotoImageURL: &img,
			Quantity:      it.Quantity,
			UnitPrice:     price,
			Subtotal:      lineSub,
		})
	}

	now := time.Now()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO orders (id, customer_name, customer_contact, notes, status, subtotal, total, total_items, created_at)
		VALUES ($1,$2,$3,$4,'PENDING',$5,$6,$7,$8)
	`, orderID, strings.TrimSpace(req.CustomerName), strings.TrimSpace(req.CustomerContact), req.Notes, subtotal, subtotal, totalItems, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	for i := range resolvedItems {
		it := &resolvedItems[i]
		err = tx.QueryRow(r.Context(), `
			INSERT INTO order_items (order_id, photo_id, photo_title, photo_category, photo_image_url, quantity, unit_price, subtotal)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id
		`, orderID, it.PhotoID, it.PhotoTitle, it.PhotoCategory, it.PhotoImageURL, it.Quantity, it.UnitPrice, it.Subtotal).Scan(&it.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, model.OrderDto{
		ID:              orderID,
		CustomerName:    strings.TrimSpace(req.CustomerName),
		CustomerContact: strings.TrimSpace(req.CustomerContact),
		Notes:           req.Notes,
		Status:          "PENDING",
		Subtotal:        subtotal,
		Total:           subtotal,
		TotalItems:      totalItems,
		Items:           resolvedItems,
		CreatedAt:       model.FormatTimestamp(now),
	})
}

func (h *OrderHandler) List(w http.ResponseWriter, r *http.Request) {
	rows, err := h.pool.Query(r.Context(), `
		SELECT id, customer_name, customer_contact, notes, status, subtotal, total, total_items, created_at
		FROM orders ORDER BY created_at DESC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	defer rows.Close()

	orders := make([]model.OrderDto, 0)
	for rows.Next() {
		var o model.OrderDto
		var created time.Time
		if err := rows.Scan(&o.ID, &o.CustomerName, &o.CustomerContact, &o.Notes, &o.Status, &o.Subtotal, &o.Total, &o.TotalItems, &created); err != nil {
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
		o.CreatedAt = model.FormatTimestamp(created)
		orders = append(orders, o)
	}
	rows.Close()

	for i := range orders {
		items, err := h.loadOrderItems(r.Context(), orders[i].ID)
		if err == nil {
			orders[i].Items = items
		} else {
			orders[i].Items = []model.OrderItemDto{}
		}
	}
	writeJSON(w, http.StatusOK, orders)
}

func (h *OrderHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	o, err := h.GetOrderByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Orden no encontrada: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (h *OrderHandler) UpdateStatus(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	status := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("status")))
	switch status {
	case "PENDING", "CONFIRMED", "COMPLETED", "CANCELLED":
	default:
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "Estado inválido: "+status)
		return
	}

	tag, err := h.pool.Exec(r.Context(), `UPDATE orders SET status = $1 WHERE id = $2`, status, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "Recurso no encontrado", "Orden no encontrada: "+id)
		return
	}

	updated, err := h.GetOrderByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}
