package isotty

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

// reviewControl serves `isotty review` on the daemon's socket: the answers
// of a project waiting for the human, each as it would reach the VM, the
// words to hide, and the decision.
func reviewControl(mux *http.ServeMux, homeDir string) {
	queue := func(r *http.Request) *review.Queue {
		return review.For(homeDir, r.URL.Query().Get("project"))
	}
	item := func(w http.ResponseWriter, r *http.Request) (int, bool) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			gateway.WriteError(w, http.StatusBadRequest, "a review is named by its number")
			return 0, false
		}
		return id, true
	}
	mux.HandleFunc("GET /reviews", func(w http.ResponseWriter, r *http.Request) {
		pending := queue(r).Pending()
		if pending == nil {
			pending = []review.Summary{}
		}
		gateway.WriteJSON(w, http.StatusOK, pending)
	})
	mux.HandleFunc("GET /reviews/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := item(w, r)
		if !ok {
			return
		}
		rendered, err := queue(r).Show(id)
		if err != nil {
			gateway.WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		gateway.WriteJSON(w, http.StatusOK, rendered)
	})
	mux.HandleFunc("POST /reviews/hide", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Word string `json:"word"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			gateway.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := queue(r).Hide(in.Word); err != nil {
			gateway.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /reviews/{id}/decide", func(w http.ResponseWriter, r *http.Request) {
		id, ok := item(w, r)
		if !ok {
			return
		}
		var in struct {
			Approve bool   `json:"approve"`
			Answer  string `json:"answer"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			gateway.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := queue(r).Decide(id, in.Approve, in.Answer); err != nil {
			gateway.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
