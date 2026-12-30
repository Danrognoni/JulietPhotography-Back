package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/julietamarateo/photography-backend/internal/cache"
	"github.com/julietamarateo/photography-backend/internal/config"
	"github.com/julietamarateo/photography-backend/internal/middleware"
	"github.com/julietamarateo/photography-backend/internal/service"
)

func NewRouter(pool *pgxpool.Pool, c *cache.Store, cfg *config.Config) http.Handler {
	r := chi.NewRouter()

	authSvc := service.NewAuthService(pool, cfg)
	storageSvc := service.NewStorageService(cfg)
	mpSvc := service.NewMercadoPagoService(pool, cfg)
	brevoSvc := service.NewBrevoService(cfg)

	healthH := NewHealthHandler(cfg.UploadDir)
	authH := NewAuthHandler(authSvc)
	siteH := NewSiteContentHandler(pool, c, storageSvc, cfg)
	profileH := NewProfileHandler(pool, c, storageSvc, cfg)
	albumH := NewAlbumHandler(pool, c, storageSvc, cfg)
	photoH := NewPhotoHandler(pool, c, storageSvc, cfg)
	coverH := NewCoverPhotoHandler(pool, c, storageSvc, cfg)
	serviceH := NewServiceItemHandler(pool, c, storageSvc, cfg)
	physH := NewPhysicalStoreHandler(pool, c, storageSvc, mpSvc, cfg)
	orderH := NewOrderHandler(pool)
	mpH := NewMercadoPagoHandler(cfg, mpSvc, orderH)
	contactH := NewContactHandler(pool, brevoSvc)

	loginLimiter := middleware.NewRateLimiter(5, 5, "auth-login")
	publicWriteLimiter := middleware.NewRateLimiter(10, 5, "public-write")
	globalLimiter := middleware.NewRateLimiter(180, 60, "api")

	r.Use(middleware.Recovery)
	r.Use(middleware.SecurityHeaders)
	r.Use(middleware.CORS(cfg.AllowedOrigins))
	r.Use(globalLimiter.Middleware)
	r.Use(middleware.GzipAndETag)
	r.Use(middleware.Authenticate(authSvc))
	r.Use(middleware.SecurityAudit)

	// Static uploads
	r.Handle("/uploads/*", healthH.ServeUploads())

	// Mount all API routes under both `/api` and `/` (matching Spring Boot dual mappings)
	mountRoutes := func(sub chi.Router) {
		// Health & Ping
		sub.Get("/health", healthH.Health)
		sub.Get("/ping", healthH.Ping)
		sub.Head("/ping", healthH.Ping)

		// Auth (strict brute-force protection on login)
		sub.With(loginLimiter.Middleware).Post("/auth/login", authH.Login)
		sub.With(middleware.RequireAuth).Get("/auth/me", authH.Me)

		// Site Content
		sub.Get("/site-content", siteH.Get)
		sub.With(middleware.RequireAdmin).Put("/site-content", siteH.Update)
		sub.With(middleware.RequireAdmin).Post("/site-content/upload", siteH.Upload)

		// Profile / About
		for _, base := range []string{"/profile", "/about"} {
			sub.Get(base, profileH.Get)
			sub.With(middleware.RequireAdmin).Put(base, profileH.Update)
			sub.With(middleware.RequireAdmin).Patch(base, profileH.Update)
			sub.With(middleware.RequireAdmin).Post(base, profileH.Update)
			sub.With(middleware.RequireAdmin).Post(base+"/image", profileH.UploadImage)
		}

		// Albums
		sub.Get("/albums", albumH.List)
		sub.With(middleware.RequireAdmin).Put("/albums/layout", albumH.UpdateLayout)
		sub.Get("/albums/{id}", albumH.GetByID)
		sub.With(middleware.RequireAdmin).Post("/albums", albumH.Create)
		sub.With(middleware.RequireAdmin).Put("/albums/{id}", albumH.Update)
		sub.With(middleware.RequireAdmin).Delete("/albums/{id}", albumH.Delete)
		sub.With(middleware.RequireAdmin).Post("/albums/{id}/photos", albumH.AddPhotos)
		sub.With(middleware.RequireAdmin).Delete("/albums/{id}/photos/{photoId}", albumH.DeletePhoto)
		sub.With(middleware.RequireAdmin).Put("/albums/{id}/photos/reorder", albumH.ReorderPhotos)

		// Photos
		sub.Get("/photos", photoH.List)
		sub.Get("/photos/paged", photoH.ListPaged)
		sub.With(middleware.RequireAdmin).Put("/photos/reorder", photoH.Reorder)
		sub.With(middleware.RequireAdmin).Put("/photos/layout", photoH.UpdateLayout)
		sub.Get("/photos/{id}", photoH.GetByID)
		sub.With(middleware.RequireAdmin).Post("/photos", photoH.Create)
		sub.With(middleware.RequireAdmin).Put("/photos/{id}", photoH.Update)
		sub.With(middleware.RequireAdmin).Delete("/photos/{id}", photoH.Delete)

		// Admin Photo & Album Layout endpoints
		sub.Route("/admin", func(ar chi.Router) {
			ar.Use(middleware.RequireAdmin)
			ar.Post("/photos", photoH.Create)
			ar.Put("/photos/layout", photoH.UpdateLayout)
			ar.Put("/photos/{id}", photoH.Update)
			ar.Put("/albums/layout", albumH.UpdateLayout)
		})

		// Cover Photo
		sub.Get("/cover-photo", coverH.Get)
		sub.With(middleware.RequireAdmin).Put("/cover-photo", coverH.Update)
		sub.With(middleware.RequireAdmin).Post("/cover-photo", coverH.Update)

		// Services
		sub.Get("/services", serviceH.List)
		sub.Get("/services/{id}", serviceH.GetByID)
		sub.With(middleware.RequireAdmin).Post("/services", serviceH.Create)
		sub.With(middleware.RequireAdmin).Put("/services/{id}", serviceH.Update)
		sub.With(middleware.RequireAdmin).Delete("/services/{id}", serviceH.Delete)

		// Physical Photos
		sub.Get("/physical-photos", physH.ListPublic)
		sub.With(middleware.RequireAdmin).Get("/physical-photos/admin", physH.ListAdmin)
		sub.With(middleware.RequireAdmin).Put("/physical-photos/reorder", physH.Reorder)
		sub.Get("/physical-photos/{id}", physH.GetByID)
		sub.With(publicWriteLimiter.Middleware).Post("/physical-photos/{id}/preference", physH.CreatePreference)
		sub.With(middleware.RequireAdmin).Post("/physical-photos", physH.Create)
		sub.With(middleware.RequireAdmin).Put("/physical-photos/{id}", physH.Update)
		sub.With(middleware.RequireAdmin).Delete("/physical-photos/{id}", physH.Delete)

		// Physical Store Config
		sub.Get("/physical-store/config", physH.GetConfig)
		sub.With(middleware.RequireAdmin).Put("/physical-store/config", physH.UpdateConfig)
		sub.With(middleware.RequireAdmin).Post("/physical-store/upload-bg", physH.UploadBg)

		// Orders & Mercado Pago
		sub.With(publicWriteLimiter.Middleware).Post("/orders", orderH.Create)
		sub.With(publicWriteLimiter.Middleware).Post("/orders/{id}/preference", mpH.CreateOrderPreference)
		sub.With(middleware.RequireAdmin).Get("/orders", orderH.List)
		sub.With(middleware.RequireAdmin).Get("/orders/{id}", orderH.GetByID)
		sub.With(middleware.RequireAdmin).Patch("/orders/{id}/status", orderH.UpdateStatus)

		sub.Get("/mercadopago/config", mpH.GetConfig)
		sub.Post("/mercadopago/webhook", mpH.Webhook)

		// Contact (rate-limited + honeypot anti-spam)
		sub.With(publicWriteLimiter.Middleware).Post("/contact", contactH.Create)
		sub.With(middleware.RequireAdmin).Get("/contact", contactH.List)
		sub.With(middleware.RequireAdmin).Patch("/contact/{id}/read", contactH.MarkRead)
		sub.With(middleware.RequireAdmin).Delete("/contact/{id}", contactH.Delete)
	}

	r.Route("/api", mountRoutes)
	mountRoutes(r)

	return r
}
