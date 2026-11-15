package flow

import "math"

// durationWithin compares source seconds with inclusive, representable endpoints.
// Form endpoints in integer milliseconds before converting, without subtraction
// of floats, source rounding or an allowance outside the interval.
// Provider durations can span int64; unrepresentable endpoints fail closed.
// Callers keep their separate rules for unknown or nonpositive durations.
func durationWithin(millis int64, seconds float64, limit int64) bool {
	if limit < 0 || millis < math.MinInt64+limit || millis > math.MaxInt64-limit ||
		math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return false
	}
	lower := float64(millis-limit) / 1000
	upper := float64(millis+limit) / 1000
	return seconds >= lower && seconds <= upper
}
