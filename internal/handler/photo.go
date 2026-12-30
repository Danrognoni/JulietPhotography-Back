package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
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

type PhotoHandler struct {
	pool    *pgxpool.Pool
	cache   *cache.Store
	storage *service.StorageService
	cfg     *config.Config
}

func NewPhotoHandler(pool *pgxpool.Pool, c *cache.Store, storage *service.StorageService, cfg *config.Config) *PhotoHandler {
	return &PhotoHandler{pool: pool, cache: c, storage: storage, cfg: cfg}
}

func scanPhoto(scanner interface{ Scan(dest ...any) error }) (model.PhotoDto, error) {
	var p model.PhotoDto
	var thumb *string
	var cam, lens, ap, shut, iso *string
	var rot *float64
	var z *int
	err := scanner.Scan(
		&p.ID, &p.Title, &p.Category, &p.Price, &p.ImageURL, &thumb,
		&p.Description, &p.Dimensions, &p.TechnicalSheet,
		&cam, &lens, &ap, &shut, &iso,
		&p.InStock, &p.Badge, &p.Featured,
		&p.X, &p.Y, &p.Width, &p.Height, &rot, &z,
	)
	if err != nil {
		return p, err
	}
	if thumb != nil && strings.TrimSpace(*thumb) != "" {
		p.ThumbnailURL = *thumb
	} else {
		p.ThumbnailURL = p.ImageURL
	}
	p.CameraDetails = &model.CameraSpecsDto{
		Camera:   cam,
		Lens:     lens,
		Aperture: ap,
		Shutter:  shut,
		ISO:      iso,
	}
	if rot != nil {
		p.Rotation = rot
	} else {
		p.Rotation = model.FloatPtr(0)
	}
	if z != nil {
		p.ZIndex = z
	} else {
		p.ZIndex = model.IntPtr(1)
	}
	return p, nil
}

const photoSelectCols = `
	id, title, category, price, image_url, thumbnail_url,
	description, dimensions, technical_sheet,
	camera, lens, aperture, shutter, iso,
	in_stock, badge, COALESCE(featured, FALSE),
	x, y, width, height, rotation, z_index
`

func (h *PhotoHandler) queryPhotos(ctx context.Context, category, q string) ([]model.PhotoDto, error) {
	where := []string{"1=1"}
	args := []any{}
	idx := 1

	cat := strings.TrimSpace(category)
	if cat != "" && !strings.EqualFold(cat, "Todos") && !strings.EqualFold(cat, "All") {
		where = append(where, fmt.Sprintf("LOWER(category) = LOWER($%d)", idx))
		args = append(args, cat)
		idx++
	}
	query := strings.TrimSpace(q)
	if query != "" {
		like := "%" + strings.ToLower(query) + "%"
		where = append(where, fmt.Sprintf(`(
			LOWER(COALESCE(title,'')) LIKE $%d OR
			LOWER(COALESCE(description,'')) LIKE $%d OR
			LOWER(COALESCE(technical_sheet,'')) LIKE $%d OR
			LOWER(COALESCE(category,'')) LIKE $%d
		)`, idx, idx, idx, idx))
		args = append(args, like)
		idx++
	}

	sql := `SELECT ` + photoSelectCols + ` FROM photos WHERE ` + strings.Join(where, " AND ") + ` ORDER BY created_at DESC`
	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.PhotoDto, 0)
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, nil
}

func (h *PhotoHandler) List(w http.ResponseWriter, r *http.Request) {
	category := r.URL.Query().Get("category")
	q := r.URL.Query().Get("q")
	cacheKey := fmt.Sprintf("list:%s:%s", strings.ToLower(category), strings.ToLower(q))

	if cached, ok := h.cache.Get(cache.BucketPhotos, cacheKey); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}

	list, err := h.queryPhotos(r.Context(), category, q)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Set(cache.BucketPhotos, cacheKey, list)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, list)
}

