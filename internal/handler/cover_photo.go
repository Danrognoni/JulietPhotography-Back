package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/julietamarateo/photography-backend/internal/cache"
	"github.com/julietamarateo/photography-backend/internal/config"
	"github.com/julietamarateo/photography-backend/internal/model"
	"github.com/julietamarateo/photography-backend/internal/service"
)

type CoverPhotoHandler struct {
	pool    *pgxpool.Pool
	cache   *cache.Store
	storage *service.StorageService
	cfg     *config.Config
}

func NewCoverPhotoHandler(pool *pgxpool.Pool, c *cache.Store, storage *service.StorageService, cfg *config.Config) *CoverPhotoHandler {
	return &CoverPhotoHandler{pool: pool, cache: c, storage: storage, cfg: cfg}
}

func (h *CoverPhotoHandler) getOrCreate(ctx context.Context) (int64, model.CoverPhotoDto, error) {
	var id int64
	var c model.CoverPhotoDto
	var updated *time.Time
	err := h.pool.QueryRow(ctx, `
		SELECT id, photo_id, image_url, title, category, description, updated_at
		FROM cover_photos ORDER BY updated_at DESC NULLS LAST, id DESC LIMIT 1
	`).Scan(&id, &c.PhotoID, &c.ImageURL, &c.Title, &c.Category, &c.Description, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		err = h.pool.QueryRow(ctx, `
			INSERT INTO cover_photos (title, category, updated_at)
			VALUES ('Portada', 'Portfolio', NOW()) RETURNING id
		`).Scan(&id)
		if err != nil {
			return 0, c, err
		}
		return h.getOrCreate(ctx)
	}
	if err != nil {
		return 0, c, err
	}
	if updated != nil {
		c.UpdatedAt = model.FormatTimestamp(*updated)
	}
	return id, c, nil
}

func (h *CoverPhotoHandler) Get(w http.ResponseWriter, r *http.Request) {
	if cached, ok := h.cache.Get(cache.BucketCoverPhoto, "singleton"); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}
	_, dto, err := h.getOrCreate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	h.cache.Set(cache.BucketCoverPhoto, "singleton", dto)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, dto)
}

func (h *CoverPhotoHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, curr, err := h.getOrCreate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	var in model.CoverPhotoDto
	var fn string
	var fileData []byte
	var hasFile bool

	if isMultipart(r) {
		if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
			return
		}
		in.PhotoID = formStringPtr(r, "photoId")
		in.ImageURL = formStringPtr(r, "imageUrl")
		in.Title = formStringPtr(r, "title")
		in.Category = formStringPtr(r, "category")
		in.Description = formStringPtr(r, "description")
		var ferr error
		fn, fileData, hasFile, ferr = readUploadedFile(r, "file", h.cfg.MaxUploadBytes)
		if ferr != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande", "Archivo demasiado grande")
			return
		}
	} else {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
			return
		}
	}

	if in.PhotoID != nil && strings.TrimSpace(*in.PhotoID) != "" {
		curr.PhotoID = in.PhotoID
		var pImg, pTitle, pCat string
		var pDesc *string
		if err := h.pool.QueryRow(r.Context(), `SELECT image_url, title, category, description FROM photos WHERE id = $1`, *in.PhotoID).Scan(&pImg, &pTitle, &pCat, &pDesc); err == nil {
			curr.ImageURL = &pImg
			curr.Title = &pTitle
			curr.Category = &pCat
			curr.Description = pDesc
		}
	}

	if in.ImageURL != nil {
		curr.ImageURL = in.ImageURL
	}
	if in.Title != nil {
		curr.Title = in.Title
	}
	if in.Category != nil {
		curr.Category = in.Category
	}
	if in.Description != nil {
		curr.Description = in.Description
	}

	if hasFile && len(fileData) > 0 {
		oldURL := ""
		if curr.ImageURL != nil {
			oldURL = *curr.ImageURL
		}
		newURL, err := h.storage.StoreFile(r.Context(), fn, fileData, "cover")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		curr.ImageURL = &newURL
		if oldURL != "" && oldURL != newURL {
			go h.storage.DeleteFile(context.Background(), oldURL)
		}
	}

	now := time.Now()
	_, err = h.pool.Exec(r.Context(), `
		UPDATE cover_photos SET photo_id=$1, image_url=$2, title=$3, category=$4, description=$5, updated_at=$6
		WHERE id=$7
	`, curr.PhotoID, curr.ImageURL, curr.Title, curr.Category, curr.Description, now, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	curr.UpdatedAt = model.FormatTimestamp(now)
	h.cache.Evict(cache.BucketCoverPhoto)
	writeJSON(w, http.StatusOK, curr)
}
