package handler

import (
	"context"
	"encoding/json"
	"errors"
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

type PhysicalStoreHandler struct {
	pool    *pgxpool.Pool
	cache   *cache.Store
	storage *service.StorageService
	mp      *service.MercadoPagoService
	cfg     *config.Config
}

func NewPhysicalStoreHandler(pool *pgxpool.Pool, c *cache.Store, storage *service.StorageService, mp *service.MercadoPagoService, cfg *config.Config) *PhysicalStoreHandler {
	return &PhysicalStoreHandler{pool: pool, cache: c, storage: storage, mp: mp, cfg: cfg}
}

func (h *PhysicalStoreHandler) ensureSeedPhysicalPhotos(ctx context.Context) {
	var cnt int64
	if err := h.pool.QueryRow(ctx, `SELECT COUNT(*) FROM physical_photos`).Scan(&cnt); err != nil || cnt > 0 {
		return
	}
	defaults := []struct {
		id    string
		title string
		img   string
		price float64
		attrs string
		ord   int
	}{
		{
			"phys-001", "Horizonte Atlántico I",
			"https://res.cloudinary.com/xsfcv0a8/image/upload/v1788912387/site/hgfjbhijsam2hf78i3bb.jpg",
			45000, `[{"label":"Tamaño","value":"40x60 cm"},{"label":"Papel / Soporte","value":"Algodón Hahnemühle 308g"},{"label":"Edición / Tirada","value":"Edición limitada de 15 copias"}]`, 0,
		},
		{
			"phys-002", "Luz de Otoño",
			"https://res.cloudinary.com/xsfcv0a8/image/upload/v1788656197/site/lobtvkppkun6meckqaxn.jpg",
			38000, `[{"label":"Tamaño","value":"30x45 cm"},{"label":"Papel / Soporte","value":"Fine Art Mate 310g"},{"label":"Firma de Autor","value":"Firmada y numerada al dorso"}]`, 1,
		},
		{
			"phys-003", "Silencio en Movimiento",
			"https://res.cloudinary.com/xsfcv0a8/image/upload/v1788656154/site/lvocwcaiykaddo0byyjj.jpg",
			52000, `[{"label":"Tamaño","value":"50x70 cm"},{"label":"Tipo de Marco","value":"Marco varilla chata madera paraíso"},{"label":"Acabado","value":"Vidrio antireflejo"}]`, 2,
		},
	}
	for _, d := range defaults {
		_, _ = h.pool.Exec(ctx, `
			INSERT INTO physical_photos (id, title, image_url, price, currency, is_active, is_sold_out, custom_attributes_json, display_order, created_at)
			VALUES ($1,$2,$3,$4,'ARS',TRUE,FALSE,$5,$6,NOW())
			ON CONFLICT (id) DO NOTHING
		`, d.id, d.title, d.img, d.price, d.attrs, d.ord)
	}
}

func scanPhysicalPhoto(scanner interface{ Scan(dest ...any) error }) (model.PhysicalPhotoDto, error) {
	var p model.PhysicalPhotoDto
	var attrsJSON *string
	var created time.Time
	err := scanner.Scan(
		&p.ID, &p.Title, &p.ImageURL, &p.Price, &p.Currency,
		&p.IsActive, &p.IsSoldOut, &p.MercadoPagoURL, &attrsJSON, &p.DisplayOrder, &created,
	)
	if err != nil {
		return p, err
	}
	p.CreatedAt = model.FormatTimestamp(created)
	p.CustomAttributes = []model.CustomAttributeDto{}
	if attrsJSON != nil && strings.TrimSpace(*attrsJSON) != "" {
		var parsed []model.CustomAttributeDto
		if err := json.Unmarshal([]byte(*attrsJSON), &parsed); err == nil && parsed != nil {
			p.CustomAttributes = parsed
		}
	}
	return p, nil
}

func (h *PhysicalStoreHandler) ListPublic(w http.ResponseWriter, r *http.Request) {
	if cached, ok := h.cache.Get(cache.BucketPhysical, "public"); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}
	h.ensureSeedPhysicalPhotos(r.Context())

	rows, err := h.pool.Query(r.Context(), `
		SELECT id, title, image_url, price, currency, is_active, is_sold_out,
			mercado_pago_url, custom_attributes_json, display_order, created_at
		FROM physical_photos
		WHERE is_active = TRUE
		ORDER BY display_order ASC, created_at DESC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	defer rows.Close()

	list := make([]model.PhysicalPhotoDto, 0)
	for rows.Next() {
		p, err := scanPhysicalPhoto(rows)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
		list = append(list, p)
	}
	h.cache.Set(cache.BucketPhysical, "public", list)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, list)
}

func (h *PhysicalStoreHandler) ListAdmin(w http.ResponseWriter, r *http.Request) {
	h.ensureSeedPhysicalPhotos(r.Context())
	rows, err := h.pool.Query(r.Context(), `
		SELECT id, title, image_url, price, currency, is_active, is_sold_out,
			mercado_pago_url, custom_attributes_json, display_order, created_at
		FROM physical_photos
		ORDER BY display_order ASC, created_at DESC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	defer rows.Close()

	list := make([]model.PhysicalPhotoDto, 0)
	for rows.Next() {
		p, err := scanPhysicalPhoto(rows)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
			return
		}
		list = append(list, p)
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *PhysicalStoreHandler) getPhysicalPhotoByID(ctx context.Context, id string) (*model.PhysicalPhotoDto, error) {
	p, err := scanPhysicalPhoto(h.pool.QueryRow(ctx, `
		SELECT id, title, image_url, price, currency, is_active, is_sold_out,
			mercado_pago_url, custom_attributes_json, display_order, created_at
		FROM physical_photos WHERE id = $1
	`, id))
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (h *PhysicalStoreHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p, err := h.getPhysicalPhotoByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Foto física no encontrada: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, p)
}

func (h *PhysicalStoreHandler) CreatePreference(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	qty := 1
	if raw := r.URL.Query().Get("quantity"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			qty = parsed
		}
	}

	photo, err := h.getPhysicalPhotoByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Foto física no encontrada: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	pref, err := h.mp.CreatePhysicalPhotoPreference(r.Context(), photo, qty)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "precio") {
			writeError(w, http.StatusBadRequest, "Parámetro Inválido", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, pref)
}

