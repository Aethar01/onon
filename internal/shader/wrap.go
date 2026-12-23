package shader

import (
	"encoding/binary"
	"math"
)

// preamble is what a theme's shader is given, as Shadertoy gives its own:
// the backdrop as iChannel0, the box's size as iResolution and the time as
// iTime, and iBackdrop to read what is behind any point, past the box too.
// The names starting onon_ are the wrapper's own.
const preamble = `#version 450
layout(location = 0) in vec4 onon_color;
layout(location = 1) in vec2 onon_uv;
layout(location = 0) out vec4 onon_out;
layout(set = 2, binding = 0) uniform sampler2D iChannel0;
layout(set = 3, binding = 0, std140) uniform onon_uniforms {
	vec3 iResolution;
	float iTime;
	vec4 iRadius;
	float iScale;
	float iAlt;
	// Where the box lies in iChannel0, in pixels from its bottom left,
	// and iChannel0's size: the box's own, unless the shader calls
	// iBackdrop, which is given what lies round the box too.
	vec4 onon_backdrop;
};
` + backdrop + `
// iShape is how far coord is from the edge of the element's shape, in
// pixels: negative inside it.
float iShape(vec2 coord) {
	vec2 half_size = iResolution.xy * 0.5;
	vec2 p = coord - half_size;
	float r = p.x < 0.0 ? (p.y > 0.0 ? iRadius.x : iRadius.w) : (p.y > 0.0 ? iRadius.y : iRadius.z);
	vec2 d = abs(p) - half_size + r;
	return min(max(d.x, d.y), 0.0) + length(max(d, 0.0)) - r;
}
#line 1
`

// backdrop is what every shader reads what is behind it with.
const backdrop = `
// iBackdrop is what is behind coord, in pixels from the bottom left of
// the box, which may lie beyond the box by up to BackdropReach logical
// pixels, as far as the window goes; further out it is what is at the edge.
vec4 iBackdrop(vec2 coord) {
	return texture(iChannel0, (coord + onon_backdrop.xy) / onon_backdrop.zw);
}
`

// joinedPreamble is what a shader is given for a joined shape, lines of
// selected text: the same, but drawn a line at a time, iResolution and
// coordinates being the whole shape's, and iShape measuring from its edges
// and rounded corners near the line.
const joinedPreamble = `#version 450
layout(location = 0) in vec4 onon_color;
layout(location = 1) in vec2 onon_uv;
layout(location = 0) out vec4 onon_out;
layout(set = 2, binding = 0) uniform sampler2D iChannel0;
layout(set = 3, binding = 0, std140) uniform onon_uniforms {
	vec3 iResolution;
	float iTime;
	vec4 iRadius;
	float iScale;
	float iAlt;
	vec4 onon_backdrop;
	vec4 onon_piece; // the line's place in the shape
	vec4 onon_near;  // how many edges and arcs there are, and how far they reach
	vec4 onon_edges[32]; // from one end to the other, the shape on the right
	vec4 onon_arcs[32];  // the middle, the radius, and which quarter of the circle
};
` + backdrop + `
float iShape(vec2 coord) {
	float near = onon_near.z;
	float d = -near;
	for (int i = 0; i < int(onon_near.x); i++) {
		vec2 from = onon_edges[i].xy, along = onon_edges[i].zw - from, p = coord - from;
		float dist = length(p - along * clamp(dot(p, along) / dot(along, along), 0.0, 1.0));
		if (dist < near) {
			near = dist;
			d = along.x * p.y - along.y * p.x > 0.0 ? dist : -dist;
		}
	}
	for (int i = 0; i < int(onon_near.y); i++) {
		vec4 arc = onon_arcs[i];
		vec2 p = coord - arc.xy;
		// A quarter, and 4 more where the shape is outside the arc.
		int kind = int(arc.w);
		vec2 quarter = vec2((kind & 1) != 0 ? 1.0 : -1.0, (kind & 2) != 0 ? 1.0 : -1.0);
		if (min(p.x * quarter.x, p.y * quarter.y) < 0.0) {
			continue;
		}
		float past = length(p) - arc.z;
		if (abs(past) < near) {
			near = abs(past);
			d = (kind & 4) != 0 ? -past : past;
		}
	}
	return d;
}
#line 1
`

