package integration

import (
	"context"
	"strings"
	"sync"
)

// Failure says what kind of error ended a run, so the run history can tell
// "the device did not answer" from "the plugin crashed" at a glance.
type Failure string

const (
	FailureTimeout       Failure = "timeout"        // no answer within the time limit
	FailureInvalidAnswer Failure = "invalid_answer" // the answer was not the JSON the protocol expects
	FailureTooLarge      Failure = "too_large"      // the answer was over the size limit
	FailureCrashed       Failure = "crashed"        // the process failed without an answer
	FailureReported      Failure = "reported"       // the integration reported the error itself (wrong key, unreachable)
	FailurePanicked      Failure = "panicked"       // a bug in a built-in integration
)

// RunLogMax is how much of a run's log is kept: its end, where the
// traceback and the last messages are.
const RunLogMax = 32 << 10

// RunLog collects what an integration logs during one run (a plugin's
// stderr) and the kind of failure that ended it, for the run history.
// A nil *RunLog ignores everything, so integrations write to it unchecked.
type RunLog struct {
	mu      sync.Mutex
	text    strings.Builder
	failure Failure
}

type runLogKey struct{}

// WithRunLog makes the integration record its run in l.
func WithRunLog(ctx context.Context, l *RunLog) context.Context {
	return context.WithValue(ctx, runLogKey{}, l)
}

// RunLogFrom returns the run log set by WithRunLog, or nil.
func RunLogFrom(ctx context.Context) *RunLog {
	l, _ := ctx.Value(runLogKey{}).(*RunLog)
	return l
}

// Write appends text (already free of credentials) to the log.
func (l *RunLog) Write(s string) {
	if l == nil || s == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text.WriteString(s)
	if !strings.HasSuffix(s, "\n") {
		l.text.WriteByte('\n')
	}
}

// Fail records the kind of failure; the first one wins.
func (l *RunLog) Fail(f Failure) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failure == "" {
		l.failure = f
	}
}

// Failure returns the recorded failure ("" when none was).
func (l *RunLog) Failure() Failure {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.failure
}

// String returns the log, cut to its last RunLogMax bytes on a line start.
func (l *RunLog) String() string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s := strings.TrimRight(l.text.String(), "\n")
	if len(s) <= RunLogMax {
		return s
	}
	s = s[len(s)-RunLogMax:]
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return "…\n" + s
}