func (h *PhysicalStoreHandler) parsePhysicalPhotoRequest(w http.ResponseWriter, r *http.Request) (model.PhysicalPhotoDto, *bool, *bool, string, []byte, bool, bool) {
	var in model.PhysicalPhotoDto
	in.Currency = "ARS"
	in.CustomAttributes = []model.CustomAttributeDto{}
	var activePtr, soldOutPtr *bool

	if isMultipart(r) {
		if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
			return in, nil, nil, "", nil, false, false
		}
		if v := formStringPtr(r, "title"); v != nil {
			in.Title = strings.TrimSpace(*v)
		}
		if v := formFloatPtr(r, "price"); v != nil {
			in.Price = *v
		}
		if v := formStringPtr(r, "currency"); v != nil && strings.TrimSpace(*v) != "" {
			in.Currency = strings.TrimSpace(*v)
		}
		if v := formStringPtr(r, "imageUrl"); v != nil {
			in.ImageURL = strings.TrimSpace(*v)
		}
		activePtr = formBoolPtr(r, "isActive")
		soldOutPtr = formBoolPtr(r, "isSoldOut")
		in.MercadoPagoURL = formStringPtr(r, "mercadoPagoUrl")
		if v := formIntPtr(r, "displayOrder"); v != nil {
			in.DisplayOrder = *v
		}
		if rawAttrs := formStringPtr(r, "customAttributesJson", "customAttributes"); rawAttrs != nil && strings.TrimSpace(*rawAttrs) != "" {
			var attrs []model.CustomAttributeDto
			if err := json.Unmarshal([]byte(*rawAttrs), &attrs); err == nil {
				in.CustomAttributes = attrs
			}
		}
		fn, data, hasFile, err := readUploadedFile(r, "file", h.cfg.MaxUploadBytes)
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande", "Archivo demasiado grande")
			return in, nil, nil, "", nil, false, false
		}
		return in, activePtr, soldOutPtr, fn, data, hasFile, true
	}

	var raw map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return in, nil, nil, "", nil, false, false
	}
	rawBytes, _ := json.Marshal(raw)
	_ = json.Unmarshal(rawBytes, &in)
	if v, ok := raw["isActive"]; ok {
		var b bool
		if json.Unmarshal(v, &b) == nil {
			activePtr = &b
		}
	}
	if v, ok := raw["isSoldOut"]; ok {
		var b bool
		if json.Unmarshal(v, &b) == nil {
			soldOutPtr = &b
		}
	}
	return in, activePtr, soldOutPtr, "", nil, false, true
}

