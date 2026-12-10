package viewer

import (
	"log"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"

	"onon/internal/config"
	"onon/internal/remote"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// applyConfigState applies cfg in full, view settings included, as at
// startup and when a document opens.
func (a *App) applyConfigState(cfg config.Config) {
	a.applyTabConfigState(cfg)
	// The UI font is the window's: loading it reads it from disk and
	// drops every text texture, so it is kept unless it changed.
	if a.deferFontLoad && a.window == nil {
		return
	}
	if a.fontFace == nil || a.uiFont != cfg.Theme.Font || a.uiScale != a.displayScale() {
		a.loadUIFont()
	} else {
		a.masks.clear() // shapes drawn by Lua may draw differently
	}
}

// applyTabConfigState applies cfg to the tab shown as applyConfigState
// does, leaving the window's font and shapes as they are, for a new tab
// given the config the window has already.
func (a *App) applyTabConfigState(cfg config.Config) {
	a.config = cfg
	remote.SetHTTPHeaders(cfg.HTTPHeaders)
	a.document.setRemotePolling(cfg.AutoReload)
	a.cancelSmoothZoom()
	a.cancelSmoothScroll()
	a.fitMode = parseFitMode(cfg.FitMode)
	a.renderMode = parseRenderMode(cfg.RenderMode)
	a.altColors = a.wantAltColors(cfg)
	a.dualPage = cfg.DualPage
	a.trimMargins = cfg.TrimMargins
	a.firstPageOffset = cfg.FirstPageOffset
	a.statusBarShown = cfg.StatusBarVisible
	a.applyConfigSettings()
	a.appliedConfig, a.configSeen = cfg, a.configGeneration
}

// applyConfig applies a changed config to the running viewer, only as far as
// it changed. The view settings it holds, such as fit_mode and dual_page, are
// initial values, so one changed since by an action stays unless the config
// changes it or the option is assigned (named in assigned); the UI font and
// rendered tiles are kept unless their own settings change.
func (a *App) applyConfig(cfg config.Config, assigned map[string]bool) {
	for _, w := range a.windowGroup().windows {
		w.applyWindowConfig(cfg, assigned)
	}
}

// applyWindowConfig applies a changed config to one window, as applyConfig
// does to every window.
func (a *App) applyWindowConfig(cfg config.Config, assigned map[string]bool) {
	prev := a.config
	a.config = cfg
	a.configGeneration++
	a.applyConfigSettings()
	// Shapes drawn by Lua may draw differently after any change.
	a.masks.clear()
	if a.renderer != nil {
		a.shaders.reset(a.renderer) // their files may have changed
	}
	a.themeErrors = nil
	if prev.Theme.Font != cfg.Theme.Font {
		a.loadUIFont()
	}
	a.applyTabConfig(prev, cfg, assigned)
	a.showConfigWarnings()
}

// applyTabConfig applies to the tab shown what changed from prev to cfg,
// as applyConfig does; a tab shown again catches up with what changed while
// it was in the background.
func (a *App) applyTabConfig(prev, cfg config.Config, assigned map[string]bool) {
	a.applyTabSettings()
	if prev.AltColors != cfg.AltColors || prev.AltColorsSystem != cfg.AltColorsSystem || assigned["alt_colors"] {
		a.setAltColors(a.wantAltColors(cfg))
	}
	if prev.TrimMargins != cfg.TrimMargins || assigned["trim_margins"] {
		a.setTrimMargins(cfg.TrimMargins)
	} else if prev.TrimPadding != cfg.TrimPadding && a.trimMargins {
		a.retrimPages()
	}
	if a.tilesRenderedDifferently(prev, cfg) {
		a.restyleTiles()
	}
	a.relayoutWithViewportAnchor(func() {
		changed := false
		apply := func(differs bool, option string, set func()) {
			if differs || assigned[option] {
				set()
				changed = true
			}
		}
		apply(prev.FitMode != cfg.FitMode, "fit_mode", func() { a.fitMode = parseFitMode(cfg.FitMode) })
		apply(prev.RenderMode != cfg.RenderMode, "render_mode", func() { a.renderMode = parseRenderMode(cfg.RenderMode) })
		apply(prev.DualPage != cfg.DualPage, "dual_page", func() { a.dualPage = cfg.DualPage })
		apply(prev.FirstPageOffset != cfg.FirstPageOffset, "first_page_offset", func() { a.firstPageOffset = cfg.FirstPageOffset })
		apply(prev.StatusBarVisible != cfg.StatusBarVisible, "status_bar_visible", func() { a.statusBarShown = cfg.StatusBarVisible })
		if changed {
			a.cancelSmoothZoom()
			a.cancelSmoothScroll()
		}
	})
	a.appliedConfig, a.configSeen = cfg, a.configGeneration
}

// toggleOption flips the boolean option name. alt_colors following the OS
// flips from what is shown, and so stops following it.
func (a *App) toggleOption(name string) error {
	if strings.EqualFold(strings.TrimSpace(name), "alt_colors") && a.config.AltColorsSystem {
		return a.runtime.SetOption("alt_colors", strconv.FormatBool(!a.altColors))
	}
	return a.runtime.ToggleOption(name)
}

func (a *App) wantAltColors(cfg config.Config) bool {
	if !cfg.AltColorsSystem {
		return cfg.AltColors
	}
	return a.renderer != nil && sdl.GetSystemTheme() == sdl.SystemThemeDark
}

// followSystemColors switches alternate colors with the OS's dark mode,
// when the config asks for that.
func (a *App) followSystemColors() {
	if a.config.AltColorsSystem {
		a.setAltColors(a.wantAltColors(a.config))
	}
}

// showConfigWarnings shows in the status bar what the configuration was
// applied in spite of, such as theme fields this version does not know;
// they are also logged.
func (a *App) showConfigWarnings() {
	if warnings := a.runtime.TakeWarnings(); len(warnings) > 0 {
		a.message = strings.Join(warnings, "; ")
		a.pendingRedraw = true
	}
}

// applyConfigSettings applies the settings that are cheap to apply whether
// or not they changed.
func (a *App) applyConfigSettings() {
	cfg := a.config
	a.styles = nil
	a.setKeyBindings(cfg.KeyBindings)
	a.mouseBindings = maps.Clone(cfg.MouseBindings)
	a.pageStep = float64(cfg.ScrollStep)
	a.applyTabSettings()
}

// applyTabSettings applies to the tab shown the settings that are cheap to
// apply whether or not they changed.
func (a *App) applyTabSettings() {
	cfg := a.config
	a.zoom = a.clampZoom(a.zoom)
	a.cache.byteLimit = pageCacheByteLimit(cfg)
	a.cache.evict()
	a.document.setDelay(time.Duration(cfg.AutoReloadDelayMS) * time.Millisecond)
}

// loadUIFont loads the theme's UI font at the window's display scale.
func (a *App) loadUIFont() {
	a.clearTextTextureCache()
	a.masks.clear()
	a.closeUIFonts()
	a.uiScale = a.displayScale()
	font := a.config.Theme.Font
	a.uiFont = font
	var warning error
	a.fontFace, a.headingFace, warning = loadUIFonts(font, int(math.Round(float64(font.Size)*a.uiScale)))
	a.logf("load UI font family=%q path=%q size=%d scale=%.2f", font.Family, font.Path, font.Size, a.uiScale)
	if warning != nil && warning.Error() != a.fontWarning {
		log.Printf("UI font: %v", warning)
		a.fontWarning = warning.Error()
	}
}

// tilesRenderedDifferently reports whether tiles rendered under one config
// would come out differently under the other; the alternate colours only
// matter while they are shown.
func (a *App) tilesRenderedDifferently(prev, cfg config.Config) bool {
	return prev.AntiAliasing != cfg.AntiAliasing || a.altColors && (prev.Theme.Alt.Page != cfg.Theme.Alt.Page ||
		prev.Theme.Alt.Foreground != cfg.Theme.Alt.Foreground || prev.AltColorsKeepImages != cfg.AltColorsKeepImages)
}
