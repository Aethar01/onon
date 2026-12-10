package config

import "testing"

func TestAnimationFrameOptionIsClamped(t *testing.T) {
	cfg := Default()
	desc := configOptions["animation_frame_ms"]

	if err := desc.applyText(&cfg, "24"); err != nil {
		t.Fatal(err)
	}
	if cfg.AnimationFrameMS != 24 {
		t.Fatalf("expected animation frame=24, got %d", cfg.AnimationFrameMS)
	}

	if err := desc.applyText(&cfg, "-3"); err != nil {
		t.Fatal(err)
	}
	if cfg.AnimationFrameMS != 0 {
		t.Fatalf("expected a negative animation frame to follow the display, got %d", cfg.AnimationFrameMS)
	}
}

func TestSmoothScrollDampeningOptionIsClamped(t *testing.T) {
	cfg := Default()
	desc := configOptions["smooth_scroll_dampening"]

	if err := desc.applyText(&cfg, "0.6"); err != nil {
		t.Fatal(err)
	}
	if cfg.SmoothScrollDampening != 0.6 {
		t.Fatalf("expected dampening=0.6, got %v", cfg.SmoothScrollDampening)
	}

	if err := desc.applyText(&cfg, "2"); err != nil {
		t.Fatal(err)
	}
	if cfg.SmoothScrollDampening != 1 {
		t.Fatalf("expected upper clamp=1, got %v", cfg.SmoothScrollDampening)
	}

	if err := desc.applyText(&cfg, "0"); err != nil {
		t.Fatal(err)
	}
	if cfg.SmoothScrollDampening != 0.01 {
		t.Fatalf("expected lower clamp=0.01, got %v", cfg.SmoothScrollDampening)
	}
}

func TestSmoothZoomOptionUsesIndependentSourcesAndDampening(t *testing.T) {
	cfg := Default()
	sources := configOptions["smooth_zoom"]
	if err := sources.applyText(&cfg, `{ trackpad = false }`); err != nil {
		t.Fatal(err)
	}
	if cfg.SmoothZoomSources != SmoothInputMouse|SmoothInputKeyboard {
		t.Fatalf("expected only trackpad zoom smoothing to be disabled, got %q", formatInputSources(cfg.SmoothZoomSources, SmoothInputAll))
	}

	dampening := configOptions["smooth_zoom_dampening"]
	if err := dampening.applyText(&cfg, "0.6"); err != nil {
		t.Fatal(err)
	}
	if cfg.SmoothZoomDampening != 0.6 {
		t.Fatalf("expected smooth_zoom_dampening=0.6, got %v", cfg.SmoothZoomDampening)
	}
}
