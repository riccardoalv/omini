package collector

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/riccardoalv/omini/internal/insights"
)

// ThresholdsSetting is the settings key of the alert thresholds the user set
// (a JSON object; a field it lacks keeps its default).
const ThresholdsSetting = "alert_thresholds"

// AlertThresholds are the thresholds the rules use: the user's, over the
// defaults. A stored value that no longer validates is ignored (logged);
// disabled alert types no rule raises any more are dropped.
func (c *Collector) AlertThresholds(ctx context.Context) insights.Thresholds {
	def := insights.DefaultThresholds()
	v, ok, err := c.store.GetSetting(ctx, ThresholdsSetting)
	if err != nil {
		slog.Warn("could not read the alert thresholds", "err", err)
		return def
	}
	if !ok {
		return def
	}
	t := def
	if err := json.Unmarshal([]byte(v), &t); err != nil {
		slog.Warn("ignoring unreadable alert thresholds", "err", err)
		return def
	}
	// An alert type an older version raised is no reason to drop the rest.
	t.CleanDisabled()
	if err := t.Validate(); err != nil {
		slog.Warn("ignoring invalid alert thresholds", "err", err)
		return def
	}
	return t
}

// SetAlertThresholds saves the thresholds, all or none (an invalid one is
// insights.ErrInvalidThresholds), and asks for a round: they apply from it.
func (c *Collector) SetAlertThresholds(ctx context.Context, t insights.Thresholds) (insights.Thresholds, error) {
	c.thresholdsMu.Lock()
	defer c.thresholdsMu.Unlock()
	return c.saveThresholds(ctx, t)
}

// UpdateAlertThresholds changes the thresholds in use with apply (the fields
// a request gives, over the current values) and saves them like
// SetAlertThresholds. Changes run one at a time: two at once would both
// start from the same values, and the later would undo the earlier. An error
// from apply changes nothing and is returned as is.
func (c *Collector) UpdateAlertThresholds(ctx context.Context, apply func(*insights.Thresholds) error) (insights.Thresholds, error) {
	c.thresholdsMu.Lock()
	defer c.thresholdsMu.Unlock()
	t := c.AlertThresholds(ctx)
	if err := apply(&t); err != nil {
		return insights.Thresholds{}, err
	}
	return c.saveThresholds(ctx, t)
}

func (c *Collector) saveThresholds(ctx context.Context, t insights.Thresholds) (insights.Thresholds, error) {
	if err := t.Validate(); err != nil {
		return insights.Thresholds{}, err
	}
	t.CleanDisabled()
	raw, err := json.Marshal(t)
	if err != nil {
		return insights.Thresholds{}, err
	}
	if err := c.store.SetSetting(ctx, ThresholdsSetting, string(raw)); err != nil {
		return insights.Thresholds{}, err
	}
	c.Refresh()
	return c.AlertThresholds(ctx), nil
}
