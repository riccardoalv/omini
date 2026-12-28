package api_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestAnIntegrationListsItsRuns(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	var created struct {
		ID int64 `json:"id"`
	}
	if code := h.do("POST", "/api/integrations", map[string]any{"type": "demo", "config": map[string]any{}}, &created); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	if err := h.coll.CollectNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	var runs []struct {
		Action  string `json:"action"`
		OK      bool   `json:"ok"`
		Devices int    `json:"devices"`
	}
	if code := h.do("GET", fmt.Sprintf("/api/integrations/%d/runs", created.ID), nil, &runs); code != http.StatusOK {
		t.Fatalf("runs: %d", code)
	}
	if len(runs) != 1 || runs[0].Action != "collect" || !runs[0].OK || runs[0].Devices == 0 {
		t.Fatalf("runs = %+v", runs)
	}
	if code := h.do("GET", "/api/integrations/999/runs", nil, nil); code != http.StatusNotFound {
		t.Fatalf("unknown integration: %d", code)
	}
}
