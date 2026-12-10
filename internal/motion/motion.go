// Package motion implements pure, renderer-agnostic animation math:
// exponential smoothing, additive retargeting tweens, elastic squeeze,
// playback clocks, and change trackers.
package motion

import (
	"math"
	"time"
)

// DefaultFrame is the reference 60 Hz frame duration used when no display
// frame duration is configured.
const DefaultFrame = 16 * time.Millisecond

// SmoothToward exponentially approaches target from current over elapsed time
// with dampening specified per reference frame duration.
func SmoothToward(current, target, dampening float64, elapsed, frame time.Duration) float64 {
	if elapsed <= 0 {
		return current
	}
	if frame <= 0 {
		frame = DefaultFrame
	}
	dampening = max(0.01, min(1, dampening))
	if dampening >= 1 {
		return target
	}
	factor := 1 - math.Pow(1-dampening, float64(elapsed)/float64(frame))
	return current + (target-current)*factor
}

// Squeeze narrows the span [lo, hi] about its midpoint to preserve area when
// stretched orthogonally by stretch; values below 1 widen the span.
func Squeeze(lo, hi, stretch float64) (float64, float64) {
	if stretch == 1 || stretch <= 0 {
		return lo, hi
	}
	mid, half := (lo+hi)/2, (hi-lo)/2/math.Sqrt(stretch)
	return mid - half, mid + half
}

// TweenSegment is one additive displacement delta easing to zero since Start.
type TweenSegment struct {
	Delta float64
	Start time.Time
}

// Tween moves smoothly toward To using additive segments so retargeting
// mid-flight continues without velocity discontinuities.
type Tween struct {
	To         float64
	Value      float64
	Segments   []TweenSegment
	Began      time.Time
	StartValue float64
	Seen       uint64
}

// Play tracks elapsed playback time from Start.
type Play struct {
	Start time.Time
	Seen  uint64
}

// Change tracks a discrete ID transition (previous -> current) and when it happened.
type Change struct {
	ID, Prev int
	At       time.Time
	Seen     uint64
}
