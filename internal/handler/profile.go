package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/julietamarateo/photography-backend/internal/cache"
	"github.com/julietamarateo/photography-backend/internal/config"
	"github.com/julietamarateo/photography-backend/internal/model"
	"github.com/julietamarateo/photography-backend/internal/service"
)

type ProfileHandler struct {
	pool    *pgxpool.Pool
	cache   *cache.Store
	storage *service.StorageService
	cfg     *config.Config
}

func NewProfileHandler(pool *pgxpool.Pool, c *cache.Store, storage *service.StorageService, cfg *config.Config) *ProfileHandler {
	return &ProfileHandler{pool: pool, cache: c, storage: storage, cfg: cfg}
}

func (h *ProfileHandler) getOrCreate(ctx context.Context) (int64, model.ProfileDto, error) {
	var id int64
	var p model.ProfileDto
	err := h.pool.QueryRow(ctx, `
		SELECT id, name, title, location, image_url, bio, whatsapp, email, instagram
		FROM profile ORDER BY id ASC LIMIT 1
	`).Scan(&id, &p.Name, &p.Title, &p.Location, &p.ImageURL, &p.Bio, &p.WhatsApp, &p.Email, &p.Instagram)
	if errors.Is(err, pgx.ErrNoRows) {
		err = h.pool.QueryRow(ctx, `
			INSERT INTO profile (name, title, location, email, whatsapp, instagram, updated_at)
			VALUES ('Julieta Marateo', 'Técnica en fotografía', 'Mar del Plata, Argentina.', 'julietamarateo4@gmail.com', '+54 2281 311917', '@julietamph_', NOW())
			RETURNING id
		`).Scan(&id)
		if err != nil {
			return 0, p, err
		}
		return h.getOrCreate(ctx)
	}
	if err != nil {
		return 0, p, err
	}

	rows, err := h.pool.Query(ctx, `SELECT tag FROM profile_tags WHERE profile_id = $1`, id)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var tag string
			if err := rows.Scan(&tag); err == nil && tag != "" {
				p.Tags = append(p.Tags, tag)
			}
		}
	}
	if len(p.Tags) == 0 {
		p.Tags = []string{"Moda Editorial", "Paisajismo", "Arquitectura", "Fine Art"}
	}
	return id, p, nil
}

func (h *ProfileHandler) Get(w http.ResponseWriter, r *http.Request) {
	if cached, ok := h.cache.Get(cache.BucketProfile, "singleton"); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}
	_, dto, err := h.getOrCreate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	h.cache.Set(cache.BucketProfile, "singleton", dto)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, dto)
}

func (h *ProfileHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, curr, err := h.getOrCreate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	var in model.ProfileDto
	var uploadedFile []byte
	var uploadedFilename string
	var hasFile bool

	if isMultipart(r) {
		if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
			return
		}
		if v := formStringPtr(r, "name"); v != nil {
			in.Name = *v
		}
		in.Title = formStringPtr(r, "title")
		in.Location = formStringPtr(r, "location")
		in.ImageURL = formStringPtr(r, "imageUrl")
		in.Bio = formStringPtr(r, "bio")
		in.WhatsApp = formStringPtr(r, "whatsapp")
		in.Email = formStringPtr(r, "email")
		in.Instagram = formStringPtr(r, "instagram")
		if tagsVals, ok := r.MultipartForm.Value["tags"]; ok {
			if len(tagsVals) == 1 && strings.HasPrefix(strings.TrimSpace(tagsVals[0]), "[") {
				var parsed []string
				if err := json.Unmarshal([]byte(tagsVals[0]), &parsed); err == nil {
					in.Tags = parsed
				}
			} else {
				in.Tags = tagsVals
			}
		}
		fn, data, found, ferr := readUploadedFile(r, "file", h.cfg.MaxUploadBytes)
		if ferr != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande", "El archivo excede el tamaño máximo permitido (15MB).")
			return
		}
		uploadedFilename, uploadedFile, hasFile = fn, data, found
	} else {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
			return
		}
	}

	if in.Email != nil && strings.TrimSpace(*in.Email) != "" && !isValidEmail(*in.Email) {
		writeValidationErrors(w, map[string]string{"email": "Email inválido"})
		return
	}

	if strings.TrimSpace(in.Name) != "" {
		curr.Name = strings.TrimSpace(in.Name)
	}
	if in.Title != nil {
		curr.Title = in.Title
	}
	if in.Location != nil {
		curr.Location = in.Location
	}
	if in.ImageURL != nil {
		curr.ImageURL = in.ImageURL
	}
	if in.Bio != nil {
		curr.Bio = in.Bio
	}
	if in.WhatsApp != nil {
		curr.WhatsApp = in.WhatsApp
	}
	if in.Email != nil {
		curr.Email = in.Email
	}
	if in.Instagram != nil {
		curr.Instagram = in.Instagram
	}
	if in.Tags != nil {
		curr.Tags = in.Tags
	}

	if hasFile && len(uploadedFile) > 0 {
		oldURL := ""
		if curr.ImageURL != nil {
			oldURL = *curr.ImageURL
		}
		newURL, err := h.storage.StoreFile(r.Context(), uploadedFilename, uploadedFile, "profile")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		curr.ImageURL = &newURL
		if oldURL != "" && oldURL != newURL {
			go h.storage.DeleteFile(context.Background(), oldURL)
		}
	}

	_, err = h.pool.Exec(r.Context(), `
		UPDATE profile SET name=$1, title=$2, location=$3, image_url=$4, bio=$5, whatsapp=$6, email=$7, instagram=$8, updated_at=NOW()
		WHERE id=$9
	`, curr.Name, curr.Title, curr.Location, curr.ImageURL, curr.Bio, curr.WhatsApp, curr.Email, curr.Instagram, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	if in.Tags != nil {
		_, _ = h.pool.Exec(r.Context(), `DELETE FROM profile_tags WHERE profile_id = $1`, id)
		for _, t := range curr.Tags {
			if strings.TrimSpace(t) != "" {
				_, _ = h.pool.Exec(r.Context(), `INSERT INTO profile_tags (profile_id, tag) VALUES ($1, $2)`, id, strings.TrimSpace(t))
			}
		}
	}

	h.cache.Evict(cache.BucketProfile)
	writeJSON(w, http.StatusOK, curr)
}

func (h *ProfileHandler) UploadImage(w http.ResponseWriter, r *http.Request) {
	if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
		return
	}
	filename, data, found, err := readUploadedFile(r, "file", h.cfg.MaxUploadBytes)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande", "El archivo excede el tamaño máximo permitido (15MB).")
		return
	}
	if !found || len(data) == 0 {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "El archivo 'file' es obligatorio")
		return
	}

	id, curr, err := h.getOrCreate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	oldURL := ""
	if curr.ImageURL != nil {
		oldURL = *curr.ImageURL
	}
	newURL, err := h.storage.StoreFile(r.Context(), filename, data, "profile")
	if err != nil {
		writeStorageOrInternalError(w, err)
		return
	}
	curr.ImageURL = &newURL

	_, err = h.pool.Exec(r.Context(), `UPDATE profile SET image_url=$1, updated_at=NOW() WHERE id=$2`, newURL, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	if oldURL != "" && oldURL != newURL {
		go h.storage.DeleteFile(context.Background(), oldURL)
	}

	h.cache.Evict(cache.BucketProfile)
	writeJSON(w, http.StatusOK, curr)
}
