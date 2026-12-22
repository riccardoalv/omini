package api

import (
	"errors"
	"net/http"

	"github.com/riccardoalv/omini/internal/collector"
)

// mapSettings is how long devices that left are kept (collector.Retention).
func (s *Server) mapSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Collector.Retention(r.Context()))
}

// setMapSettings changes the fields given; a value outside its choices
// answers 400 and changes nothing. With ?dry_run=1 nothing is saved: it
// answers the settings it would leave and the devices they would forget
// (would_forget), for the user to confirm first.
func (s *Server) setMapSettings(w http.ResponseWriter, r *http.Request) {
	var in collector.RetentionUpdate
	if !readJSON(w, r, &in) {
		return
	}
	var (
		out any
		err error
	)
	if dry := r.URL.Query().Get("dry_run"); dry == "1" || dry == "true" {
		out, err = s.Collector.PreviewRetention(r.Context(), in)
	} else {
		out, err = s.Collector.SetRetention(r.Context(), in)
	}
	switch {
	case errors.Is(err, collector.ErrInvalidRetention):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		internalError(w, err)
	default:
		writeJSON(w, http.StatusOK, out)
	}
}
