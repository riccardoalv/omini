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
// defaults. A stored value that no longer validates is ignored (logged).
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
	if err := t.Validate(); err != nil {
		slog.Warn("ignoring invalid alert thresholds", "err", err)
		return def
	}
	return t
}

// SetAlertThresholds saves the thresholds, all or none (an invalid one is
// insights.ErrInvalidThresholds), and asks for a round: they apply from it.
func (c *Collector) SetAlertThresholds(ctx context.Context, t insights.Thresholds) (insights.Thresholds, error) {
	if err := t.Validate(); err != nil {
		return insights.Thresholds{}, err
	}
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