const joinedEpilogue = `
void main() {
	vec2 coord = onon_piece.xy + vec2(onon_uv.x, 1.0 - onon_uv.y) * onon_piece.zw;
	vec4 color = vec4(0.0);
	mainImage(color, coord);
	onon_out = vec4(color.rgb, clamp(color.a, 0.0, 1.0) * clamp(0.5 - iShape(coord), 0.0, 1.0) * onon_color.a);
}
`

// WrapJoined is Wrap for a joined shape.
func WrapJoined(source string) string {
	return joinedPreamble + source + joinedEpilogue
}

// epilogue runs the theme's mainImage for a pixel and cuts what it gives
// to the element's shape, at the element's opacity.
const epilogue = `
void main() {
	vec2 coord = vec2(onon_uv.x, 1.0 - onon_uv.y) * iResolution.xy;
	vec4 color = vec4(0.0);
	mainImage(color, coord);
	onon_out = vec4(color.rgb, clamp(color.a, 0.0, 1.0) * clamp(0.5 - iShape(coord), 0.0, 1.0) * onon_color.a);
}
`

// Wrap is a whole fragment shader round source, a theme's shader: a
// mainImage(out vec4 color, in vec2 coord) as Shadertoy's, coord in
// pixels from the bottom left of the element's box.
func Wrap(source string) string {
	return preamble + source + epilogue
}

// Uniforms are what a shader is told of the element it draws.
type Uniforms struct {
	Width, Height float32    // the box, in pixels
	Time          float32    // seconds since onon started
	Radius        [4]float32 // corner radii in pixels, clockwise from the top left
	Scale         float32    // pixels to the logical pixel
	Alt           bool       // whether alternate-color mode is on
	// Backdrop is where the box lies in iChannel0, in pixels from its
	// bottom left, and iChannel0's width and height.
	Backdrop [4]float32
}

// UniformSize is the size of the block Bytes packs.
const UniformSize = 64

// BackdropReach is how far past its box, in logical pixels, a shader
// that calls iBackdrop can read what is behind it.
const BackdropReach = 32

// Bytes packs u as the preamble's uniform block lays it out.
func (u Uniforms) Bytes() [UniformSize]byte {
	alt := float32(0)
	if u.Alt {
		alt = 1
	}
	var b [UniformSize]byte
	for i, v := range [...]float32{
		u.Width, u.Height, 1, u.Time,
		u.Radius[0], u.Radius[1], u.Radius[2], u.Radius[3],
		u.Scale, alt, 0, 0,
		u.Backdrop[0], u.Backdrop[1], u.Backdrop[2], u.Backdrop[3],
	} {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

// MaxJoined is the most edges, and arcs, a line of a joined shape is told
// of, and JoinedReach how far from it they are told of, in logical pixels.
const (
	MaxJoined   = 32
	JoinedReach = 24
)

// JoinedUniforms are what a shader is told for a line of a joined shape, in
// pixels from the bottom left of the shape. Width and Height are the whole
// shape's.
type JoinedUniforms struct {
	Uniforms
	Piece       [4]float32 // the line's place and size
	Reach       float32
	Edges, Arcs [][4]float32
}

// Arc is a corner at x, y rounded by r, for JoinedUniforms: dx and dy, each
// 1 or -1, point to the middle of the arc, and the shape is on the far side
// of the arc from there where it steps in.
func Arc(x, y, dx, dy, r float32, in bool) [4]float32 {
	var kind float32
	if dx < 0 {
		kind++
	}
	if dy < 0 {
		kind += 2
	}
	if in {
		kind += 4
	}
	return [4]float32{x + dx*r, y + dy*r, r, kind}
}

const joinedUniformSize = UniformSize + 32 + 2*16*MaxJoined

// Bytes packs u as the joined preamble's uniform block lays it out.
func (u *JoinedUniforms) Bytes() [joinedUniformSize]byte {
	var b [joinedUniformSize]byte
	base := u.Uniforms.Bytes()
	copy(b[:], base[:])
	put := func(at int, v [4]float32) {
		for i, f := range v {
			binary.LittleEndian.PutUint32(b[at+4*i:], math.Float32bits(f))
		}
	}
	put(UniformSize, u.Piece)
	put(UniformSize+16, [4]float32{float32(len(u.Edges)), float32(len(u.Arcs)), u.Reach})
	for i, e := range u.Edges {
		put(UniformSize+32+16*i, e)
	}
	for i, a := range u.Arcs {
		put(UniformSize+32+16*(MaxJoined+i), a)
	}
	return b
}