func (h *PhotoHandler) ListPaged(w http.ResponseWriter, r *http.Request) {
	category := r.URL.Query().Get("category")
	q := r.URL.Query().Get("q")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 0 {
		page = 0
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	if size <= 0 {
		size = 12
	}

	cacheKey := fmt.Sprintf("paged:%s:%s:%d:%d", strings.ToLower(category), strings.ToLower(q), page, size)
	if cached, ok := h.cache.Get(cache.BucketPhotos, cacheKey); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}

	all, err := h.queryPhotos(r.Context(), category, q)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	total := int64(len(all))
	totalPages := int(math.Ceil(float64(total) / float64(size)))
	start := page * size
	if start > len(all) {
		start = len(all)
	}
	end := start + size
	if end > len(all) {
		end = len(all)
	}
	items := all[start:end]
	if items == nil {
		items = []model.PhotoDto{}
	}

	resp := model.PageResponse[model.PhotoDto]{
		Items:         items,
		Page:          page,
		Size:          size,
		TotalElements: total,
		TotalPages:    totalPages,
		First:         page == 0,
		Last:          totalPages == 0 || page >= totalPages-1,
	}

	h.cache.Set(cache.BucketPhotos, cacheKey, resp)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, resp)
}

func (h *PhotoHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if cached, ok := h.cache.Get(cache.BucketPhotos, "id:"+id); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}

	p, err := scanPhoto(h.pool.QueryRow(r.Context(), `SELECT `+photoSelectCols+` FROM photos WHERE id = $1`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Foto no encontrada: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Set(cache.BucketPhotos, "id:"+id, p)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, p)
}

func (h *PhotoHandler) parsePhotoRequest(w http.ResponseWriter, r *http.Request) (model.PhotoDto, string, []byte, bool, bool) {
	var in model.PhotoDto
	in.InStock = true
	in.CameraDetails = &model.CameraSpecsDto{}

	if isMultipart(r) {
		if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
			return in, "", nil, false, false
		}
		if v := formStringPtr(r, "title"); v != nil {
			in.Title = strings.TrimSpace(*v)
		}
		if v := formStringPtr(r, "category"); v != nil {
			in.Category = strings.TrimSpace(*v)
		}
		if v := formFloatPtr(r, "price"); v != nil {
			in.Price = *v
		} else {
			in.Price = 1
		}
		if v := formStringPtr(r, "imageUrl"); v != nil {
			in.ImageURL = strings.TrimSpace(*v)
		}
		if v := formStringPtr(r, "thumbnailUrl"); v != nil {
			in.ThumbnailURL = strings.TrimSpace(*v)
		}
		in.Description = formStringPtr(r, "description")
		in.Dimensions = formStringPtr(r, "dimensions")
		in.TechnicalSheet = formStringPtr(r, "technicalSheet")
		in.Badge = formStringPtr(r, "badge", "locationTag")
		if v := formBoolPtr(r, "inStock"); v != nil {
			in.InStock = *v
		}
		if v := formBoolPtr(r, "featured"); v != nil {
			in.Featured = *v
		}
		in.CameraDetails = &model.CameraSpecsDto{
			Camera:   formStringPtr(r, "camera", "cameraModel", "cameraDetails.camera"),
			Lens:     formStringPtr(r, "lens", "lensModel", "cameraDetails.lens"),
			Aperture: formStringPtr(r, "aperture", "cameraDetails.aperture"),
			Shutter:  formStringPtr(r, "shutter", "shutterSpeed", "cameraDetails.shutter"),
			ISO:      formStringPtr(r, "iso", "cameraDetails.iso"),
		}
		in.X = formFloatPtr(r, "x")
		in.Y = formFloatPtr(r, "y")
		in.Width = formFloatPtr(r, "width")
		in.Height = formFloatPtr(r, "height")
		in.Rotation = formFloatPtr(r, "rotation", "rotate")
		in.ZIndex = formIntPtr(r, "zIndex", "zindex")

		fn, data, hasFile, err := readUploadedFile(r, "file", h.cfg.MaxUploadBytes)
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande", "El archivo excede el tamaño máximo permitido (15MB).")
			return in, "", nil, false, false
		}
		return in, fn, data, hasFile, true
	}

	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return in, "", nil, false, false
	}
	if in.CameraDetails == nil {
		in.CameraDetails = &model.CameraSpecsDto{}
	}
	return in, "", nil, false, true
}

