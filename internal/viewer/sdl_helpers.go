package viewer

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"

	"onon/internal/cache"
	"onon/internal/config"

	textfont "github.com/go-text/typesetting/font"
	sfnt "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/fontscan"
	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// cachedFontFace caches the per-rune metrics that measuring text looks up:
// a face read from a file would otherwise read it for every rune measured.
type cachedFontFace struct {
	font.Face
	file     *os.File // the face's font, or nil for one in memory
	advances map[rune]glyphAdvance
	kerns    map[[2]rune]fixed.Int26_6
}

type glyphAdvance struct {
	advance fixed.Int26_6
	ok      bool
}

func newCachedFontFace(face font.Face, file *os.File) *cachedFontFace {
	return &cachedFontFace{Face: face, file: file, advances: map[rune]glyphAdvance{}, kerns: map[[2]rune]fixed.Int26_6{}}
}

func (f *cachedFontFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) {
	if a, ok := f.advances[r]; ok {
		return a.advance, a.ok
	}
	advance, ok := f.Face.GlyphAdvance(r)
	f.advances[r] = glyphAdvance{advance, ok}
	return advance, ok
}

func (f *cachedFontFace) Kern(r0, r1 rune) fixed.Int26_6 {
	pair := [2]rune{r0, r1}
	if k, ok := f.kerns[pair]; ok {
		return k
	}
	k := f.Face.Kern(r0, r1)
	f.kerns[pair] = k
	return k
}

func (f *cachedFontFace) Close() error {
	var faceErr error
	if closer, ok := f.Face.(interface{ Close() error }); ok {
		faceErr = closer.Close()
	}
	if f.file == nil {
		return faceErr
	}
	fileErr := f.file.Close()
	if faceErr != nil {
		return faceErr
	}
	return fileErr
}

type ttcFontReaderAt struct {
	source    *os.File
	directory []byte
	shift     int64
}

func (r *ttcFontReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative font read offset")
	}

	total := 0
	if off < r.shift {
		start := int(off)
		n := len(p)
		if remaining := len(r.directory) - start; n > remaining {
			n = remaining
		}
		copy(p[:n], r.directory[start:start+n])
		total += n
		p = p[n:]
		off += int64(n)
		if len(p) == 0 {
			return total, nil
		}
	}

	n, err := r.source.ReadAt(p, off-r.shift)
	return total + n, err
}

// systemUIFamilies are the platform's interface fonts, tried in order when
// the theme names none, or names one that is not installed.
func systemUIFamilies() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"System Font", "Helvetica Neue"}
	case "windows":
		return []string{"Segoe UI", "Tahoma"}
	default:
		return []string{"Adwaita Sans", "Cantarell", "Noto Sans", "Ubuntu", "DejaVu Sans", "Liberation Sans"}
	}
}

// loadUIFonts loads the theme's UI font at size pixels, and a heavier face
// of it for headings, which is the same face when the font has no heavier
// weight. Without a font path or family it loads the system's interface
// font. warning, if not nil, says why the font is not the one asked for;
// with no font at all the faces are the built-in bitmap font.
func loadUIFonts(f config.ThemeFont, size int) (regular, heading font.Face, warning error) {
	size = max(1, size)
	regular, heading, warning = loadUIFontFaces(f, size)
	// Characters the UI font lacks are drawn in installed fonts that have
	// them, found from the same families.
	families := systemUIFamilies()
	if f.Family != "" {
		families = append([]string{f.Family}, families...)
	}
	aspect := func(weight int) textfont.Aspect {
		a := textfont.Aspect{Style: textfont.StyleNormal, Weight: textfont.Weight(weight), Stretch: textfont.StretchNormal}
		if f.Style == "italic" || f.Style == "oblique" {
			a.Style = textfont.StyleItalic
		}
		return a
	}
	wrapped := newFallbackFace(regular, families, aspect(f.Weight), size)
	if heading == regular {
		return wrapped, wrapped, warning
	}
	return wrapped, newFallbackFace(heading, families, aspect(min(900, f.Weight+200)), size), warning
}

