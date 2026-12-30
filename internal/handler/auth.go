package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/julietamarateo/photography-backend/internal/middleware"
	"github.com/julietamarateo/photography-backend/internal/model"
	"github.com/julietamarateo/photography-backend/internal/service"
)

type AuthHandler struct {
	authSvc *service.AuthService
}

func NewAuthHandler(authSvc *service.AuthService) *AuthHandler {
	return &AuthHandler{authSvc: authSvc}
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req model.AuthRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Parámetro Inválido", "JSON inválido")
		return
	}

	details := map[string]string{}
	if strings.TrimSpace(req.Email) == "" {
		details["email"] = "El email es obligatorio"
	} else if !isValidEmail(req.Email) {
		details["email"] = "Debe ser un email válido"
	}
	if strings.TrimSpace(req.Password) == "" {
		details["password"] = "La contraseña es obligatoria"
	}
	if len(details) > 0 {
		writeValidationErrors(w, details)
		return
	}

	resp, err := h.authSvc.Login(r.Context(), req)
	if err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, "Credenciales Inválidas", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Error Interno del Servidor", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"error":   "No autorizado",
			"message": "Token JWT ausente o inválido",
		})
		return
	}
	me, err := h.authSvc.GetUserByEmail(r.Context(), claims.Subject)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "No autorizado", "Usuario no encontrado")
		return
	}
	writeJSON(w, http.StatusOK, me)
}
