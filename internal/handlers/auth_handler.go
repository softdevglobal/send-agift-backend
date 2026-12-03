package handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"myapp/internal/middleware"
	"myapp/internal/services"
	"myapp/internal/utils"
)

type AuthHandler struct {
	auth *services.AuthService
}

func NewAuthHandler(auth *services.AuthService) *AuthHandler {
	return &AuthHandler{auth: auth}
}

type bootstrapRequest struct {
	Email       string  `json:"email"`
	Password    string  `json:"password"`
	DisplayName string  `json:"display_name"`
	ImageURL    *string `json:"image_url"`
}

// Bootstrap creates the very first admin (HTTP layer only).
func (h *AuthHandler) Bootstrap(w http.ResponseWriter, r *http.Request) {
	var req bootstrapRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	admin, err := h.auth.Bootstrap(r.Context(), services.BootstrapInput{
		Email:           req.Email,
		Password:        req.Password,
		DisplayName:     req.DisplayName,
		ImageURL:        req.ImageURL,
		BootstrapSecret: r.Header.Get("X-Bootstrap-Secret"),
	})
	if err != nil {
		switch {
		case errors.Is(err, services.ErrBootstrapForbidden):
			utils.Error(w, http.StatusForbidden, "bootstrap already completed")
		case errors.Is(err, services.ErrInvalidInput):
			utils.Error(w, http.StatusBadRequest, "email required, password must be at least 8 characters")
		default:
			utils.Error(w, http.StatusInternalServerError, "could not create admin")
		}
		return
	}

	utils.JSON(w, http.StatusCreated, map[string]interface{}{
		"message": "admin created",
		"id":      admin.ID,
	})
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// Login verifies email + password, then returns a signed Bearer JWT (HTTP layer only).
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	result, err := h.auth.Login(r.Context(), services.LoginInput{
		Email:    req.Email,
		Password: req.Password,
	})
	if err != nil {
		switch {
		case errors.Is(err, services.ErrInvalidCredentials):
			utils.Error(w, http.StatusUnauthorized, "invalid email, phone or password")
		case errors.Is(err, services.ErrPhoneTaken):
			utils.Error(w, http.StatusConflict, services.ErrPhoneTaken.Error())
		case errors.Is(err, services.ErrPasswordChangeRequired):
			utils.Error(w, http.StatusForbidden, services.ErrPasswordChangeRequired.Error())
		case errors.Is(err, services.ErrSellerEmailUnconfirmed):
			utils.Error(w, http.StatusForbidden, services.ErrSellerEmailUnconfirmed.Error())
		case errors.Is(err, services.ErrSellerSuspended):
			utils.Error(w, http.StatusForbidden, services.ErrSellerSuspended.Error())
		case errors.Is(err, services.ErrCustomerSuspended):
			utils.Error(w, http.StatusForbidden, services.ErrCustomerSuspended.Error())
		default:
			utils.Error(w, http.StatusInternalServerError, "login failed")
		}
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

// Reauth handles POST /admin/reauth: the signed-in admin re-enters their
// password and gets a short-lived token for money-moving actions, sent back
// in the X-Reauth-Token header.
func (h *AuthHandler) Reauth(w http.ResponseWriter, r *http.Request) {
	adminID, _ := r.Context().Value(middleware.AdminIDContextKey).(string)
	var in struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := h.auth.AdminReauth(r.Context(), adminID, in.Password)
	if err != nil {
		if errors.Is(err, services.ErrInvalidCredentials) {
			utils.Error(w, http.StatusUnprocessableEntity, "that password is not right")
			return
		}
		utils.Error(w, http.StatusInternalServerError, "could not confirm your password")
		return
	}
	utils.JSON(w, http.StatusOK, res)
}
