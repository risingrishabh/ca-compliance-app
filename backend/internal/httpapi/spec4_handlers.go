package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reporting"
)

func parseReportFilter(r *http.Request) reporting.Filter {
	f := reporting.Filter{
		FinancialYear: r.URL.Query().Get("fy"),
		FormType:      r.URL.Query().Get("form_type"),
	}
	if f.FinancialYear == "" {
		f.FinancialYear = "2026-27"
	}
	if raw := r.URL.Query().Get("company_id"); raw != "" {
		if id, err := uuid.Parse(raw); err == nil {
			f.CompanyID = &id
		}
	}
	return f
}

func registerSpec4Routes(priv chi.Router, d ServerDeps) {
	if d.Reporting == nil {
		return
	}

	priv.Post("/reports/refresh", func(w http.ResponseWriter, r *http.Request) {
		if err := d.Reporting.RefreshMaterializedViews(r.Context()); err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "refresh_failed", "Materialized View Refresh Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"status": "refreshed", "views": reporting.AllMaterializedViews})
	})

	priv.Get("/reports/{reportKey}", func(w http.ResponseWriter, r *http.Request) {
		key := chi.URLParam(r, "reportKey")
		actor, _ := auth.PrincipalFromContext(r.Context())
		ds, err := d.Reporting.GetReport(r.Context(), actor, key, parseReportFilter(r))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "report_error", "Unable to Generate Report", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, ds)
	})

	priv.Get("/reports/{reportKey}/export", func(w http.ResponseWriter, r *http.Request) {
		key := chi.URLParam(r, "reportKey")
		format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
		if format != "xlsx" && format != "pdf" {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_format", "Invalid Export Format", "format query parameter must be 'xlsx' or 'pdf'.")
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		filter := parseReportFilter(r)
		ds, err := d.Reporting.GetReport(r.Context(), actor, key, filter)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "report_error", "Unable to Generate Report", err.Error())
			return
		}

		var payload []byte
		var contentType string
		if format == "xlsx" {
			payload, err = reporting.ExportExcel(ds)
			contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		} else {
			payload, err = reporting.ExportPDF(ds)
			contentType = "application/pdf"
		}
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "export_failed", "Report Export Failed", err.Error())
			return
		}

		d.Reporting.LogExportAudit(r.Context(), actor, key, format, len(ds.Rows), middleware.GetReqID(r.Context()))
		filename := fmt.Sprintf("%s_FY%s.%s", key, filter.FinancialYear, format)
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	})
}
