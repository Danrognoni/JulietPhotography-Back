package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

type AlbumHandler struct {
	pool    *pgxpool.Pool
	cache   *cache.Store
	storage *service.StorageService
	cfg     *config.Config
}

func NewAlbumHandler(pool *pgxpool.Pool, c *cache.Store, storage *service.StorageService, cfg *config.Config) *AlbumHandler {
	return &AlbumHandler{pool: pool, cache: c, storage: storage, cfg: cfg}
}

func (h *AlbumHandler) loadAlbumPhotos(ctx context.Context, albumID string) ([]model.AlbumPhotoDto, error) {
	rows, err := h.pool.Query(ctx, `
		SELECT id, album_id, image_url, caption, COALESCE(orientation, 'portrait'),
			COALESCE(display_order, 0), x, y, width, height, COALESCE(rotation, 0.0), COALESCE(z_index, 1), created_at
		FROM album_photos
		WHERE album_id = $1
		ORDER BY display_order ASC, created_at ASC
	`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	photos := make([]model.AlbumPhotoDto, 0)
	for rows.Next() {
		var p model.AlbumPhotoDto
		var rot float64
		var z int
		var created time.Time
		if err := rows.Scan(
			&p.ID, &p.AlbumID, &p.ImageURL, &p.Caption, &p.Orientation,
			&p.DisplayOrder, &p.X, &p.Y, &p.Width, &p.Height, &rot, &z, &created,
		); err != nil {
			return nil, err
		}
		p.Order = p.DisplayOrder
		p.Rotation = model.FloatPtr(rot)
		p.ZIndex = model.IntPtr(z)
		p.CreatedAt = model.FormatTimestamp(created)
		photos = append(photos, p)
	}
	return photos, nil
}

func (h *AlbumHandler) loadAlbumPhotoURLs(ctx context.Context, albumID string) []string {
	rows, err := h.pool.Query(ctx, `SELECT photo_url FROM album_photo_urls WHERE album_id = $1`, albumID)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	urls := make([]string, 0)
	for rows.Next() {
		var u *string
		if err := rows.Scan(&u); err == nil && u != nil && *u != "" {
			urls = append(urls, *u)
		}
	}
	return urls
}

func (h *AlbumHandler) buildAlbumDto(ctx context.Context, row pgx.Row) (*model.AlbumDto, error) {
	var a model.AlbumDto
	var cat *string
	var rot *float64
	var z *int
	var created, updated time.Time
	err := row.Scan(
		&a.ID, &a.Name, &a.Subtitle, &cat, &a.Description, &a.CoverImage,
		&a.DisplayOrder, &a.XPos, &a.YPos, &a.Width, &a.Height, &rot, &z,
		&a.BackgroundColor, &created, &updated,
	)
	if err != nil {
		return nil, err
	}
	a.Title = a.Name
	a.CoverImageURL = a.CoverImage
	a.Order = a.DisplayOrder
	if cat != nil && strings.TrimSpace(*cat) != "" {
		a.Category = *cat
	} else {
		a.Category = a.Name
	}
	if rot != nil {
		a.Rotation = rot
	} else {
		a.Rotation = model.FloatPtr(0)
	}
	if z != nil {
		a.ZIndex = z
	} else {
		a.ZIndex = model.IntPtr(1)
	}
	a.CreatedAt = model.FormatTimestamp(created)
	a.UpdatedAt = model.FormatTimestamp(updated)

	photos, err := h.loadAlbumPhotos(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	a.Photos = photos
	a.PhotoURLs = h.loadAlbumPhotoURLs(ctx, a.ID)

	if len(photos) > 0 {
		a.Count = len(photos)
	} else {
		var cnt int
		_ = h.pool.QueryRow(ctx, `SELECT COUNT(*) FROM photos WHERE LOWER(category) = LOWER($1)`, a.Name).Scan(&cnt)
		a.Count = cnt
	}
	return &a, nil
}

func (h *AlbumHandler) findAlbumByIDOrName(ctx context.Context, idOrName string) (*model.AlbumDto, error) {
	row := h.pool.QueryRow(ctx, `
		SELECT id, name, subtitle, category, description, cover_image,
			COALESCE(display_order, 0), x_pos, y_pos, width, height, rotation, z_index,
			background_color, created_at, updated_at
		FROM albums
		WHERE id = $1 OR LOWER(name) = LOWER($1)
		ORDER BY CASE WHEN id = $1 THEN 0 ELSE 1 END
		LIMIT 1
	`, idOrName)
	return h.buildAlbumDto(ctx, row)
}

func (h *AlbumHandler) List(w http.ResponseWriter, r *http.Request) {
	if cached, ok := h.cache.Get(cache.BucketAlbums, "all"); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}

	rows, err := h.pool.Query(r.Context(), `
		SELECT id, name, subtitle, category, description, cover_image,
			COALESCE(display_order, 0), x_pos, y_pos, width, height, rotation, z_index,
			background_color, created_at, updated_at
		FROM albums
		ORDER BY display_order ASC, created_at ASC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	defer rows.Close()

	// Collect base rows first before issuing nested queries (avoids holding connection busy)
	type baseAlbum struct {
		a       model.AlbumDto
		cat     *string
		created time.Time
		updated time.Time
	}
	var list []baseAlbum
	for rows.Next() {
		var item baseAlbum
		var rot *float64
		var z *int
		if err := rows.Scan(
			&item.a.ID, &item.a.Name, &item.a.Subtitle, &item.cat, &item.a.Description, &item.a.CoverImage,
			&item.a.DisplayOrder, &item.a.XPos, &item.a.YPos, &item.a.Width, &item.a.Height, &rot, &z,
			&item.a.BackgroundColor, &item.created, &item.updated,
		); err != nil {
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
		item.a.Title = item.a.Name
		item.a.CoverImageURL = item.a.CoverImage
		item.a.Order = item.a.DisplayOrder
		if item.cat != nil && strings.TrimSpace(*item.cat) != "" {
			item.a.Category = *item.cat
		} else {
			item.a.Category = item.a.Name
		}
		if rot != nil {
			item.a.Rotation = rot
		} else {
			item.a.Rotation = model.FloatPtr(0)
		}
		if z != nil {
			item.a.ZIndex = z
		} else {
			item.a.ZIndex = model.IntPtr(1)
		}
		item.a.CreatedAt = model.FormatTimestamp(item.created)
		item.a.UpdatedAt = model.FormatTimestamp(item.updated)
		list = append(list, item)
	}
	rows.Close()

	result := make([]model.AlbumDto, 0, len(list))
	for _, item := range list {
		photos, err := h.loadAlbumPhotos(r.Context(), item.a.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
		item.a.Photos = photos
		item.a.PhotoURLs = h.loadAlbumPhotoURLs(r.Context(), item.a.ID)
		if len(photos) > 0 {
			item.a.Count = len(photos)
		} else {
			var cnt int
			_ = h.pool.QueryRow(r.Context(), `SELECT COUNT(*) FROM photos WHERE LOWER(category) = LOWER($1)`, item.a.Name).Scan(&cnt)
			item.a.Count = cnt
		}
		result = append(result, item.a)
	}

	h.cache.Set(cache.BucketAlbums, "all", result)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, result)
}

func (h *AlbumHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if cached, ok := h.cache.Get(cache.BucketAlbums, "id:"+strings.ToLower(id)); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}

	album, err := h.findAlbumByIDOrName(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Álbum no encontrado: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Set(cache.BucketAlbums, "id:"+strings.ToLower(id), album)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, album)
}

func (h *AlbumHandler) parseAlbumRequest(w http.ResponseWriter, r *http.Request) (model.AlbumInput, string, []byte, bool, bool) {
	var in model.AlbumInput
	if isMultipart(r) {
		if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
			return in, "", nil, false, false
		}
		if t := formStringPtr(r, "title"); t != nil && strings.TrimSpace(*t) != "" {
			in.Name = strings.TrimSpace(*t)
		} else if n := formStringPtr(r, "name"); n != nil {
			in.Name = strings.TrimSpace(*n)
		}
		in.Subtitle = formStringPtr(r, "subtitle")
		in.Category = formStringPtr(r, "category")
		in.Description = formStringPtr(r, "description")
		in.CoverImage = formStringPtr(r, "coverImageUrl", "coverImage")
		in.DisplayOrder = formIntPtr(r, "order", "displayOrder")
		in.XPos = formFloatPtr(r, "xPos", "x", "x_pos")
		in.YPos = formFloatPtr(r, "yPos", "y", "y_pos")
		in.Width = formFloatPtr(r, "width")
		in.Height = formFloatPtr(r, "height")
		in.Rotation = formFloatPtr(r, "rotation", "rotate", "rot")
		in.ZIndex = formIntPtr(r, "zIndex", "zindex", "z_index")
		in.BackgroundColor = formStringPtr(r, "backgroundColor", "background_color", "bgColor")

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
	return in, "", nil, false, true
}

func (h *AlbumHandler) Create(w http.ResponseWriter, r *http.Request) {
	in, filename, fileData, hasFile, ok := h.parseAlbumRequest(w, r)
	if !ok {
		return
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeValidationErrors(w, map[string]string{"name": "El nombre del álbum es obligatorio"})
		return
	}

	id := slugify(name)
	var exists bool
	_ = h.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM albums WHERE id = $1)`, id).Scan(&exists)
	if exists {
		id = id + "-" + uuid.NewString()[:6]
	}

	coverURL := in.CoverImage
	if hasFile && len(fileData) > 0 {
		u, err := h.storage.StoreFile(r.Context(), filename, fileData, "albums")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		coverURL = &u
	}

	category := name
	if in.Category != nil && strings.TrimSpace(*in.Category) != "" {
		category = strings.TrimSpace(*in.Category)
	}

	displayOrder := 0
	if in.DisplayOrder != nil {
		displayOrder = *in.DisplayOrder
	} else {
		var maxOrd int
		_ = h.pool.QueryRow(r.Context(), `SELECT COALESCE(MAX(display_order), 0) + 1 FROM albums`).Scan(&maxOrd)
		displayOrder = maxOrd
	}

	rot := 0.0
	if in.Rotation != nil {
		rot = *in.Rotation
	}
	zIndex := 1
	if in.ZIndex != nil {
		zIndex = *in.ZIndex
	}

	_, err := h.pool.Exec(r.Context(), `
		INSERT INTO albums (
			id, name, subtitle, category, description, cover_image,
			display_order, x_pos, y_pos, width, height, rotation, z_index, background_color,
			created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,NOW(),NOW())
	`,
		id, name, in.Subtitle, category, in.Description, coverURL,
		displayOrder, in.XPos, in.YPos, in.Width, in.Height, rot, zIndex, in.BackgroundColor,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
	created, err := h.findAlbumByIDOrName(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *AlbumHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	curr, err := h.findAlbumByIDOrName(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Álbum no encontrado: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	in, filename, fileData, hasFile, ok := h.parseAlbumRequest(w, r)
	if !ok {
		return
	}

	oldName := curr.Name
	newName := curr.Name
	if strings.TrimSpace(in.Name) != "" {
		newName = strings.TrimSpace(in.Name)
	}
	subtitle := curr.Subtitle
	if in.Subtitle != nil {
		subtitle = in.Subtitle
	}
	category := curr.Category
	if in.Category != nil && strings.TrimSpace(*in.Category) != "" {
		category = strings.TrimSpace(*in.Category)
	} else if newName != oldName {
		category = newName
	}
	desc := curr.Description
	if in.Description != nil {
		desc = in.Description
	}
	coverURL := curr.CoverImage
	if in.CoverImage != nil {
		coverURL = in.CoverImage
	}
	if hasFile && len(fileData) > 0 {
		oldCover := ""
		if curr.CoverImage != nil {
			oldCover = *curr.CoverImage
		}
		u, err := h.storage.StoreFile(r.Context(), filename, fileData, "albums")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		coverURL = &u
		if oldCover != "" && oldCover != u {
			go h.storage.DeleteFile(context.Background(), oldCover)
		}
	}

	displayOrder := curr.DisplayOrder
	if in.DisplayOrder != nil {
		displayOrder = *in.DisplayOrder
	}
	xPos := curr.XPos
	if in.XPos != nil {
		xPos = in.XPos
	}
	yPos := curr.YPos
	if in.YPos != nil {
		yPos = in.YPos
	}
	width := curr.Width
	if in.Width != nil {
		width = in.Width
	}
	height := curr.Height
	if in.Height != nil {
		height = in.Height
	}
	rot := curr.Rotation
	if in.Rotation != nil {
		rot = in.Rotation
	}
	zIndex := curr.ZIndex
	if in.ZIndex != nil {
		zIndex = in.ZIndex
	}
	bgColor := curr.BackgroundColor
	if in.BackgroundColor != nil {
		bgColor = in.BackgroundColor
	}

	_, err = h.pool.Exec(r.Context(), `
		UPDATE albums SET
			name=$1, subtitle=$2, category=$3, description=$4, cover_image=$5,
			display_order=$6, x_pos=$7, y_pos=$8, width=$9, height=$10, rotation=$11, z_index=$12,
			background_color=$13, updated_at=NOW()
		WHERE id=$14
	`, newName, subtitle, category, desc, coverURL, displayOrder, xPos, yPos, width, height, rot, zIndex, bgColor, curr.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	if oldName != newName {
		_, _ = h.pool.Exec(r.Context(), `UPDATE photos SET category = $1 WHERE LOWER(category) = LOWER($2)`, newName, oldName)
	}

	h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
	updated, err := h.findAlbumByIDOrName(r.Context(), curr.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *AlbumHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	album, err := h.findAlbumByIDOrName(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Álbum no encontrado: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	// Collect files to delete asynchronously
	var urlsToDelete []string
	if album.CoverImage != nil && *album.CoverImage != "" {
		urlsToDelete = append(urlsToDelete, *album.CoverImage)
	}
	for _, p := range album.Photos {
		if p.ImageURL != "" {
			urlsToDelete = append(urlsToDelete, p.ImageURL)
		}
	}

	_, err = h.pool.Exec(r.Context(), `DELETE FROM album_photos WHERE album_id = $1`, album.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	_, _ = h.pool.Exec(r.Context(), `DELETE FROM album_photo_urls WHERE album_id = $1`, album.ID)
	_, err = h.pool.Exec(r.Context(), `DELETE FROM albums WHERE id = $1`, album.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	if len(urlsToDelete) > 0 {
		go func(urls []string) {
			for _, u := range urls {
				h.storage.DeleteFile(context.Background(), u)
			}
		}(urlsToDelete)
	}

	h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
	w.WriteHeader(http.StatusNoContent)
}

func (h *AlbumHandler) AddPhotos(w http.ResponseWriter, r *http.Request) {
	albumID := chi.URLParam(r, "id")
	album, err := h.findAlbumByIDOrName(r.Context(), albumID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Álbum no encontrado: "+albumID)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	var maxOrder int
	_ = h.pool.QueryRow(r.Context(), `SELECT COALESCE(MAX(display_order), 0) FROM album_photos WHERE album_id = $1`, album.ID).Scan(&maxOrder)

	if isMultipart(r) {
		if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes*10) {
			return
		}
		caption := formStringPtr(r, "caption")
		orientation := "portrait"
		if o := formStringPtr(r, "orientation"); o != nil && strings.TrimSpace(*o) != "" {
			orientation = strings.TrimSpace(*o)
		}

		fileHeaders := r.MultipartForm.File["files"]
		if len(fileHeaders) == 0 {
			fileHeaders = r.MultipartForm.File["file"]
		}
		if len(fileHeaders) == 0 {
			writeError(w, http.StatusBadRequest, "Parámetro Inválido", "Debe adjuntar al menos un archivo en 'files'")
			return
		}

		created := make([]model.AlbumPhotoDto, 0, len(fileHeaders))
		for _, fh := range fileHeaders {
			if fh.Size > h.cfg.MaxUploadBytes {
				writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande",
					"El archivo excede el tamaño máximo permitido (15MB). Utilice la compresión automática en cliente.")
				return
			}
			f, err := fh.Open()
			if err != nil {
				writeError(w, http.StatusBadRequest, "Parámetro Inválido", err.Error())
				return
			}
			data, err := io.ReadAll(io.LimitReader(f, h.cfg.MaxUploadBytes+1))
			f.Close()
			if err != nil || int64(len(data)) > h.cfg.MaxUploadBytes {
				writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande", "Archivo demasiado grande")
				return
			}

			uploadedURL, err := h.storage.StoreFile(r.Context(), fh.Filename, data, "albums/"+album.ID)
			if err != nil {
				writeStorageOrInternalError(w, err)
				return
			}

			maxOrder++
			photoID := uuid.NewString()
			now := time.Now()
			_, err = h.pool.Exec(r.Context(), `
				INSERT INTO album_photos (id, album_id, image_url, caption, orientation, display_order, z_index, rotation, created_at)
				VALUES ($1,$2,$3,$4,$5,$6,1,0.0,$7)
			`, photoID, album.ID, uploadedURL, caption, orientation, maxOrder, now)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
				return
			}

			created = append(created, model.AlbumPhotoDto{
				ID:           photoID,
				AlbumID:      album.ID,
				ImageURL:     uploadedURL,
				Caption:      caption,
				Orientation:  orientation,
				DisplayOrder: maxOrder,
				Order:        maxOrder,
				Rotation:     model.FloatPtr(0),
				ZIndex:       model.IntPtr(1),
				CreatedAt:    model.FormatTimestamp(now),
			})
		}

		h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
		writeJSON(w, http.StatusCreated, created)
		return
	}

	// Single JSON photo
	var in model.AlbumPhotoDto
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}
	if strings.TrimSpace(in.ImageURL) == "" {
		writeValidationErrors(w, map[string]string{"imageUrl": "imageUrl es obligatorio"})
		return
	}
	orientation := strings.TrimSpace(in.Orientation)
	if orientation == "" {
		orientation = "portrait"
	}
	maxOrder++
	photoID := uuid.NewString()
	now := time.Now()
	_, err = h.pool.Exec(r.Context(), `
		INSERT INTO album_photos (id, album_id, image_url, caption, orientation, display_order, x, y, width, height, z_index, rotation, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,COALESCE($11,1),COALESCE($12,0.0),$13)
	`, photoID, album.ID, strings.TrimSpace(in.ImageURL), in.Caption, orientation, maxOrder, in.X, in.Y, in.Width, in.Height, in.ZIndex, in.Rotation, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
	writeJSON(w, http.StatusCreated, model.AlbumPhotoDto{
		ID:           photoID,
		AlbumID:      album.ID,
		ImageURL:     strings.TrimSpace(in.ImageURL),
		Caption:      in.Caption,
		Orientation:  orientation,
		DisplayOrder: maxOrder,
		Order:        maxOrder,
		X:            in.X,
		Y:            in.Y,
		Width:        in.Width,
		Height:       in.Height,
		Rotation:     model.FloatPtr(0),
		ZIndex:       model.IntPtr(1),
		CreatedAt:    model.FormatTimestamp(now),
	})
}

func (h *AlbumHandler) DeletePhoto(w http.ResponseWriter, r *http.Request) {
	albumID := chi.URLParam(r, "id")
	photoID := chi.URLParam(r, "photoId")

	// 1. Check album_photos
	var imgURL string
	err := h.pool.QueryRow(r.Context(), `SELECT image_url FROM album_photos WHERE id = $1`, photoID).Scan(&imgURL)
	if err == nil {
		_, _ = h.pool.Exec(r.Context(), `DELETE FROM album_photos WHERE id = $1`, photoID)
		if imgURL != "" {
			go h.storage.DeleteFile(context.Background(), imgURL)
		}
		h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// 2. Fallback: album_photo_urls
	tag, _ := h.pool.Exec(r.Context(), `DELETE FROM album_photo_urls WHERE album_id = $1 AND photo_url = $2`, albumID, photoID)
	if tag.RowsAffected() > 0 {
		h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// 3. Fallback: standalone photos table
	err = h.pool.QueryRow(r.Context(), `SELECT image_url FROM photos WHERE id = $1`, photoID).Scan(&imgURL)
	if err == nil {
		_, _ = h.pool.Exec(r.Context(), `DELETE FROM photos WHERE id = $1`, photoID)
		if imgURL != "" {
			go h.storage.DeleteFile(context.Background(), imgURL)
		}
		h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	writeError(w, http.StatusNotFound, "Recurso no encontrado", fmt.Sprintf("Foto no encontrada: %s", photoID))
}

func (h *AlbumHandler) ReorderPhotos(w http.ResponseWriter, r *http.Request) {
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
	h.cache.Evict(cache.BucketAlbums, cache.BucketPhotos)
	w.WriteHeader(http.StatusOK)
}

func (h *AlbumHandler) UpdateLayout(w http.ResponseWriter, r *http.Request) {
	var layouts []model.AlbumLayoutDto
	if err := json.NewDecoder(r.Body).Decode(&layouts); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}

	for _, item := range layouts {
		if strings.TrimSpace(item.ID) == "" {
			continue
		}
		_, _ = h.pool.Exec(r.Context(), `
			UPDATE albums SET
				x_pos = COALESCE($1, x_pos),
				y_pos = COALESCE($2, y_pos),
				width = COALESCE($3, width),
				height = COALESCE($4, height),
				rotation = COALESCE($5, rotation),
				z_index = COALESCE($6, z_index),
				background_color = COALESCE($7, background_color),
				updated_at = NOW()
			WHERE id = $8 OR LOWER(name) = LOWER($8)
		`, item.XPos, item.YPos, item.Width, item.Height, item.Rotation, item.ZIndex, item.BackgroundColor, item.ID)
	}

	h.cache.Evict(cache.BucketAlbums)
	w.WriteHeader(http.StatusOK)
}