// loadUIFontFaces loads the faces loadUIFonts describes, without falling
// back for characters they lack.
func loadUIFontFaces(f config.ThemeFont, size int) (regular, heading font.Face, warning error) {
	if f.Path != "" {
		face, err := loadFontFile(f.Path, size)
		if err == nil {
			return face, face, nil
		}
		warning = fmt.Errorf("font.path %q: %w", f.Path, err)
	}
	err := withSystemFontMap(func(fontMap *fontscan.FontMap) {
		families := systemUIFamilies()
		if f.Family != "" {
			families = append([]string{f.Family}, families...)
		}
		for _, family := range families {
			reg, location, err := loadInstalledFont(fontMap, family, f.Style, f.Weight, size)
			if err != nil {
				if family == f.Family && warning == nil {
					warning = fmt.Errorf("font.family %q is not installed", family)
				}
				continue
			}
			head, headingLocation, err := loadInstalledFont(fontMap, family, f.Style, min(900, f.Weight+200), size)
			if err != nil || headingLocation == location {
				if head != nil {
					closeFontFace(head)
				}
				head = reg // the same font, as a variable font gives
			}
			if warning != nil {
				warning = fmt.Errorf("%w; using %s", warning, family)
			}
			regular, heading = reg, head
			return
		}
	})
	if err != nil {
		return basicfont.Face7x13, basicfont.Face7x13, fmt.Errorf("listing installed fonts: %w; set onon.theme.font.path", err)
	}
	if regular != nil {
		return regular, heading, warning
	}
	families := systemUIFamilies()
	if f.Family != "" {
		families = append([]string{f.Family}, families...)
	}
	return basicfont.Face7x13, basicfont.Face7x13, fmt.Errorf("no interface font found (tried %s); set onon.theme.font.family or onon.theme.font.path", strings.Join(families, ", "))
}

// systemFontMap finds installed fonts, keeping each it finds whole in memory,
// which is tens of megabytes for a variable one: it is forgotten at rest, and
// made again in a moment.
var systemFontMap struct {
	mu sync.Mutex
	*fontscan.FontMap
}

func withSystemFontMap(fn func(*fontscan.FontMap)) error {
	m := &systemFontMap
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FontMap == nil {
		fm := fontscan.NewFontMap(log.New(io.Discard, "", 0))
		if err := fm.UseSystemFonts(""); err != nil {
			return err
		}
		m.FontMap = fm
	}
	fn(m.FontMap)
	return nil
}

func forgetSystemFontMap() {
	systemFontMap.mu.Lock()
	systemFontMap.FontMap = nil
	systemFontMap.mu.Unlock()
}

// loadInstalledFont loads the installed family closest to style and weight.
// It fails rather than substitute another family.
func loadInstalledFont(fontMap *fontscan.FontMap, family, style string, weight, size int) (font.Face, fontscan.Location, error) {
	aspect := textfont.Aspect{Style: textfont.StyleNormal, Weight: textfont.Weight(weight), Stretch: textfont.StretchNormal}
	if style == "italic" || style == "oblique" {
		aspect.Style = textfont.StyleItalic
	}
	location, ok := closestFont(fontMap.FindSystemFonts(family), aspect)
	if !ok {
		return nil, fontscan.Location{}, fmt.Errorf("no installed font matches %q", family)
	}
	loaded, err := loadFontFileAt(location.File, size, int(location.Index))
	if err != nil {
		return nil, location, err
	}
	if _, ok := loaded.GlyphAdvance('M'); !ok {
		closeFontFace(loaded)
		return nil, location, fmt.Errorf("font %q has no letters", family)
	}
	return loaded, location, nil
}

// closestFont is the font of a family closest to aspect, as CSS has it: by
// stretch, then style, then weight. It reads no more of each than says what
// it is, where a fontscan.FontMap would load the one it finds whole.
func closestFont(fonts []fontscan.Location, aspect textfont.Aspect) (closest fontscan.Location, found bool) {
	var least [3]float32
	var file string
	var aspects []textfont.Aspect // of the fonts in file
	for _, location := range fonts {
		if location.File != file {
			file, aspects = location.File, fontAspects(location.File)
		}
		if int(location.Index) >= len(aspects) {
			continue
		}
		is := aspects[location.Index]
		away := [3]float32{stretchDistance(is.Stretch, aspect.Stretch), 0, weightDistance(is.Weight, aspect.Weight)}
		if is.Style != aspect.Style {
			away[1] = 1
		}
		if !found || slices.Compare(away[:], least[:]) < 0 {
			closest, least, found = location, away, true
		}
	}
	return closest, found
}

