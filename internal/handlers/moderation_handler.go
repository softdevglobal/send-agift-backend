package handlers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"myapp/internal/middleware"
	"myapp/internal/services"
	"myapp/internal/utils"
)

// ModerationHandler serves reporting and blocking for customers and
// sellers, and the report queue for admins.
type ModerationHandler struct {
	moderation *services.ModerationService
}

func NewModerationHandler(moderation *services.ModerationService) *ModerationHandler {
	return &ModerationHandler{moderation: moderation}
}

func moderationActor(r *http.Request) (services.ModerationActor, bool) {
	role, _ := r.Context().Value(middleware.RoleContextKey).(string)
	raw, _ := r.Context().Value(middleware.UserIDContextKey).(string)
	id, err := uuid.Parse(raw)
	role = strings.ToLower(role)
	if err != nil || (role != "customer" && role != "seller") {
		return services.ModerationActor{}, false
	}
	return services.ModerationActor{Type: role, ID: id}, true
}

// Report handles POST /reports.
func (h *ModerationHandler) Report(w http.ResponseWriter, r *http.Request) {
	actor, ok := moderationActor(r)
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "sign in to report content")
		return
	}
	var req services.ReportInput
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	receipt, err := h.moderation.Report(r.Context(), actor, req)
	if err != nil {
		h.writeError(w, err, "could not send the report")
		return
	}
	utils.JSON(w, http.StatusCreated, receipt)
}

// ListBlocks handles GET /blocks.
func (h *ModerationHandler) ListBlocks(w http.ResponseWriter, r *http.Request) {
	actor, ok := moderationActor(r)
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "sign in to see who you blocked")
		return
	}
	items, err := h.moderation.ListBlocks(r.Context(), actor)
	if err != nil {
		h.writeError(w, err, "could not list blocked people")
		return
	}
	utils.JSON(w, http.StatusOK, map[string]any{"items": items})
}

// Block handles POST /blocks.
func (h *ModerationHandler) Block(w http.ResponseWriter, r *http.Request) {
	actor, ok := moderationActor(r)
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "sign in to block someone")
		return
	}
	var req services.BlockInput
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	block, err := h.moderation.Block(r.Context(), actor, req)
	if err != nil {
		h.writeError(w, err, "could not block")
		return
	}
	utils.JSON(w, http.StatusCreated, block)
}

// Unblock handles DELETE /blocks/{id}.
func (h *ModerationHandler) Unblock(w http.ResponseWriter, r *http.Request) {
	actor, ok := moderationActor(r)
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "sign in to unblock")
		return
	}
	if err := h.moderation.Unblock(r.Context(), actor, chi.URLParam(r, "id")); err != nil {
		h.writeError(w, err, "could not unblock")
		return
	}
	utils.JSON(w, http.StatusOK, map[string]string{"message": "unblocked"})
}

// AdminListReports handles GET /admin/reports?status=open|actioned|dismissed|all.
func (h *ModerationHandler) AdminListReports(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			utils.Error(w, http.StatusBadRequest, "limit must be a positive number")
			return
		}
		limit = n
	}
	list, err := h.moderation.ListReports(r.Context(), q.Get("status"), q.Get("cursor"), limit)
	if err != nil {
		h.writeError(w, err, "could not list reports")
		return
	}
	utils.JSON(w, http.StatusOK, list)
}

// AdminGetReport handles GET /admin/reports/{id}.
func (h *ModerationHandler) AdminGetReport(w http.ResponseWriter, r *http.Request) {
	details, err := h.moderation.GetReport(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.writeError(w, err, "could not load the report")
		return
	}
	utils.JSON(w, http.StatusOK, details)
}

// AdminResolveReport handles POST /admin/reports/{id}/resolve.
func (h *ModerationHandler) AdminResolveReport(w http.ResponseWriter, r *http.Request) {
	adminID, _ := r.Context().Value(middleware.AdminIDContextKey).(string)
	var req services.ResolveReportInput
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	details, err := h.moderation.ResolveReport(r.Context(), adminID, chi.URLParam(r, "id"), req)
	if err != nil {
		h.writeError(w, err, "could not save the decision")
		return
	}
	utils.JSON(w, http.StatusOK, details)
}

// AdminSetCustomerStatus handles PATCH /admin/customers/{id}/status.
func (h *ModerationHandler) AdminSetCustomerStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := h.moderation.SetCustomerStatus(r.Context(), chi.URLParam(r, "id"), req.Status); err != nil {
		h.writeError(w, err, "could not update the customer")
		return
	}
	utils.JSON(w, http.StatusOK, map[string]string{"status": strings.ToLower(strings.TrimSpace(req.Status))})
}

func (h *ModerationHandler) writeError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, services.ErrInvalidReport):
		utils.Error(w, http.StatusBadRequest, "choose what you are reporting and why")
	case errors.Is(err, services.ErrReportTargetNotFound):
		utils.Error(w, http.StatusNotFound, "this content is no longer available")
	case errors.Is(err, services.ErrReportOwnContent):
		utils.Error(w, http.StatusBadRequest, "this is your own content")
	case errors.Is(err, services.ErrCannotBlock):
		utils.Error(w, http.StatusBadRequest, "SendAGift support cannot be blocked")
	case errors.Is(err, services.ErrModerationNotFound):
		utils.Error(w, http.StatusNotFound, "report not found")
	case errors.Is(err, services.ErrModerationBlockAbsent):
		utils.Error(w, http.StatusNotFound, "block not found")
	case errors.Is(err, services.ErrInvalidResolution):
		utils.Error(w, http.StatusBadRequest, "that decision does not fit this report")
	case errors.Is(err, services.ErrCustomerNotFound):
		utils.Error(w, http.StatusNotFound, "customer not found")
	case errors.Is(err, services.ErrInvalidCursor):
		utils.Error(w, http.StatusBadRequest, "invalid cursor")
	case errors.Is(err, services.ErrUnauthorized):
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
	default:
		log.Printf("moderation handler error: %v", err)
		utils.Error(w, http.StatusInternalServerError, fallback)
	}
}
