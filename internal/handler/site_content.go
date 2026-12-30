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

type SiteContentHandler struct {
	pool    *pgxpool.Pool
	cache   *cache.Store
	storage *service.StorageService
	cfg     *config.Config
}

func NewSiteContentHandler(pool *pgxpool.Pool, c *cache.Store, storage *service.StorageService, cfg *config.Config) *SiteContentHandler {
	return &SiteContentHandler{pool: pool, cache: c, storage: storage, cfg: cfg}
}

func (h *SiteContentHandler) getOrCreate(ctx context.Context) (int64, model.SiteContentDto, error) {
	var id int64
	var d model.SiteContentDto
	err := h.pool.QueryRow(ctx, `
		SELECT id,
			brand_name, brand_tagline, hero_title, hero_subtitle, hero_button_text, hero_bg_url,
			menu_home, menu_portfolio, menu_about, menu_contact,
			vignettes_kicker, vignettes_title, vignettes_label1, vignettes_image1, vignettes_image2,
			story_kicker_left, story_kicker_right, story_button_text, story_bg_url, story_portrait_url,
			about_title, about_subtitle, about_bio, about_quote, about_image_url,
			contact_title, contact_subtitle, contact_email, contact_phone, contact_location,
			instagram_handle, whatsapp_number, footer_text, copyright_text,
			portfolio_title, portfolio_bg_color, global_font, sobre_mi_bg_color, faq_bg_color, contacto_bg_color,
			COALESCE(is_faq_visible, TRUE), COALESCE(is_sobre_mi_visible, TRUE), COALESCE(is_contacto_visible, TRUE)
		FROM site_content ORDER BY id ASC LIMIT 1
	`).Scan(
		&id,
		&d.BrandName, &d.BrandTagline, &d.HeroTitle, &d.HeroSubtitle, &d.HeroButtonText, &d.HeroBgURL,
		&d.MenuHome, &d.MenuPortfolio, &d.MenuAbout, &d.MenuContact,
		&d.VignettesKicker, &d.VignettesTitle, &d.VignettesLabel1, &d.VignettesImage1, &d.VignettesImage2,
		&d.StoryKickerLeft, &d.StoryKickerRight, &d.StoryButtonText, &d.StoryBgURL, &d.StoryPortraitURL,
		&d.AboutTitle, &d.AboutSubtitle, &d.AboutBio, &d.AboutQuote, &d.AboutImageURL,
		&d.ContactTitle, &d.ContactSubtitle, &d.ContactEmail, &d.ContactPhone, &d.ContactLocation,
		&d.InstagramHandle, &d.WhatsAppNumber, &d.FooterText, &d.CopyrightText,
		&d.PortfolioTitle, &d.PortfolioBgColor, &d.GlobalFont, &d.SobreMiBgColor, &d.FaqBgColor, &d.ContactoBgColor,
		&d.IsFaqVisible, &d.IsSobreMiVisible, &d.IsContactoVisible,
	)
	if err == nil {
		return id, d, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, d, err
	}

	err = h.pool.QueryRow(ctx, `
		INSERT INTO site_content (brand_name, brand_tagline, is_faq_visible, is_sobre_mi_visible, is_contacto_visible, updated_at)
		VALUES ('Julieta Marateo', 'Fotógrafa', TRUE, TRUE, TRUE, NOW())
		RETURNING id
	`).Scan(&id)
	if err != nil {
		return 0, d, err
	}
	return h.getOrCreate(ctx)
}

func (h *SiteContentHandler) Get(w http.ResponseWriter, r *http.Request) {
	if cached, ok := h.cache.Get(cache.BucketSiteContent, "singleton"); ok {
		setPublicCache(w, 60)
		writeJSON(w, http.StatusOK, cached)
		return
	}
	_, dto, err := h.getOrCreate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	h.cache.Set(cache.BucketSiteContent, "singleton", dto)
	setPublicCache(w, 60)
	writeJSON(w, http.StatusOK, dto)
}

