package plugins

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
)

// excerpt is the part of an answer the core could not read, around where it
// stopped (` near …"tx_power":NaN,"ch…`), so the error says what the plugin
// wrote and not only which character was wrong. The integration's secrets
// are masked: a plugin may echo its configuration.
func excerpt(out []byte, err error, fields []model.FormField, cfg integration.Config) string {
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	var at int
	switch {
	case errors.As(err, &syntax):
		at = int(syntax.Offset)
	case errors.As(err, &typ):
		at = int(typ.Offset)
	default:
		return ""
	}
	at = min(max(at, 0), len(out))
	// Masked whole first, so no secret is cut in half at the window's edge;
	// the error's offset moves by what was masked before it.
	s := masked(string(out), fields, cfg)
	at = min(len(masked(string(out[:at]), fields, cfg)), len(s))
	const before, after = 60, 20
	from, to := max(at-before, 0), min(at+after, len(s))
	for from > 0 && !utf8.RuneStart(s[from]) {
		from--
	}
	for to < len(s) && !utf8.RuneStart(s[to]) {
		to++
	}
	part := strings.Join(strings.Fields(s[from:to]), " ")
	if from > 0 {
		part = "…" + part
	}
	if to < len(s) {
		part += "…"
	}
	return " near `" + part + "`"
}

// masked replaces the values of the integration's secret fields in s.
func masked(s string, fields []model.FormField, cfg integration.Config) string {
	for _, f := range fields {
		if f.Type != model.FormFieldTypeSecret {
			continue
		}
		if v := cfg.String(f.Key); len(v) >= 4 {
			s = strings.ReplaceAll(s, v, "***")
		}
	}
	return s
}
