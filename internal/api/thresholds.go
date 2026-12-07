package api

import (
	"errors"
	"net/http"

	"github.com/riccardoalv/omini/internal/insights"
)

// alertThresholds is what GET and PUT /api/alert-thresholds answer: the
// thresholds in use and their defaults (for "Reset to defaults").
type alertThresholds struct {
	Values   insights.Thresholds `json:"values"`
	Defaults insights.Thresholds `json:"defaults"`
}

func (s *Server) alertThresholds(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, alertThresholds{s.Collector.AlertThresholds(r.Context()), insights.DefaultThresholds()})
}

// setAlertThresholds changes the fields given, over the current values; a
// value out of range (or a warning at or above its critical level) answers
// 400 and changes nothing.
func (s *Server) setAlertThresholds(w http.ResponseWriter, r *http.Request) {
	in := s.Collector.AlertThresholds(r.Context())
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.Collector.SetAlertThresholds(r.Context(), in)
	switch {
	case errors.Is(err, insights.ErrInvalidThresholds):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		internalError(w, err)
	default:
		writeJSON(w, http.StatusOK, alertThresholds{out, insights.DefaultThresholds()})
	}
}