func (h *PhysicalStoreHandler) Create(w http.ResponseWriter, r *http.Request) {
	in, activePtr, soldOutPtr, fn, data, hasFile, ok := h.parsePhysicalPhotoRequest(w, r)
	if !ok {
		return
	}

	details := map[string]string{}
	if strings.TrimSpace(in.Title) == "" {
		details["title"] = "El título es obligatorio"
	}
	if in.Price <= 0 {
		details["price"] = "El precio debe ser mayor a 0"
	}
	if len(details) > 0 {
		writeValidationErrors(w, details)
		return
	}

	if hasFile && len(data) > 0 {
		u, err := h.storage.StoreFile(r.Context(), fn, data, "physical-photos")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		in.ImageURL = u
	}
	if strings.TrimSpace(in.ImageURL) == "" {
		writeValidationErrors(w, map[string]string{"imageUrl": "La imagen es obligatoria"})
		return
	}

	isActive := true
	if activePtr != nil {
		isActive = *activePtr
	}
	isSoldOut := false
	if soldOutPtr != nil {
		isSoldOut = *soldOutPtr
	}
	currency := strings.TrimSpace(in.Currency)
	if currency == "" {
		currency = "ARS"
	}
	if in.CustomAttributes == nil {
		in.CustomAttributes = []model.CustomAttributeDto{}
	}
	attrsBytes, _ := json.Marshal(in.CustomAttributes)

	id := "phys-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	now := time.Now()
	_, err := h.pool.Exec(r.Context(), `
		INSERT INTO physical_photos (
			id, title, image_url, price, currency, is_active, is_sold_out,
			mercado_pago_url, custom_attributes_json, display_order, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
	`, id, strings.TrimSpace(in.Title), strings.TrimSpace(in.ImageURL), in.Price, currency, isActive, isSoldOut, in.MercadoPagoURL, string(attrsBytes), in.DisplayOrder, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Evict(cache.BucketPhysical)
	created, _ := h.getPhysicalPhotoByID(r.Context(), id)
	writeJSON(w, http.StatusCreated, created)
}

func (h *PhysicalStoreHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	curr, err := h.getPhysicalPhotoByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Recurso no encontrado", "Foto física no encontrada: "+id)
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	in, activePtr, soldOutPtr, fn, data, hasFile, ok := h.parsePhysicalPhotoRequest(w, r)
	if !ok {
		return
	}

	if strings.TrimSpace(in.Title) != "" {
		curr.Title = strings.TrimSpace(in.Title)
	}
	if in.Price > 0 {
		curr.Price = in.Price
	}
	if strings.TrimSpace(in.Currency) != "" {
		curr.Currency = strings.TrimSpace(in.Currency)
	}
	if strings.TrimSpace(in.ImageURL) != "" {
		curr.ImageURL = strings.TrimSpace(in.ImageURL)
	}
	if activePtr != nil {
		curr.IsActive = *activePtr
	}
	if soldOutPtr != nil {
		curr.IsSoldOut = *soldOutPtr
	}
	if in.MercadoPagoURL != nil {
		curr.MercadoPagoURL = in.MercadoPagoURL
	}
	if in.CustomAttributes != nil {
		curr.CustomAttributes = in.CustomAttributes
	}
	if hasFile && len(data) > 0 {
		u, err := h.storage.StoreFile(r.Context(), fn, data, "physical-photos")
		if err != nil {
			writeStorageOrInternalError(w, err)
			return
		}
		curr.ImageURL = u
	}

	attrsBytes, _ := json.Marshal(curr.CustomAttributes)
	_, err = h.pool.Exec(r.Context(), `
		UPDATE physical_photos SET
			title=$1, image_url=$2, price=$3, currency=$4,
			is_active=$5, is_sold_out=$6, mercado_pago_url=$7,
			custom_attributes_json=$8, display_order=$9
		WHERE id=$10
	`, curr.Title, curr.ImageURL, curr.Price, curr.Currency, curr.IsActive, curr.IsSoldOut, curr.MercadoPagoURL, string(attrsBytes), curr.DisplayOrder, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Evict(cache.BucketPhysical)
	writeJSON(w, http.StatusOK, curr)
}

func (h *PhysicalStoreHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	tag, err := h.pool.Exec(r.Context(), `DELETE FROM physical_photos WHERE id = $1`, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "Recurso no encontrado", "Foto física no encontrada: "+id)
		return
	}
	h.cache.Evict(cache.BucketPhysical)
	w.WriteHeader(http.StatusNoContent)
}

func (h *PhysicalStoreHandler) Reorder(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}
	for i, id := range ids {
		if strings.TrimSpace(id) != "" {
			_, _ = h.pool.Exec(r.Context(), `UPDATE physical_photos SET display_order = $1 WHERE id = $2`, i, id)
		}
	}
	h.cache.Evict(cache.BucketPhysical)
	w.WriteHeader(http.StatusOK)
}

// --- Physical Store Config ---