// stretchDistance puts any narrower than wanted before any wider.
func stretchDistance(is, want textfont.Stretch) float32 {
	if is > want {
		return 100 + float32(is-want)
	}
	return float32(want - is)
}

// weightDistance puts any heavier than wanted before any lighter when more
// than 500 is wanted, and otherwise after, but for those up to 500 when at
// least 400 is.
func weightDistance(is, want textfont.Weight) float32 {
	switch {
	case is >= want && (want > 500 || want >= 400 && is <= 500):
		return float32(is - want)
	case is <= want:
		return 1000 + float32(want-is)
	default:
		return 2000 + float32(is-want)
	}
}

// fontAspects reads the style, weight and stretch of each font in a file.
func fontAspects(path string) []textfont.Aspect {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	fonts, err := sfnt.NewLoaders(file)
	if err != nil {
		return nil
	}
	aspects := make([]textfont.Aspect, len(fonts))
	var buffer []byte
	for i, f := range fonts {
		var is textfont.Description
		is, buffer = textfont.Describe(f, buffer)
		is.Aspect.SetDefaults()
		aspects[i] = is.Aspect
	}
	return aspects
}

func loadFontFile(path string, size int) (font.Face, error) {
	return loadFontFileAt(path, size, 0)
}

func loadFontFileAt(path string, size, collectionIndex int) (font.Face, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	reader, err := openTypeFontReaderAt(file, collectionIndex)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	fnt, err := opentype.ParseReaderAt(reader)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	face, err := opentype.NewFace(fnt, &opentype.FaceOptions{
		Size: float64(size),
		DPI:  72,
	})
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return newCachedFontFace(face, file), nil
}

func openTypeFontReaderAt(file *os.File, collectionIndex int) (io.ReaderAt, error) {
	if collectionIndex < 0 {
		return nil, fmt.Errorf("negative font collection index")
	}
	var header [12]byte
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return nil, err
	}
	if string(header[:4]) != "ttcf" {
		if collectionIndex != 0 {
			return nil, fmt.Errorf("font is not a collection")
		}
		return file, nil
	}
	numFonts := int(binary.BigEndian.Uint32(header[8:12]))
	if numFonts == 0 {
		return nil, fmt.Errorf("font collection contains no fonts")
	}
	if collectionIndex >= numFonts {
		return nil, fmt.Errorf("font collection index %d out of range %d", collectionIndex, numFonts)
	}
	var offsetBytes [4]byte
	if _, err := file.ReadAt(offsetBytes[:], int64(12+collectionIndex*4)); err != nil {
		return nil, err
	}
	return newTTCFontReaderAt(file, int64(binary.BigEndian.Uint32(offsetBytes[:])))
}

func newTTCFontReaderAt(file *os.File, fontOffset int64) (io.ReaderAt, error) {
	var header [12]byte
	if _, err := file.ReadAt(header[:], fontOffset); err != nil {
		return nil, err
	}

	numTables := int(binary.BigEndian.Uint16(header[4:6]))
	directorySize := 12 + 16*numTables
	directory := make([]byte, directorySize)
	if _, err := file.ReadAt(directory, fontOffset); err != nil {
		return nil, err
	}

	shift := uint32(directorySize)
	for i := 0; i < numTables; i++ {
		offsetPos := 12 + i*16 + 8
		offset := binary.BigEndian.Uint32(directory[offsetPos : offsetPos+4])
		if offset > ^uint32(0)-shift {
			return nil, fmt.Errorf("font table offset overflow")
		}
		binary.BigEndian.PutUint32(directory[offsetPos:offsetPos+4], offset+shift)
	}

	return &ttcFontReaderAt{
		source:    file,
		directory: directory,
		shift:     int64(shift),
	}, nil
}

