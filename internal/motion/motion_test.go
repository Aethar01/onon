package motion

import (
	"math"
	"testing"
)

func TestSmoothToward(t *testing.T) {
	if got := SmoothToward(10, 20, 0.5, 0, DefaultFrame); got != 10 {
		t.Fatalf("zero elapsed moved to %v", got)
	}
	if got := SmoothToward(10, 20, 1.0, DefaultFrame, DefaultFrame); got != 20 {
		t.Fatalf("dampening=1 got %v, want 20", got)
	}
	if got := SmoothToward(0, 100, 0.5, DefaultFrame, DefaultFrame); math.Abs(got-50) > 1e-9 {
		t.Fatalf("one frame at 0.5 got %v, want 50", got)
	}
	if got := SmoothToward(0, 100, 0.5, 2*DefaultFrame, DefaultFrame); math.Abs(got-75) > 1e-9 {
		t.Fatalf("two frames at 0.5 got %v, want 75", got)
	}
	if got := SmoothToward(0, 1, 2, DefaultFrame, DefaultFrame); got != 1 {
		t.Fatalf("dampening>1 got %v, want 1", got)
	}
	if got := SmoothToward(0, 1, 0, DefaultFrame, DefaultFrame); math.Abs(got-0.01) > 1e-9 {
		t.Fatalf("dampening=0 got %v, want 0.01", got)
	}
}

func TestSqueezePreservesArea(t *testing.T) {
	lo, hi := Squeeze(10, 30, 4)
	if math.Abs((hi-lo)-10) > 1e-9 || math.Abs((lo+hi)/2-20) > 1e-9 {
		t.Fatalf("Squeeze(10, 30, 4) = (%v, %v), want (15, 25)", lo, hi)
	}
	lo, hi = Squeeze(10, 30, 1)
	if lo != 10 || hi != 30 {
		t.Fatalf("Squeeze at 1 changed span: (%v, %v)", lo, hi)
	}
}
