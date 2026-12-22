package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/review"
)

func registerSpec3Routes(priv chi.Router, d ServerDeps) {
	if d.Review == nil {
		return
	}

	priv.Get("/review/overview", func(w http.ResponseWriter, r *http.Request) {
		fy := r.URL.Query().Get("fy")
		if fy == "" {
			fy = "2026-27"
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		list, err := d.Review.GetClientOverview(r.Context(), fy, actor)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "overview_failed", "Failed to Load Client Overview", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"clients": list, "financial_year": fy})
	})

	priv.Get("/review/queue", func(w http.ResponseWriter, r *http.Request) {
		fy := r.URL.Query().Get("fy")
		if fy == "" {
			fy = "2026-27"
		}
		var cid *uuid.UUID
		if raw := r.URL.Query().Get("company_id"); raw != "" {
			if parsed, err := uuid.Parse(raw); err == nil {
				cid = &parsed
			}
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		items, err := d.Review.ListReviewQueue(
			r.Context(), fy, cid,
			r.URL.Query().Get("item_type"),
			r.URL.Query().Get("severity"),
			r.URL.Query().Get("status"),
			actor,
		)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "queue_failed", "Failed to Load Review Queue", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"items": items, "financial_year": fy})
	})

	priv.Get("/findings/{findingId}", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "findingId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Finding ID", err.Error())
			return
		}
		detail, err := d.Review.GetFindingDetail(r.Context(), id)
		if err != nil {
			WriteProblem(w, r, http.StatusNotFound, "not_found", "Finding Not Found", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, detail)
	})

	priv.Post("/review/items/{itemId}/action", func(w http.ResponseWriter, r *http.Request) {
		itemID, err := uuid.Parse(chi.URLParam(r, "itemId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Review Item ID", err.Error())
			return
		}
		var body review.ActionRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Review Action", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		res, err := d.Review.ExecuteAction(r.Context(), actor, itemID, body, middleware.GetReqID(r.Context()))
		if err != nil {
			if errors.Is(err, review.ErrForbiddenAction) {
				WriteProblem(w, r, http.StatusForbidden, "forbidden", "Insufficient Role", err.Error())
				return
			}
			if errors.Is(err, review.ErrReasonRequired) {
				WriteProblem(w, r, http.StatusBadRequest, "reason_required", "Reason Required", err.Error())
				return
			}
			WriteProblem(w, r, http.StatusBadRequest, "action_failed", "Review Action Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, res)
	})

	priv.Post("/review/items/{itemId}/preview-edit", func(w http.ResponseWriter, r *http.Request) {
		itemID, err := uuid.Parse(chi.URLParam(r, "itemId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Review Item ID", err.Error())
			return
		}
		var body struct {
			EditedFields []review.EditedField `json:"edited_fields"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Edit Preview Payload", err.Error())
			return
		}
		preview, err := d.Review.PreviewEditImpact(r.Context(), itemID, body.EditedFields)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "preview_failed", "Failed to Preview Edit Impact", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, preview)
	})

	// Client Queries Workflow
	priv.Get("/client-queries", func(w http.ResponseWriter, r *http.Request) {
		var cid *uuid.UUID
		if raw := r.URL.Query().Get("company_id"); raw != "" {
			if parsed, err := uuid.Parse(raw); err == nil {
				cid = &parsed
			}
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		list, err := d.Review.ListClientQueries(r.Context(), cid, r.URL.Query().Get("status"), actor)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "queries_failed", "Failed to List Client Queries", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"queries": list})
	})

	priv.With(auth.RequireRoles(auth.RoleCA, auth.RoleManager)).Post("/client-queries/{queryId}/respond", func(w http.ResponseWriter, r *http.Request) {
		qid, err := uuid.Parse(chi.URLParam(r, "queryId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Query ID", err.Error())
			return
		}
		var body struct {
			ClientResponse string `json:"client_response"`
			Close          bool   `json:"close"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Response Payload", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		updated, err := d.Review.RespondClientQuery(r.Context(), actor, qid, body.ClientResponse, body.Close, middleware.GetReqID(r.Context()))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "respond_failed", "Failed to Update Client Query", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, updated)
	})
}