// closeUIFonts closes the UI faces, the heading face being the regular one
// when the font has no heavier weight.
func (s *sdlState) closeUIFonts() {
	s.canvas.closeFaces()
	if s.headingFace != s.fontFace {
		closeFontFace(s.headingFace)
	}
	closeFontFace(s.fontFace)
	s.fontFace, s.headingFace = nil, nil
}

func closeFontFace(face font.Face) {
	if closer, ok := face.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
}

func textureFromRGBA(renderer *sdl.Renderer, rgba *image.RGBA) (*sdl.Texture, error) {
	return textureFromPixels(renderer, rgba.Bounds().Dx(), rgba.Bounds().Dy(), rgba.Pix, rgba.Stride)
}

func textureFromNRGBA(renderer *sdl.Renderer, img *image.NRGBA) (*sdl.Texture, error) {
	return textureFromPixels(renderer, img.Bounds().Dx(), img.Bounds().Dy(), img.Pix, img.Stride)
}

func textureFromPixels(renderer *sdl.Renderer, w, h int, pix []byte, stride int) (*sdl.Texture, error) {
	tex := createTexture(renderer, sdl.PixelFormatRGBA32, sdl.TextureAccessStatic, int32(w), int32(h))
	if tex == nil {
		return nil, sdlError("create texture")
	}
	if len(pix) > 0 {
		if !updateTexture(tex, nil, pix, stride) {
			destroyTexture(tex)
			return nil, sdlError("update texture")
		}
	}
	if !setTextureBlendMode(tex, sdl.BlendModeBlend) {
		destroyTexture(tex)
		return nil, sdlError("set texture blend mode")
	}
	return tex, nil
}

func measureText(face font.Face, s string) int {
	if s == "" {
		return 0
	}
	var d font.Drawer
	d.Face = face
	return d.MeasureString(s).Ceil()
}

// textPixels is what textTexture draws in, kept for the next text.
var textPixels []byte

// textTexture draws s in white, to be tinted as it is drawn.
func textTexture(renderer *sdl.Renderer, face font.Face, s string) (*sdl.Texture, int, int, int, error) {
	width := measureText(face, s)
	metrics := face.Metrics()
	ascent := metrics.Ascent.Ceil()
	height := metrics.Height.Ceil()
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if need := 4 * width * height; cap(textPixels) < need {
		textPixels = make([]byte, need)
	} else {
		clear(textPixels[:need])
	}
	img := &image.RGBA{Pix: textPixels[:4*width*height], Stride: 4 * width, Rect: image.Rect(0, 0, width, height)}
	d := &font.Drawer{
		Dst:  img,
		Src:  image.White,
		Face: face,
		Dot:  fixed.P(0, ascent),
	}
	d.DrawString(s)
	tex, err := textureFromRGBA(renderer, img)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	// The drawer leaves premultiplied pixels, which blended as straight
	// alpha would darken every anti-aliased edge a second time.
	if !setTextureBlendMode(tex, sdl.BlendModeBlendPremultiplied) {
		destroyTexture(tex)
		return nil, 0, 0, 0, sdlError("set texture blend mode")
	}
	return tex, width, height, ascent, nil
}

const maxTextTextureCacheEntries = 512

// textTextureKey is a string as drawn: only its text and face, since
// it is tinted to its colour and opacity as it is drawn.
type textTextureKey struct {
	text string
	face font.Face
}

type cachedTextTexture struct {
	texture *sdl.Texture
	width   int
	height  int
	ascent  int
	tinted  bool
	tintR   uint8
	tintG   uint8
	tintB   uint8
	tintA   uint8
}

func (a *App) drawText(renderer *sdl.Renderer, s string, x, baselineY int, clr color.RGBA) error {
	return a.drawTextFace(renderer, s, x, baselineY, clr, false)
}

func (a *App) drawTextFace(renderer *sdl.Renderer, s string, x, baselineY int, clr color.RGBA, heading bool) error {
	face := a.fontFace
	if heading {
		face = a.headingFont()
	}
	// A font with no heavier weight, as a variable font is to x/image, is
	// emboldened.
	return a.drawTextWithFace(renderer, s, x, baselineY, clr, face, heading && a.headingFont() == a.fontFace)
}

