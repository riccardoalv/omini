package store

import (
	"context"
	"time"
)

// RunsKept is how many runs are kept per integration.
const RunsKept = 50

// Run is one run of an integration: a collection, a change or a backup.
type Run struct {
	ID            int64     `json:"id"`
	IntegrationID int64     `json:"integration_id"`
	Action        string    `json:"action"` // collect | apply | backup
	StartedAt     time.Time `json:"started_at"`
	DurationMs    int64     `json:"duration_ms"`
	OK            bool      `json:"ok"`
	Error         string    `json:"error,omitempty"`
	Failure       string    `json:"failure,omitempty"` // integration.Failure
	Devices       int       `json:"devices"`
	Log           string    `json:"log,omitempty"` // what the integration logged, free of credentials
}

// AddRun records a run and drops the integration's runs beyond RunsKept.
func (s *Store) AddRun(ctx context.Context, r Run) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO integration_runs (integration_id, action, started_at, duration_ms, ok, error, failure, devices, log)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.IntegrationID, r.Action, r.StartedAt.UnixMilli(), r.DurationMs, boolInt(r.OK), r.Error, r.Failure, r.Devices, r.Log,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM integration_runs WHERE integration_id = ? AND id <= (
			SELECT id FROM integration_runs WHERE integration_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?
		)`, r.IntegrationID, r.IntegrationID, RunsKept); err != nil {
		return err
	}
	return tx.Commit()
}

// ListRuns returns an integration's runs, newest first.
func (s *Store) ListRuns(ctx context.Context, integrationID int64) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, integration_id, action, started_at, duration_ms, ok, error, failure, devices, log
		FROM integration_runs WHERE integration_id = ? ORDER BY id DESC LIMIT ?`, integrationID, RunsKept)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var (
			r       Run
			started int64
			ok      int
		)
		if err := rows.Scan(&r.ID, &r.IntegrationID, &r.Action, &started, &r.DurationMs, &ok,
			&r.Error, &r.Failure, &r.Devices, &r.Log); err != nil {
			return nil, err
		}
		r.StartedAt, r.OK = time.UnixMilli(started).UTC(), ok == 1
		out = append(out, r)
	}
	return out, rows.Err()
}
