package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/riccardoalv/omini/internal/insights"
)

// alertThresholds is what GET and PUT /api/alert-thresholds answer: the
// thresholds in use, their defaults (for "Reset to defaults") and every
// alert type the user may turn off (disabled_rules).
type alertThresholds struct {
	Values   insights.Thresholds `json:"values"`
	Defaults insights.Thresholds `json:"defaults"`
	Rules    []string            `json:"rules"`
}

func thresholdsAnswer(values insights.Thresholds) alertThresholds {
	return alertThresholds{values, insights.DefaultThresholds(), insights.Kinds()}
}

// thresholdRefused is the 400 answer to a value the rules cannot use: the
// field and a code the UI words in the user's language ("range", "order",
// "choice" from insights.ThresholdError; "type" for a value of the wrong
// kind, such as a fraction of a dBm), and an English message.
type thresholdRefused struct {
	Error string `json:"error"`
	Field string `json:"field,omitempty"`
	Code  string `json:"code"`
}

// errBadBody: a body that is no JSON object of thresholds.
var errBadBody = errors.New("invalid JSON body")

func (s *Server) alertThresholds(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, thresholdsAnswer(s.Collector.AlertThresholds(r.Context())))
}

// setAlertThresholds changes the fields given, over the current values; a
// value out of range (or a warning at or above its critical level) answers
// 400 and changes nothing.
func (s *Server) setAlertThresholds(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !readJSON(w, r, &raw) {
		return
	}
	out, err := s.Collector.UpdateAlertThresholds(r.Context(), func(t *insights.Thresholds) error {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(t); err != nil {
			var typ *json.UnmarshalTypeError
			if errors.As(err, &typ) {
				return &insights.ThresholdError{Field: typ.Field, Code: "type"}
			}
			return fmt.Errorf("%w: %w", errBadBody, err)
		}
		return nil
	})
	var refused *insights.ThresholdError
	switch {
	case errors.As(err, &refused):
		msg := err.Error()
		if refused.Code == "type" {
			msg = fmt.Sprintf("%v: %s: not a value of the right kind", insights.ErrInvalidThresholds, refused.Field)
		}
		writeJSON(w, http.StatusBadRequest, thresholdRefused{Error: msg, Field: refused.Field, Code: refused.Code})
	case errors.Is(err, errBadBody):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		internalError(w, err)
	default:
		writeJSON(w, http.StatusOK, thresholdsAnswer(out))
	}
}