// drawTextWithFace draws s in face with its baseline at baselineY, with
// embolden drawing it again a pixel over. Repeated strings are cached as a
// single texture for one-quad rendering; one-off/dynamic strings (e.g. while
// typing or scrolling fast) draw directly from the glyph atlas with zero
// texture creation or eviction churn.
func (a *App) drawTextWithFace(renderer *sdl.Renderer, s string, x, baselineY int, clr color.RGBA, face font.Face, embolden bool) error {
	if s == "" {
		return nil
	}
	var shift float32
	if embolden {
		shift = float32(max(1, a.ipx(0.5)))
	}
	key := textTextureKey{text: s, face: face}
	if entry, ok := a.textCache.get(key); ok {
		return a.drawCachedText(renderer, entry, x, baselineY, clr, embolden, shift)
	}
	if a.textCache.noteSeen(key) {
		entry, err := a.cachedTextTexture(renderer, s, face)
		if err != nil {
			return err
		}
		return a.drawCachedText(renderer, entry, x, baselineY, clr, embolden, shift)
	}
	if handled, err := a.glyphAtlas.drawString(renderer, face, s, x, baselineY, clr, shift); handled {
		return err
	}
	entry, err := a.cachedTextTexture(renderer, s, face)
	if err != nil {
		return err
	}
	return a.drawCachedText(renderer, entry, x, baselineY, clr, embolden, shift)
}

func (a *App) drawCachedText(renderer *sdl.Renderer, entry *cachedTextTexture, x, baselineY int, clr color.RGBA, embolden bool, shift float32) error {
	tintCachedText(entry, clr)
	dst := sdl.FRect{X: float32(x), Y: float32(baselineY - entry.ascent), W: float32(entry.width), H: float32(entry.height)}
	if err := renderBool(renderTexture(renderer, entry.texture, nil, &dst), "render text"); err != nil {
		return err
	}
	if embolden {
		dst.X += shift
		return renderBool(renderTexture(renderer, entry.texture, nil, &dst), "render text")
	}
	return nil
}

// headingFont is the heavier face used for bold text and headings.
func (a *App) headingFont() font.Face {
	if a.headingFace != nil {
		return a.headingFace
	}
	return a.fontFace
}

// tintText sets a premultiplied texture's colour and alpha modulation to clr.
func tintText(tex *sdl.Texture, clr color.RGBA) {
	r, g, b, a := clr.RGBA()
	alpha := uint16(a >> 8)
	pr := uint8((uint16(r>>8)*alpha + 127) / 255)
	pg := uint8((uint16(g>>8)*alpha + 127) / 255)
	pb := uint8((uint16(b>>8)*alpha + 127) / 255)
	setTextureColorMod(tex, pr, pg, pb)
	setTextureAlphaMod(tex, uint8(alpha))
}

// tintCachedText sets entry's texture colour and alpha modulation to clr
// (premultiplied by alpha, matching white premultiplied text textures),
// skipping the SDL calls when the modulation already matches.
func tintCachedText(entry *cachedTextTexture, clr color.RGBA) {
	r, g, b, a := clr.RGBA()
	alpha := uint16(a >> 8)
	pr := uint8((uint16(r>>8)*alpha + 127) / 255)
	pg := uint8((uint16(g>>8)*alpha + 127) / 255)
	pb := uint8((uint16(b>>8)*alpha + 127) / 255)
	pa := uint8(alpha)
	if entry.tinted && entry.tintR == pr && entry.tintG == pg && entry.tintB == pb && entry.tintA == pa {
		return
	}
	setTextureColorMod(entry.texture, pr, pg, pb)
	setTextureAlphaMod(entry.texture, pa)
	entry.tinted = true
	entry.tintR, entry.tintG, entry.tintB, entry.tintA = pr, pg, pb, pa
}