func (h *SiteContentHandler) Update(w http.ResponseWriter, r *http.Request) {
	var in model.SiteContentDto
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}

	id, curr, err := h.getOrCreate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	mergeStr := func(dst **string, src *string) {
		if src != nil {
			*dst = src
		}
	}
	mergeBool := func(dst **bool, src *bool) {
		if src != nil {
			*dst = src
		}
	}

	mergeStr(&curr.BrandName, in.BrandName)
	mergeStr(&curr.BrandTagline, in.BrandTagline)
	mergeStr(&curr.HeroTitle, in.HeroTitle)
	mergeStr(&curr.HeroSubtitle, in.HeroSubtitle)
	mergeStr(&curr.HeroButtonText, in.HeroButtonText)
	mergeStr(&curr.HeroBgURL, in.HeroBgURL)
	mergeStr(&curr.MenuHome, in.MenuHome)
	mergeStr(&curr.MenuPortfolio, in.MenuPortfolio)
	mergeStr(&curr.MenuAbout, in.MenuAbout)
	mergeStr(&curr.MenuContact, in.MenuContact)
	mergeStr(&curr.VignettesKicker, in.VignettesKicker)
	mergeStr(&curr.VignettesTitle, in.VignettesTitle)
	mergeStr(&curr.VignettesLabel1, in.VignettesLabel1)
	mergeStr(&curr.VignettesImage1, in.VignettesImage1)
	mergeStr(&curr.VignettesImage2, in.VignettesImage2)
	mergeStr(&curr.StoryKickerLeft, in.StoryKickerLeft)
	mergeStr(&curr.StoryKickerRight, in.StoryKickerRight)
	mergeStr(&curr.StoryButtonText, in.StoryButtonText)
	mergeStr(&curr.StoryBgURL, in.StoryBgURL)
	mergeStr(&curr.StoryPortraitURL, in.StoryPortraitURL)
	mergeStr(&curr.AboutTitle, in.AboutTitle)
	mergeStr(&curr.AboutSubtitle, in.AboutSubtitle)
	mergeStr(&curr.AboutBio, in.AboutBio)
	mergeStr(&curr.AboutQuote, in.AboutQuote)
	mergeStr(&curr.AboutImageURL, in.AboutImageURL)
	mergeStr(&curr.ContactTitle, in.ContactTitle)
	mergeStr(&curr.ContactSubtitle, in.ContactSubtitle)
	mergeStr(&curr.ContactEmail, in.ContactEmail)
	mergeStr(&curr.ContactPhone, in.ContactPhone)
	mergeStr(&curr.ContactLocation, in.ContactLocation)
	mergeStr(&curr.InstagramHandle, in.InstagramHandle)
	mergeStr(&curr.WhatsAppNumber, in.WhatsAppNumber)
	mergeStr(&curr.FooterText, in.FooterText)
	mergeStr(&curr.CopyrightText, in.CopyrightText)
	mergeStr(&curr.PortfolioTitle, in.PortfolioTitle)
	mergeStr(&curr.PortfolioBgColor, in.PortfolioBgColor)
	mergeStr(&curr.GlobalFont, in.GlobalFont)
	mergeStr(&curr.SobreMiBgColor, in.SobreMiBgColor)
	mergeStr(&curr.FaqBgColor, in.FaqBgColor)
	mergeStr(&curr.ContactoBgColor, in.ContactoBgColor)
	mergeBool(&curr.IsFaqVisible, in.IsFaqVisible)
	mergeBool(&curr.IsSobreMiVisible, in.IsSobreMiVisible)
	mergeBool(&curr.IsContactoVisible, in.IsContactoVisible)

	_, err = h.pool.Exec(r.Context(), `
		UPDATE site_content SET
			brand_name=$1, brand_tagline=$2, hero_title=$3, hero_subtitle=$4, hero_button_text=$5, hero_bg_url=$6,
			menu_home=$7, menu_portfolio=$8, menu_about=$9, menu_contact=$10,
			vignettes_kicker=$11, vignettes_title=$12, vignettes_label1=$13, vignettes_image1=$14, vignettes_image2=$15,
			story_kicker_left=$16, story_kicker_right=$17, story_button_text=$18, story_bg_url=$19, story_portrait_url=$20,
			about_title=$21, about_subtitle=$22, about_bio=$23, about_quote=$24, about_image_url=$25,
			contact_title=$26, contact_subtitle=$27, contact_email=$28, contact_phone=$29, contact_location=$30,
			instagram_handle=$31, whatsapp_number=$32, footer_text=$33, copyright_text=$34,
			portfolio_title=$35, portfolio_bg_color=$36, global_font=$37, sobre_mi_bg_color=$38, faq_bg_color=$39, contacto_bg_color=$40,
			is_faq_visible=$41, is_sobre_mi_visible=$42, is_contacto_visible=$43, updated_at=NOW()
		WHERE id=$44
	`,
		curr.BrandName, curr.BrandTagline, curr.HeroTitle, curr.HeroSubtitle, curr.HeroButtonText, curr.HeroBgURL,
		curr.MenuHome, curr.MenuPortfolio, curr.MenuAbout, curr.MenuContact,
		curr.VignettesKicker, curr.VignettesTitle, curr.VignettesLabel1, curr.VignettesImage1, curr.VignettesImage2,
		curr.StoryKickerLeft, curr.StoryKickerRight, curr.StoryButtonText, curr.StoryBgURL, curr.StoryPortraitURL,
		curr.AboutTitle, curr.AboutSubtitle, curr.AboutBio, curr.AboutQuote, curr.AboutImageURL,
		curr.ContactTitle, curr.ContactSubtitle, curr.ContactEmail, curr.ContactPhone, curr.ContactLocation,
		curr.InstagramHandle, curr.WhatsAppNumber, curr.FooterText, curr.CopyrightText,
		curr.PortfolioTitle, curr.PortfolioBgColor, curr.GlobalFont, curr.SobreMiBgColor, curr.FaqBgColor, curr.ContactoBgColor,
		curr.IsFaqVisible, curr.IsSobreMiVisible, curr.IsContactoVisible, id,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}

	// Sync profile table side-effect (matching Spring SiteContentService)
	_, _ = h.pool.Exec(r.Context(), `
		UPDATE profile SET
			name = COALESCE($1, name),
			title = COALESCE($2, title),
			location = COALESCE($3, location),
			bio = COALESCE($4, bio),
			image_url = COALESCE($5, image_url),
			email = COALESCE($6, email),
			whatsapp = COALESCE($7, whatsapp),
			instagram = COALESCE($8, instagram),
			updated_at = NOW()
		WHERE id = (SELECT id FROM profile ORDER BY id ASC LIMIT 1)
	`, curr.BrandName, curr.AboutSubtitle, curr.ContactLocation, curr.AboutBio, curr.AboutImageURL, curr.ContactEmail, curr.WhatsAppNumber, curr.InstagramHandle)

	h.cache.Evict(cache.BucketSiteContent, cache.BucketProfile)
	writeJSON(w, http.StatusOK, curr)
}

