package store

import (
	"context"
	"testing"
	"time"
)

func TestRunsKeepTheLastFiftyNewestFirst(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	a, _ := s.CreateIntegration(ctx, Integration{Name: "a", Type: "fake", Enabled: true})
	b, _ := s.CreateIntegration(ctx, Integration{Name: "b", Type: "fake", Enabled: true})
	start := time.UnixMilli(1_790_000_000_123).UTC()
	for i := range RunsKept + 5 {
		r := Run{IntegrationID: a.ID, Action: "collect", StartedAt: start.Add(time.Duration(i) * time.Minute), OK: i%2 == 0, Devices: i}
		if !r.OK {
			r.Error, r.Failure, r.Log = "plugin x did not answer", "timeout", "INFO x: connecting"
		}
		if err := s.AddRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddRun(ctx, Run{IntegrationID: b.ID, Action: "backup", StartedAt: start, OK: true}); err != nil {
		t.Fatal(err)
	}

	runs, err := s.ListRuns(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != RunsKept {
		t.Fatalf("runs = %d, want %d", len(runs), RunsKept)
	}
	last := runs[0]
	if last.Devices != RunsKept+4 || !last.StartedAt.Equal(start.Add(time.Duration(RunsKept+4)*time.Minute)) {
		t.Fatalf("newest first: %+v", last)
	}
	if f := runs[1]; f.OK || f.Failure != "timeout" || f.Log != "INFO x: connecting" || f.Error == "" {
		t.Fatalf("a failed run keeps why: %+v", f)
	}
	if runs[len(runs)-1].Devices != 5 {
		t.Fatalf("the oldest kept is run 5, got %d", runs[len(runs)-1].Devices)
	}
	if other, _ := s.ListRuns(ctx, b.ID); len(other) != 1 {
		t.Fatalf("another integration's runs are its own: %d", len(other))
	}

	if err := s.DeleteIntegration(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if runs, _ := s.ListRuns(ctx, a.ID); len(runs) != 0 {
		t.Fatalf("a deleted integration's runs go with it: %d", len(runs))
	}
}
