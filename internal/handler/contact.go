package handler

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/julietamarateo/photography-backend/internal/model"
	"github.com/julietamarateo/photography-backend/internal/service"
)

type ContactHandler struct {
	pool  *pgxpool.Pool
	brevo *service.BrevoService
}

func NewContactHandler(pool *pgxpool.Pool, brevo *service.BrevoService) *ContactHandler {
	return &ContactHandler{pool: pool, brevo: brevo}
}

func (h *ContactHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req model.ContactMessageDto
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}

	// Anti-spam honeypot: bots fill hidden "website" field -> drop silently without burning Brevo quota
	if strings.TrimSpace(req.Website) != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": true,
			"message": "Mensaje enviado exitosamente",
			"id":      0,
		})
		return
	}

	details := map[string]string{}
	if strings.TrimSpace(req.Name) == "" {
		details["name"] = "El nombre es obligatorio"
	}
	if strings.TrimSpace(req.Email) == "" {
		details["email"] = "El email es obligatorio"
	} else if !isValidEmail(req.Email) {
		details["email"] = "Email inválido"
	}
	if strings.TrimSpace(req.Message) == "" {
		details["message"] = "El mensaje es obligatorio"
	}
	if len(details) > 0 {
		writeValidationErrors(w, details)
		return
	}

	var id int64
	err := h.pool.QueryRow(r.Context(), `
		INSERT INTO contact_messages (name, email, subject, message, is_read, created_at)
		VALUES ($1, $2, $3, $4, FALSE, NOW()) RETURNING id
	`, strings.TrimSpace(req.Name), strings.TrimSpace(req.Email), req.Subject, strings.TrimSpace(req.Message)).Scan(&id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"success": false,
			"message": "Hubo un error al enviar el mensaje. Por favor, intenta de nuevo o comunícate por redes/WhatsApp.",
			"error":   err.Error(),
		})
		return
	}

	if err := h.brevo.SendContactEmail(r.Context(), strings.TrimSpace(req.Name), strings.TrimSpace(req.Email), strings.TrimSpace(req.Message)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"success": false,
			"message": "Hubo un error al enviar el mensaje. Por favor, intenta de nuevo o comunícate por redes/WhatsApp.",
			"error":   err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "Mensaje enviado exitosamente",
		"id":      id,
	})
}

func (h *ContactHandler) List(w http.ResponseWriter, r *http.Request) {
	rows, err := h.pool.Query(r.Context(), `
		SELECT id, name, email, subject, message, is_read, created_at
		FROM contact_messages ORDER BY created_at DESC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	defer rows.Close()

	list := make([]model.ContactMessageDto, 0)
	for rows.Next() {
		var m model.ContactMessageDto
		var created *time.Time
		if err := rows.Scan(&m.ID, &m.Name, &m.Email, &m.Subject, &m.Message, &m.Read, &created); err != nil {
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
		if created != nil {
			m.CreatedAt = model.FormatTimestamp(*created)
		}
		list = append(list, m)
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *ContactHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	var m model.ContactMessageDto
	var created *time.Time
	err = h.pool.QueryRow(r.Context(), `
		UPDATE contact_messages SET is_read = TRUE WHERE id = $1
		RETURNING id, name, email, subject, message, is_read, created_at
	`, id).Scan(&m.ID, &m.Name, &m.Email, &m.Subject, &m.Message, &m.Read, &created)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if created != nil {
		m.CreatedAt = model.FormatTimestamp(*created)
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *ContactHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	tag, err := h.pool.Exec(r.Context(), `DELETE FROM contact_messages WHERE id = $1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