func (h *SiteContentHandler) Upload(w http.ResponseWriter, r *http.Request) {
	if !parseMultipartWithLimit(w, r, h.cfg.MaxUploadBytes) {
		return
	}
	filename, data, found, err := readUploadedFile(r, "file", h.cfg.MaxUploadBytes)
	if err != nil {
		if strings.Contains(err.Error(), "too large") {
			writeError(w, http.StatusRequestEntityTooLarge, "Archivo Demasiado Grande",
				"El archivo excede el tamaño máximo permitido (15MB). Utilice la compresión automática en cliente.")
			return
		}
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", err.Error())
		return
	}
	if !found || len(data) == 0 {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "El archivo 'file' es obligatorio")
		return
	}

	field := ""
	if f := formStringPtr(r, "field"); f != nil {
		field = strings.TrimSpace(*f)
	}

	uploadedURL, err := h.storage.StoreFile(r.Context(), filename, data, "site")
	if err != nil {
		writeStorageOrInternalError(w, err)
		return
	}

	if field != "" {
		id, _, err := h.getOrCreate(r.Context())
		if err == nil {
			var col string
			switch strings.ToLower(field) {
			case "hero", "herobg", "herobgurl":
				col = "hero_bg_url"
			case "vignettes1", "vignettesimage1":
				col = "vignettes_image1"
			case "vignettes2", "vignettesimage2":
				col = "vignettes_image2"
			case "storybg", "storybgurl":
				col = "story_bg_url"
			case "portrait", "storyportrait", "storyportraiturl":
				col = "story_portrait_url"
			case "about", "profile", "aboutimageurl":
				col = "about_image_url"
			}
			if col != "" {
				_, _ = h.pool.Exec(r.Context(), `UPDATE site_content SET `+col+`=$1, updated_at=NOW() WHERE id=$2`, uploadedURL, id)
				if col == "about_image_url" {
					_, _ = h.pool.Exec(r.Context(), `UPDATE profile SET image_url=$1, updated_at=NOW() WHERE id=(SELECT id FROM profile ORDER BY id ASC LIMIT 1)`, uploadedURL)
				}
			}
		}
		h.cache.Evict(cache.BucketSiteContent, cache.BucketProfile)
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"url":   uploadedURL,
		"field": field,
	})
}