func (a *App) cachedTextTexture(renderer *sdl.Renderer, s string, face font.Face) (*cachedTextTexture, error) {
	key := textTextureKey{text: s, face: face}
	if entry, ok := a.textCache.get(key); ok {
		return entry, nil
	}
	tex, w, h, ascent, err := textTexture(renderer, face, s)
	if err != nil {
		return nil, err
	}
	entry := &cachedTextTexture{texture: tex, width: w, height: h, ascent: ascent}
	a.textCache.add(key, entry)
	return entry, nil
}

// textTextureCache keeps rendered strings, evicting the least recently used
// once full. Its zero value is empty and ready to use.
type textTextureCache struct {
	lru  cache.LRU[textTextureKey, *cachedTextTexture]
	seen map[textTextureKey]struct{}
}

// noteSeen records key and reports whether it had already been seen recently,
// providing a 2-hit admission filter so one-off dynamic strings stay on the
// glyph atlas and never evict repeated static strings.
func (c *textTextureCache) noteSeen(key textTextureKey) bool {
	if _, ok := c.seen[key]; ok {
		delete(c.seen, key)
		return true
	}
	if c.seen == nil {
		c.seen = make(map[textTextureKey]struct{}, 64)
	} else if len(c.seen) >= maxTextTextureCacheEntries {
		clear(c.seen)
	}
	c.seen[key] = struct{}{}
	return false
}

func (c *textTextureCache) ensure() {
	if c.lru.MaxEntries == 0 {
		c.lru.MaxEntries = maxTextTextureCacheEntries
		c.lru.OnEvict = func(_ textTextureKey, tex *cachedTextTexture) { destroyTexture(tex.texture) }
	}
}

func (c *textTextureCache) get(key textTextureKey) (*cachedTextTexture, bool) {
	return c.lru.Get(key)
}

func (c *textTextureCache) add(key textTextureKey, tex *cachedTextTexture) {
	c.ensure()
	c.lru.Put(key, tex)
}

func (c *textTextureCache) clear() {
	c.lru.Clear()
	c.seen = nil
}

func (s *sdlState) clearTextTextureCache() {
	truncations = nil // which hold their faces
	s.textCache.clear()
	s.glyphAtlas.clear()
}

func (s *sdlState) Close() {
	s.clearTextTextureCache()
	s.canvas.clearImages()
	s.masks.clear()
	if s.renderer != nil {
		s.shaders.reset(s.renderer)
		s.shaders.releaseTextures()
	}
	s.closeUIFonts()
	s.destroyCursors()
	if s.autoscrollMarker != nil {
		destroyTexture(s.autoscrollMarker)
		s.autoscrollMarker = nil
	}
	if s.renderer != nil {
		sdl.DestroyRenderer(s.renderer)
		s.renderer = nil
	}
	if s.window != nil {
		sdl.DestroyWindow(s.window)
		s.window = nil
	}
}

// fillRect fills rect in clr.
func fillRect(renderer *sdl.Renderer, rect sdl.FRect, clr color.RGBA) error {
	if !setRenderDrawColor(renderer, clr.R, clr.G, clr.B, clr.A) {
		return sdlError("set draw color")
	}
	return renderBool(renderFillRect(renderer, &rect), "fill rect")
}

func strokeRect(renderer *sdl.Renderer, rect sdl.FRect, clr color.RGBA, width int) error {
	if width < 1 {
		width = 1
	}
	if !setRenderDrawColor(renderer, clr.R, clr.G, clr.B, clr.A) {
		return sdlError("set draw color")
	}
	for i := 0; i < width; i++ {
		inset := float32(i)
		r := sdl.FRect{X: rect.X + inset, Y: rect.Y + inset, W: rect.W - inset*2, H: rect.H - inset*2}
		if r.W <= 0 || r.H <= 0 {
			break
		}
		if !sdl.RenderRect(renderer, &r) {
			return sdlError("draw rect")
		}
	}
	return nil
}

func renderBool(ok bool, op string) error {
	if !ok {
		return sdlError(op)
	}
	return nil
}

func sdlError(op string) error {
	if err := sdl.GetError(); err != "" {
		return fmt.Errorf("SDL %s failed: %s", op, err)
	}
	return fmt.Errorf("SDL %s failed", op)
}
