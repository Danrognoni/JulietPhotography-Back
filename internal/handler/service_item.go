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
	"github.com/julietamarateo/photography-backend/internal/cache"
	"github.com/julietamarateo/photography-backend/internal/config"
	"github.com/julietamarateo/photography-backend/internal/model"
	"github.com/julietamarateo/photography-backend/internal/service"
)

type ServiceItemHandler struct {
	pool    *pgxpool.Pool
	cache   *cache.Store
	storage *service.StorageService
	cfg     *config.Config
}

func NewServiceItemHandler(pool *pgxpool.Pool, c *cache.Store, storage *service.StorageService, cfg *config.Config) *ServiceItemHandler {
	return &ServiceItemHandler{pool: pool, cache: c, storage: storage, cfg: cfg}
}

func (h *ServiceItemHandler) loadFeatures(ctx context.Context, serviceID string) []string {
	rows, err := h.pool.Query(ctx, `SELECT feature FROM service_features WHERE service_id = $1`, serviceID)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var f *string
		if err := rows.Scan(&f); err == nil && f != nil && *f != "" {
			out = append(out, *f)
		}
	}
	return out
}

func (h *ServiceItemHandler) List(w http.ResponseWriter, r *http.Request) {
	if cached, ok := h.cache.Get(cache.BucketServices, "all"); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}

	rows, err := h.pool.Query(r.Context(), `
		SELECT id, title, description, image_url, whatsapp_url, price
		FROM services ORDER BY created_at ASC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	defer rows.Close()

	list := make([]model.ServiceItemDto, 0)
	for rows.Next() {
		var s model.ServiceItemDto
		if err := rows.Scan(&s.ID, &s.Title, &s.Description, &s.ImageURL, &s.WhatsAppURL, &s.Price); err != nil {
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
		list = append(list, s)
	}
	rows.Close()

	for i := range list {
		list[i].Features = h.loadFeatures(r.Context(), list[i].ID)
	}

	h.cache.Set(cache.BucketServices, "all", list)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, list)
}

func (h *ServiceItemHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if cached, ok := h.cache.Get(cache.BucketServices, "id:"+id); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}

	var s model.ServiceItemDto
	err := h.pool.QueryRow(r.Context(), `
		SELECT id, title, description, image_url, whatsapp_url, price
		FROM services WHERE id = $1
	`, id).Scan(&s.ID, &s.Title, &s.Description, &s.ImageURL, &s.WhatsAppURL, &s.Price)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Servicio no encontrado: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	s.Features = h.loadFeatures(r.Context(), s.ID)
	h.cache.Set(cache.BucketServices, "id:"+id, s)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, s)
}

func (h *ServiceItemHandler) parseServiceRequest(w http.ResponseWriter, r *http.Request) (model.ServiceItemDto, string, []byte, bool, bool) {
	var in model.ServiceItemDto
	if isMultipart(r) {
		if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
			return in, "", nil, false, false
		}
		if v := formStringPtr(r, "title"); v != nil {
			in.Title = strings.TrimSpace(*v)
		}
		in.Description = formStringPtr(r, "description")
		in.ImageURL = formStringPtr(r, "imageUrl")
		in.WhatsAppURL = formStringPtr(r, "whatsappUrl")
		in.Price = formFloatPtr(r, "price")
		if feats, ok := r.MultipartForm.Value["features"]; ok {
			if len(feats) == 1 && strings.HasPrefix(strings.TrimSpace(feats[0]), "[") {
				var parsed []string
				if err := json.Unmarshal([]byte(feats[0]), &parsed); err == nil {
					in.Features = parsed
				}
			} else {
				in.Features = feats
			}
		}
		fn, data, hasFile, err := readUploadedFile(r, "file", h.cfg.MaxUploadBytes)
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande", "Archivo demasiado grande")
			return in, "", nil, false, false
		}
		return in, fn, data, hasFile, true
	}

	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return in, "", nil, false, false
	}
	return in, "", nil, false, true
}

func (h *ServiceItemHandler) Create(w http.ResponseWriter, r *http.Request) {
	in, fn, data, hasFile, ok := h.parseServiceRequest(w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(in.Title) == "" {
		writeValidationErrors(w, map[string]string{"title": "El título es obligatorio"})
		return
	}
	if hasFile && len(data) > 0 {
		u, err := h.storage.StoreFile(r.Context(), fn, data, "services")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		in.ImageURL = &u
	}

	id := fmt.Sprintf("serv-%d-%s", time.Now().UnixMilli(), uuid.NewString()[:4])
	_, err := h.pool.Exec(r.Context(), `
		INSERT INTO services (id, title, description, image_url, whatsapp_url, price, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,NOW())
	`, id, in.Title, in.Description, in.ImageURL, in.WhatsAppURL, in.Price)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	if in.Features == nil {
		in.Features = []string{}
	}
	for _, f := range in.Features {
		if strings.TrimSpace(f) != "" {
			_, _ = h.pool.Exec(r.Context(), `INSERT INTO service_features (service_id, feature) VALUES ($1, $2)`, id, strings.TrimSpace(f))
		}
	}

	in.ID = id
	h.cache.Evict(cache.BucketServices)
	writeJSON(w, http.StatusCreated, in)
}

func (h *ServiceItemHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var curr model.ServiceItemDto
	err := h.pool.QueryRow(r.Context(), `
		SELECT id, title, description, image_url, whatsapp_url, price FROM services WHERE id = $1
	`, id).Scan(&curr.ID, &curr.Title, &curr.Description, &curr.ImageURL, &curr.WhatsAppURL, &curr.Price)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Servicio no encontrado: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	in, fn, data, hasFile, ok := h.parseServiceRequest(w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(in.Title) != "" {
		curr.Title = strings.TrimSpace(in.Title)
	}
	if in.Description != nil {
		curr.Description = in.Description
	}
	if in.ImageURL != nil {
		curr.ImageURL = in.ImageURL
	}
	if in.WhatsAppURL != nil {
		curr.WhatsAppURL = in.WhatsAppURL
	}
	if in.Price != nil {
		curr.Price = in.Price
	}
	if hasFile && len(data) > 0 {
		oldURL := ""
		if curr.ImageURL != nil {
			oldURL = *curr.ImageURL
		}
		u, err := h.storage.StoreFile(r.Context(), fn, data, "services")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		curr.ImageURL = &u
		if oldURL != "" && oldURL != u {
			go h.storage.DeleteFile(context.Background(), oldURL)
		}
	}

	_, err = h.pool.Exec(r.Context(), `
		UPDATE services SET title=$1, description=$2, image_url=$3, whatsapp_url=$4, price=$5 WHERE id=$6
	`, curr.Title, curr.Description, curr.ImageURL, curr.WhatsAppURL, curr.Price, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	if in.Features != nil {
		_, _ = h.pool.Exec(r.Context(), `DELETE FROM service_features WHERE service_id = $1`, id)
		for _, f := range in.Features {
			if strings.TrimSpace(f) != "" {
				_, _ = h.pool.Exec(r.Context(), `INSERT INTO service_features (service_id, feature) VALUES ($1, $2)`, id, strings.TrimSpace(f))
			}
		}
		curr.Features = in.Features
	} else {
		curr.Features = h.loadFeatures(r.Context(), id)
	}

	h.cache.Evict(cache.BucketServices)
	writeJSON(w, http.StatusOK, curr)
}

func (h *ServiceItemHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var imgURL *string
	err := h.pool.QueryRow(r.Context(), `SELECT image_url FROM services WHERE id = $1`, id).Scan(&imgURL)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Servicio no encontrado: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	_, _ = h.pool.Exec(r.Context(), `DELETE FROM service_features WHERE service_id = $1`, id)
	_, err = h.pool.Exec(r.Context(), `DELETE FROM services WHERE id = $1`, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	if imgURL != nil && *imgURL != "" {
		go h.storage.DeleteFile(context.Background(), *imgURL)
	}

	h.cache.Evict(cache.BucketServices)
	w.WriteHeader(http.StatusNoContent)
}