func (h *PhysicalStoreHandler) getOrCreateConfig(ctx context.Context) (int64, model.PhysicalStoreConfigDto, error) {
	var id int64
	var dto model.PhysicalStoreConfigDto
	var bgType, bgValue *string
	err := h.pool.QueryRow(ctx, `
		SELECT id, section_title, section_subtitle, bg_type, bg_value, whatsapp_number, is_visible
		FROM physical_store_config ORDER BY id ASC LIMIT 1
	`).Scan(&id, &dto.SectionTitle, &dto.SectionSubtitle, &bgType, &bgValue, &dto.WhatsAppNumber, &dto.IsVisible)
	if errors.Is(err, pgx.ErrNoRows) {
		wa := "5491136458920"
		var siteWA *string
		if h.pool.QueryRow(ctx, `SELECT whatsapp_number FROM site_content ORDER BY id ASC LIMIT 1`).Scan(&siteWA) == nil && siteWA != nil {
			if d := digitsOnly(*siteWA); d != "" {
				wa = d
			}
		}
		err = h.pool.QueryRow(ctx, `
			INSERT INTO physical_store_config (section_title, section_subtitle, bg_type, bg_value, whatsapp_number, is_visible, updated_at)
			VALUES (
				'Fotos Físicas de Colección',
				'Obras de autor impresas en papel fotográfico Fine Art con enmarcados artesanales. Piezas de edición limitada listas para colgar.',
				'color', '#faf9f6', $1, TRUE, NOW()
			) RETURNING id
		`, wa).Scan(&id)
		if err != nil {
			return 0, dto, err
		}
		return h.getOrCreateConfig(ctx)
	}
	if err != nil {
		return 0, dto, err
	}
	dto.BackgroundStyle = model.BackgroundStyleDto{Type: "color", Value: "#faf9f6"}
	if bgType != nil && *bgType != "" {
		dto.BackgroundStyle.Type = *bgType
	}
	if bgValue != nil && *bgValue != "" {
		dto.BackgroundStyle.Value = *bgValue
	}
	return id, dto, nil
}

func (h *PhysicalStoreHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
	if cached, ok := h.cache.Get(cache.BucketPhysicalStore, "singleton"); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}
	_, dto, err := h.getOrCreateConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	h.cache.Set(cache.BucketPhysicalStore, "singleton", dto)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, dto)
}

func (h *PhysicalStoreHandler) UpdateConfig(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}
	var in model.PhysicalStoreConfigDto
	rawBytes, _ := json.Marshal(raw)
	_ = json.Unmarshal(rawBytes, &in)

	id, curr, err := h.getOrCreateConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	if strings.TrimSpace(in.SectionTitle) != "" {
		curr.SectionTitle = strings.TrimSpace(in.SectionTitle)
	}
	if in.SectionSubtitle != nil {
		curr.SectionSubtitle = in.SectionSubtitle
	}
	if in.BackgroundStyle.Type != "" {
		curr.BackgroundStyle.Type = in.BackgroundStyle.Type
	}
	if in.BackgroundStyle.Value != "" {
		curr.BackgroundStyle.Value = in.BackgroundStyle.Value
	}
	if in.WhatsAppNumber != nil {
		curr.WhatsAppNumber = in.WhatsAppNumber
	}
	if _, hasVis := raw["isVisible"]; hasVis {
		curr.IsVisible = in.IsVisible
	}

	_, err = h.pool.Exec(r.Context(), `
		UPDATE physical_store_config SET
			section_title=$1, section_subtitle=$2, bg_type=$3, bg_value=$4,
			whatsapp_number=$5, is_visible=$6, updated_at=NOW()
		WHERE id=$7
	`, curr.SectionTitle, curr.SectionSubtitle, curr.BackgroundStyle.Type, curr.BackgroundStyle.Value, curr.WhatsAppNumber, curr.IsVisible, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	h.cache.Evict(cache.BucketPhysicalStore)
	writeJSON(w, http.StatusOK, curr)
}

func (h *PhysicalStoreHandler) UploadBg(w http.ResponseWriter, r *http.Request) {
	if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
		return
	}
	fn, data, found, err := readUploadedFile(r, "file", h.cfg.MaxUploadBytes)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande", "Archivo demasiado grande")
		return
	}
	if !found || len(data) == 0 {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "El archivo 'file' es obligatorio")
		return
	}

	uploadedURL, err := h.storage.StoreFile(r.Context(), fn, data, "physical-store")
	if err != nil {
		writeStorageOrInternalError(w, err)
		return
	}

	id, _, err := h.getOrCreateConfig(r.Context())
	if err == nil {
		_, _ = h.pool.Exec(r.Context(), `UPDATE physical_store_config SET bg_type='image', bg_value=$1, updated_at=NOW() WHERE id=$2`, uploadedURL, id)
	}
	h.cache.Evict(cache.BucketPhysicalStore)
	writeJSON(w, http.StatusOK, map[string]string{"url": uploadedURL})
}
