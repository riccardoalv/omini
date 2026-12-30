package api_test

import (
	"net/http"
	"testing"

	"github.com/riccardoalv/omini/internal/sandbox"
)

func TestPluginSandboxStatus(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.do("GET", "/api/plugins/sandbox", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("without login: %d", code)
	}
	h.login()
	var st sandbox.Status
	if code := h.do("GET", "/api/plugins/sandbox", nil, &st); code != 200 || st.Enabled || st.Reason == "" {
		t.Fatalf("no sandbox: %d %+v", code, st)
	}
	h.plugs.Sandbox = &sandbox.Sandbox{Mode: sandbox.ModeAuto, ABI: 6}
	var on sandbox.Status
	if code := h.do("GET", "/api/plugins/sandbox", nil, &on); code != 200 || !on.Enabled || on.ABI != 6 || on.Reason != "" {
		t.Fatalf("sandbox: %d %+v", code, on)
	}
	// The diagnostics file says it too.
	var bundle map[string]any
	h.do("GET", "/api/diagnostics", nil, &bundle)
	if sb, _ := bundle["plugin_sandbox"].(map[string]any); sb["enabled"] != true {
		t.Fatalf("diagnostics: %v", bundle["plugin_sandbox"])
	}
}
