package httpapi

import (
	"net/http"

	"github.com/risingrishabh/ca-compliance-app/backend/internal/httpx"
)

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	httpx.WriteJSON(w, status, payload)
}

func WriteProblem(w http.ResponseWriter, r *http.Request, status int, errType, title, detail string) {
	httpx.WriteProblem(w, r, status, errType, title, detail)
}
