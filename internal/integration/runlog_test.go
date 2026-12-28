package integration

import (
	"context"
	"strings"
	"testing"
)

func TestRunLogIgnoresEverythingWhenAbsent(t *testing.T) {
	l := RunLogFrom(context.Background())
	l.Write("x")
	l.Fail(FailureTimeout)
	if l.String() != "" || l.Failure() != "" {
		t.Fatal("a missing run log must stay empty")
	}
}

func TestRunLogKeepsTheFirstFailureAndTheEnd(t *testing.T) {
	l := &RunLog{}
	ctx := WithRunLog(context.Background(), l)
	RunLogFrom(ctx).Fail(FailureInvalidAnswer)
	RunLogFrom(ctx).Fail(FailureCrashed)
	if l.Failure() != FailureInvalidAnswer {
		t.Fatalf("failure = %q, the first one must win", l.Failure())
	}
	l.Write("first line")
	l.Write("second line\n")
	if got := l.String(); got != "first line\nsecond line" {
		t.Fatalf("log = %q", got)
	}

	big := &RunLog{}
	for range 4000 {
		big.Write("INFO plugin: reading the controller's sites, page after page")
	}
	big.Write("Traceback: the last line")
	got := big.String()
	if len(got) > RunLogMax+10 || !strings.HasPrefix(got, "…\nINFO") || !strings.HasSuffix(got, "the last line") {
		t.Fatalf("a long log keeps its end from a line start: %d bytes, starts %q", len(got), got[:20])
	}
}
