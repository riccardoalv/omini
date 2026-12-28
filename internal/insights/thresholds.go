package insights

import (
	"errors"
	"fmt"
	"slices"
)

// Default error rates of interface_errors, in errors per minute (receive and
// transmit together, averaged over the last round).
//
// A healthy cable counts no errors at all, so a wired port alerts from a
// handful a minute (a bad patch cable or connector counts one every few
// seconds under traffic). A radio counts frames it could not decode (other
// networks, collisions, interference) as receive errors as part of normal
// work: only a rate well above that background is worth telling.
const (
	WiredErrorsPerMin = 10.0
	WifiErrorsPerMin  = 120.0
)

// Bounds of the settable thresholds.
const (
	MaxErrorsPerMin = 100_000.0
	MinSignalDBM    = -95
	MaxSignalDBM    = -50
	MinTempC        = 30.0
	MaxTempC        = 120.0
)

// SlowUplinkChoices are the speeds below which an uplink is slow, in Mbps.
var SlowUplinkChoices = []int{100, 1000, 2500, 10000}

// ErrInvalidThresholds: a threshold out of its range, or a warning above
// its critical level.
var ErrInvalidThresholds = errors.New("invalid alert thresholds")

// Thresholds are the limits of the rules the user may set. The zero value is
// not usable: start from DefaultThresholds.
type Thresholds struct {
	// WiredErrorsPerMin and WifiErrorsPerMin: interface_errors from this many
	// errors per minute on a wired port or a radio (0: never).
	WiredErrorsPerMin float64 `json:"wired_errors_per_min"`
	WifiErrorsPerMin  float64 `json:"wifi_errors_per_min"`
	// WeakSignalDBM: weak_wifi below this signal.
	WeakSignalDBM int `json:"weak_signal_dbm"`
	// DiskWarnPct, DiskCritPct: disk_full from this use.
	DiskWarnPct float64 `json:"disk_warn_pct"`
	DiskCritPct float64 `json:"disk_crit_pct"`
	// CPUWarnPct (above), CPUCritPct (from): high_cpu.
	CPUWarnPct float64 `json:"cpu_warn_pct"`
	CPUCritPct float64 `json:"cpu_crit_pct"`
	// CPUTempWarnC, CPUTempCritC: hot_cpu from this temperature.
	CPUTempWarnC float64 `json:"cpu_temp_warn_c"`
	CPUTempCritC float64 `json:"cpu_temp_crit_c"`
	// SlowUplinkMbps: slow_uplink below this speed (one of SlowUplinkChoices).
	SlowUplinkMbps int `json:"slow_uplink_mbps"`
	// DisabledRules are the alert types (an insight's Rule, one of Kinds) the
	// user turned off: never raised, so their open alerts resolve on the next
	// round and nothing about them is notified.
	DisabledRules []string `json:"disabled_rules"`
}

// DefaultThresholds are the thresholds when the user set none.
func DefaultThresholds() Thresholds {
	return Thresholds{
		WiredErrorsPerMin: WiredErrorsPerMin,
		WifiErrorsPerMin:  WifiErrorsPerMin,
		WeakSignalDBM:     WeakSignalDBM,
		DiskWarnPct:       DiskWarnPct,
		DiskCritPct:       DiskCritPct,
		CPUWarnPct:        CPUWarnPct,
		CPUCritPct:        CPUCritPct,
		CPUTempWarnC:      CPUTempWarnC,
		CPUTempCritC:      CPUTempCritC,
		SlowUplinkMbps:    SlowUplinkMbps,
		DisabledRules:     []string{},
	}
}

// ThresholdError is a threshold the rules cannot use. Field is its JSON
// name; Code says what is wrong, for the UI to word it: "range" (out of its
// range), "order" (a warning level at or above its critical one, Field being
// the warning) or "choice" (a slow uplink speed not in SlowUplinkChoices, or
// a disabled alert type that is none of Kinds).
type ThresholdError struct {
	Field string
	Code  string
	msg   string
}

func (e *ThresholdError) Error() string { return ErrInvalidThresholds.Error() + ": " + e.msg }

// Unwrap makes every ThresholdError an ErrInvalidThresholds.
func (e *ThresholdError) Unwrap() error { return ErrInvalidThresholds }

// Validate reports the first threshold out of its range, or a warning level
// at or above its critical one, or an unknown disabled alert type, as a
// *ThresholdError.
func (t Thresholds) Validate() error {
	ranges := []struct {
		field  string
		v      float64
		lo, hi float64
		what   string
	}{
		{"wired_errors_per_min", t.WiredErrorsPerMin, 0, MaxErrorsPerMin, "errors per minute go from 0 (never) to %g"},
		{"wifi_errors_per_min", t.WifiErrorsPerMin, 0, MaxErrorsPerMin, "errors per minute go from 0 (never) to %g"},
		{"weak_signal_dbm", float64(t.WeakSignalDBM), MinSignalDBM, MaxSignalDBM, "a weak Wi-Fi signal is between %g and %g dBm"},
		{"disk_warn_pct", t.DiskWarnPct, 1, 100, "percentages go from %g to %g"},
		{"disk_crit_pct", t.DiskCritPct, 1, 100, "percentages go from %g to %g"},
		{"cpu_warn_pct", t.CPUWarnPct, 1, 100, "percentages go from %g to %g"},
		{"cpu_crit_pct", t.CPUCritPct, 1, 100, "percentages go from %g to %g"},
		{"cpu_temp_warn_c", t.CPUTempWarnC, MinTempC, MaxTempC, "CPU temperatures go from %g to %g °C"},
		{"cpu_temp_crit_c", t.CPUTempCritC, MinTempC, MaxTempC, "CPU temperatures go from %g to %g °C"},
	}
	for _, r := range ranges {
		if !within(r.v, r.lo, r.hi) {
			msg := fmt.Sprintf(r.what, r.lo, r.hi)
			if r.lo == 0 {
				msg = fmt.Sprintf(r.what, r.hi)
			}
			return &ThresholdError{Field: r.field, Code: "range", msg: r.field + ": " + msg}
		}
	}
	for _, p := range []struct {
		field      string
		warn, crit float64
	}{
		{"disk_warn_pct", t.DiskWarnPct, t.DiskCritPct},
		{"cpu_warn_pct", t.CPUWarnPct, t.CPUCritPct},
		{"cpu_temp_warn_c", t.CPUTempWarnC, t.CPUTempCritC},
	} {
		if p.warn >= p.crit {
			return &ThresholdError{Field: p.field, Code: "order", msg: p.field + ": a warning level must be below its critical level"}
		}
	}
	if !slices.Contains(SlowUplinkChoices, t.SlowUplinkMbps) {
		return &ThresholdError{
			Field: "slow_uplink_mbps", Code: "choice",
			msg: fmt.Sprintf("slow_uplink_mbps: a slow uplink is below one of %v Mbps", SlowUplinkChoices),
		}
	}
	for _, k := range t.DisabledRules {
		if !IsKind(k) {
			return &ThresholdError{Field: "disabled_rules", Code: "choice", msg: fmt.Sprintf("disabled_rules: %q is no alert type", k)}
		}
	}
	return nil
}

func within(v, lo, hi float64) bool { return v >= lo && v <= hi }

// thresholds are the input's, or the defaults.
func (in Input) thresholds() Thresholds {
	if in.Thresholds == nil {
		return DefaultThresholds()
	}
	return *in.Thresholds
}