func (h *PhotoHandler) Create(w http.ResponseWriter, r *http.Request) {
	in, filename, fileData, hasFile, ok := h.parsePhotoRequest(w, r)
	if !ok {
		return
	}

	details := map[string]string{}
	if strings.TrimSpace(in.Title) == "" {
		details["title"] = "El título es obligatorio"
	}
	if strings.TrimSpace(in.Category) == "" {
		details["category"] = "La categoría es obligatoria"
	}
	if in.Price <= 0 {
		in.Price = 1
	}
	if len(details) > 0 {
		writeValidationErrors(w, details)
		return
	}

	if hasFile && len(fileData) > 0 {
		u, err := h.storage.StoreFile(r.Context(), filename, fileData, "photos")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		in.ImageURL = u
		in.ThumbnailURL = service.GetThumbnailURL(u)
	}
	if strings.TrimSpace(in.ImageURL) == "" {
		writeValidationErrors(w, map[string]string{"imageUrl": "Debe proporcionar una imagen o URL"})
		return
	}
	if strings.TrimSpace(in.ThumbnailURL) == "" {
		in.ThumbnailURL = service.GetThumbnailURL(in.ImageURL)
	}

	id := fmt.Sprintf("photo-%d-%s", time.Now().UnixMilli(), uuid.NewString()[:4])
	rot := 0.0
	if in.Rotation != nil {
		rot = *in.Rotation
	}
	z := 1
	if in.ZIndex != nil {
		z = *in.ZIndex
	}

	_, err := h.pool.Exec(r.Context(), `
		INSERT INTO photos (
			id, title, category, price, image_url, thumbnail_url,
			description, dimensions, technical_sheet,
			camera, lens, aperture, shutter, iso,
			in_stock, badge, featured, x, y, width, height, rotation, z_index, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,NOW())
	`,
		id, in.Title, in.Category, in.Price, in.ImageURL, in.ThumbnailURL,
		in.Description, in.Dimensions, in.TechnicalSheet,
		in.CameraDetails.Camera, in.CameraDetails.Lens, in.CameraDetails.Aperture, in.CameraDetails.Shutter, in.CameraDetails.ISO,
		in.InStock, in.Badge, in.Featured, in.X, in.Y, in.Width, in.Height, rot, z,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Evict(cache.BucketPhotos, cache.BucketAlbums)
	created, err := scanPhoto(h.pool.QueryRow(r.Context(), `SELECT `+photoSelectCols+` FROM photos WHERE id = $1`, id))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *PhotoHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	curr, err := scanPhoto(h.pool.QueryRow(r.Context(), `SELECT `+photoSelectCols+` FROM photos WHERE id = $1`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Foto no encontrada: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	in, filename, fileData, hasFile, ok := h.parsePhotoRequest(w, r)
	if !ok {
		return
	}

	if strings.TrimSpace(in.Title) != "" {
		curr.Title = strings.TrimSpace(in.Title)
	}
	if strings.TrimSpace(in.Category) != "" {
		curr.Category = strings.TrimSpace(in.Category)
	}
	if in.Price > 0 {
		curr.Price = in.Price
	}
	if strings.TrimSpace(in.ImageURL) != "" {
		curr.ImageURL = strings.TrimSpace(in.ImageURL)
	}
	if strings.TrimSpace(in.ThumbnailURL) != "" {
		curr.ThumbnailURL = strings.TrimSpace(in.ThumbnailURL)
	}
	if in.Description != nil {
		curr.Description = in.Description
	}
	if in.Dimensions != nil {
		curr.Dimensions = in.Dimensions
	}
	if in.TechnicalSheet != nil {
		curr.TechnicalSheet = in.TechnicalSheet
	}
	if in.Badge != nil {
		curr.Badge = in.Badge
	}
	if in.CameraDetails != nil {
		if in.CameraDetails.Camera != nil {
			curr.CameraDetails.Camera = in.CameraDetails.Camera
		}
		if in.CameraDetails.Lens != nil {
			curr.CameraDetails.Lens = in.CameraDetails.Lens
		}
		if in.CameraDetails.Aperture != nil {
			curr.CameraDetails.Aperture = in.CameraDetails.Aperture
		}
		if in.CameraDetails.Shutter != nil {
			curr.CameraDetails.Shutter = in.CameraDetails.Shutter
		}
		if in.CameraDetails.ISO != nil {
			curr.CameraDetails.ISO = in.CameraDetails.ISO
		}
	}
	if in.X != nil {
		curr.X = in.X
	}
	if in.Y != nil {
		curr.Y = in.Y
	}
	if in.Width != nil {
		curr.Width = in.Width
	}
	if in.Height != nil {
		curr.Height = in.Height
	}
	if in.Rotation != nil {
		curr.Rotation = in.Rotation
	}
	if in.ZIndex != nil {
		curr.ZIndex = in.ZIndex
	}

	if hasFile && len(fileData) > 0 {
		oldURL := curr.ImageURL
		u, err := h.storage.StoreFile(r.Context(), filename, fileData, "photos")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		curr.ImageURL = u
		curr.ThumbnailURL = service.GetThumbnailURL(u)
		if oldURL != "" && oldURL != u {
			go h.storage.DeleteFile(context.Background(), oldURL)
		}
	}

	_, err = h.pool.Exec(r.Context(), `
		UPDATE photos SET
			title=$1, category=$2, price=$3, image_url=$4, thumbnail_url=$5,
			description=$6, dimensions=$7, technical_sheet=$8,
			camera=$9, lens=$10, aperture=$11, shutter=$12, iso=$13,
			in_stock=$14, badge=$15, featured=$16,
			x=$17, y=$18, width=$19, height=$20, rotation=$21, z_index=$22
		WHERE id=$23
	`,
		curr.Title, curr.Category, curr.Price, curr.ImageURL, curr.ThumbnailURL,
		curr.Description, curr.Dimensions, curr.TechnicalSheet,
		curr.CameraDetails.Camera, curr.CameraDetails.Lens, curr.CameraDetails.Aperture, curr.CameraDetails.Shutter, curr.CameraDetails.ISO,
		curr.InStock, curr.Badge, curr.Featured,
		curr.X, curr.Y, curr.Width, curr.Height, curr.Rotation, curr.ZIndex, id,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Evict(cache.BucketPhotos, cache.BucketAlbums)
	writeJSON(w, http.StatusOK, curr)
}

func (h *PhotoHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	// Check photos first
	var imgURL string
	err := h.pool.QueryRow(r.Context(), `SELECT image_url FROM photos WHERE id = $1`, id).Scan(&imgURL)
	if err == nil {
		_, _ = h.pool.Exec(r.Context(), `DELETE FROM photos WHERE id = $1`, id)
		if imgURL != "" {
			go h.storage.DeleteFile(context.Background(), imgURL)
		}
		h.cache.Evict(cache.BucketPhotos, cache.BucketAlbums)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Fallback: album_photos
	err = h.pool.QueryRow(r.Context(), `SELECT image_url FROM album_photos WHERE id = $1`, id).Scan(&imgURL)
	if err == nil {
		_, _ = h.pool.Exec(r.Context(), `DELETE FROM album_photos WHERE id = $1`, id)
		if imgURL != "" {
			go h.storage.DeleteFile(context.Background(), imgURL)
		}
		h.cache.Evict(cache.BucketPhotos, cache.BucketAlbums)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	writeError(w, http.StatusNotFound, "Recurso no encontrado", "Foto no encontrada: "+id)
}

func (h *PhotoHandler) Reorder(w http.ResponseWriter, r *http.Request) {
	var body model.ReorderPhotosDto
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}
	for _, it := range body.Items {
		if strings.TrimSpace(it.ID) != "" {
			_, _ = h.pool.Exec(r.Context(), `UPDATE album_photos SET display_order = $1 WHERE id = $2`, it.Order, it.ID)
		}
	}
	h.cache.Evict(cache.BucketPhotos, cache.BucketAlbums)
	w.WriteHeader(http.StatusOK)
}

func (h *PhotoHandler) UpdateLayout(w http.ResponseWriter, r *http.Request) {
	var layouts []model.PhotoLayoutDto
	if err := json.NewDecoder(r.Body).Decode(&layouts); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}

	for _, item := range layouts {
		if strings.TrimSpace(item.ID) == "" {
			continue
		}
		tag, _ := h.pool.Exec(r.Context(), `
			UPDATE album_photos SET
				x = COALESCE($1, x),
				y = COALESCE($2, y),
				width = COALESCE($3, width),
				height = COALESCE($4, height),
				z_index = COALESCE($5, z_index),
				rotation = COALESCE($6, rotation)
			WHERE id = $7
		`, item.X, item.Y, item.Width, item.Height, item.ZIndex, item.Rotation, item.ID)
		if tag.RowsAffected() == 0 {
			_, _ = h.pool.Exec(r.Context(), `
				UPDATE photos SET
					x = COALESCE($1, x),
					y = COALESCE($2, y),
					width = COALESCE($3, width),
					height = COALESCE($4, height),
					z_index = COALESCE($5, z_index),
					rotation = COALESCE($6, rotation)
				WHERE id = $7
			`, item.X, item.Y, item.Width, item.Height, item.ZIndex, item.Rotation, item.ID)
		}
	}

	h.cache.Evict(cache.BucketPhotos, cache.BucketAlbums)
	w.WriteHeader(http.StatusOK)
}
