package store

import (
	"context"
	"database/sql"
	"time"
)

// Mute is a device whose alerts the user muted: none is raised nor notified
// until Until (nil: until it is unmuted).
type Mute struct {
	NodeID  string     `json:"node_id"`
	Until   *time.Time `json:"until,omitempty"`
	MutedAt time.Time  `json:"muted_at"`
}

// Active reports whether the mute still holds at now.
func (m Mute) Active(now time.Time) bool { return m.Until == nil || m.Until.After(now) }

// MuteNode mutes a node's alerts until the given time (nil: until unmuted),
// replacing a mute it had.
func (s *Store) MuteNode(ctx context.Context, nodeID string, until *time.Time, now time.Time) (Mute, error) {
	var u any
	if until != nil {
		u = until.Unix()
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO alert_mutes (node_id, until, muted_at) VALUES (?, ?, ?)
		ON CONFLICT (node_id) DO UPDATE SET until = excluded.until, muted_at = excluded.muted_at`,
		nodeID, u, now.Unix()); err != nil {
		return Mute{}, err
	}
	m := Mute{NodeID: nodeID, MutedAt: fromUnix(now.Unix())}
	if until != nil {
		t := fromUnix(until.Unix())
		m.Until = &t
	}
	return m, nil
}

// UnmuteNode ends a node's mute (ErrNotFound when it has none).
func (s *Store) UnmuteNode(ctx context.Context, nodeID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM alert_mutes WHERE node_id = ?`, nodeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListMutes returns the mutes that still hold at now, by node; those that
// ended are deleted.
func (s *Store) ListMutes(ctx context.Context, now time.Time) ([]Mute, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM alert_mutes WHERE until IS NOT NULL AND until <= ?`, now.Unix()); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT node_id, until, muted_at FROM alert_mutes ORDER BY node_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mute{}
	for rows.Next() {
		var (
			m     Mute
			until sql.NullInt64
			at    int64
		)
		if err := rows.Scan(&m.NodeID, &until, &at); err != nil {
			return nil, err
		}
		m.MutedAt = fromUnix(at)
		if until.Valid {
			t := fromUnix(until.Int64)
			m.Until = &t
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
