package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"strconv"
	"strings"
)

// A missing capability block means the original Images API defaults. New fields
// are opt-in and never inferred from a model's marketing name or model list.
type drawCapabilities struct {
	Compression bool     `json:"compression,omitempty"`
	Complexity  bool     `json:"complexity,omitempty"`
	Background  bool     `json:"background,omitempty"`
	Mode        string   `json:"mode,omitempty"`
	MaxRefs     int      `json:"maxRefs,omitempty"`
	Sizes       []string `json:"sizes,omitempty"`
	Qualities   []string `json:"qualities,omitempty"`
	Formats     []string `json:"formats,omitempty"`
	Mask        bool     `json:"mask,omitempty"`
}
type drawOptions struct {
	Compression *int   `json:"compression,omitempty"`
	Complexity  string `json:"complexity,omitempty"`
	Background  string `json:"background,omitempty"`
	Quality     string `json:"quality,omitempty"`
	Format      string `json:"format,omitempty"`
	Masked      bool   `json:"masked,omitempty"`
}

// Keep square first. Explicit per-provider lists still override these choices.
var defaultSizes = []string{"auto", "1024x1024", "1536x1024", "1024x1536"}

func validSize(s string) bool {
	if s == "auto" {
		return true
	}
	a, b, ok := strings.Cut(s, "x")
	if !ok {
		return false
	}
	w, _ := strconv.Atoi(a)
	h, _ := strconv.Atoi(b)
	return w >= 256 && h >= 256 && w <= 4096 && h <= 4096 && w%8 == 0 && h%8 == 0 && strconv.Itoa(w) == a && strconv.Itoa(h) == b
}
func sunburstSize(s string) bool {
	if s == "auto" {
		return true
	}
	if !validSize(s) {
		return false
	}
	a, b, _ := strings.Cut(s, "x")
	w, _ := strconv.Atoi(a)
	h, _ := strconv.Atoi(b)
	return w%16 == 0 && h%16 == 0 && w <= 3840 && h <= 3840 && w <= 3*h && h <= 3*w && w*h >= 655360 && w*h <= 8294400
}
func isSunburst(model string) bool {
	return model == "gpt-image-2.6-sunburst" || model == "gpt-image-2.6-flare"
}
func (c aiSettings) acceptsDrawing(size string, n int, o drawOptions) bool {
	if isSunburst(c.Drawing) && (!sunburstSize(size) || o.Quality == "hd" || o.Quality == "standard") {
		return false
	}
	return c.Capabilities.accepts(size, n, o)
}
func validList(v, allowed []string) bool {
	if len(v) > len(allowed) {
		return false
	}
	for _, s := range v {
		if !slices.Contains(allowed, s) {
			return false
		}
	}
	return true
}
func (c drawCapabilities) valid() bool {
	if !slices.Contains([]string{"", "generate", "edit", "both"}, c.Mode) || c.MaxRefs < 0 || c.MaxRefs > 4 || len(c.Sizes) > 24 || c.Mask && c.Mode == "generate" {
		return false
	}
	for _, s := range c.Sizes {
		if !validSize(s) {
			return false
		}
	}
	return validList(c.Qualities, []string{"low", "medium", "high", "xhigh", "max", "auto", "standard", "hd"}) && validList(c.Formats, []string{"jpeg", "webp", "png"})
}
func (c drawCapabilities) accepts(size string, n int, o drawOptions) bool {
	sizes := c.Sizes
	if len(sizes) == 0 {
		sizes = defaultSizes
	}
	max := c.MaxRefs
	if max == 0 {
		max = 4
	}
	if o.Compression != nil && (!c.Compression || o.Format != "jpeg" && o.Format != "webp" || *o.Compression < 0 || *o.Compression > 100) {
		return false
	}
	if o.Complexity != "" && (!c.Complexity || !slices.Contains([]string{"low", "medium", "high"}, o.Complexity)) {
		return false
	}
	if o.Background != "" && (!c.Background || !slices.Contains([]string{"transparent", "auto", "opaque"}, o.Background)) {
		return false
	}
	if o.Background == "transparent" && o.Format != "png" && o.Format != "webp" {
		return false
	}
	return c.valid() && n <= max && !(n == 0 && c.Mode == "edit" || n > 0 && c.Mode == "generate") && slices.Contains(sizes, size) && (o.Quality == "" || slices.Contains(c.Qualities, o.Quality)) && (o.Format == "" || slices.Contains(c.Formats, o.Format)) && (!o.Masked || n == 1 && c.Mask)
}

// Re-encode only the alpha selection, dropping all colors and metadata.
func cleanMask(src string, ref []byte) ([]byte, error) {
	bad := errors.New("蒙版需匹配参考图且包含透明重绘区域")
	raw, e := base64.StdEncoding.DecodeString(src)
	if e != nil || len(raw) > 2<<20 {
		return nil, bad
	}
	a, e := jpeg.DecodeConfig(bytes.NewReader(ref))
	if e != nil || a.Width > 1280 || a.Height > 1280 {
		return nil, bad
	}
	b, e := png.DecodeConfig(bytes.NewReader(raw))
	if e != nil || b.Width != a.Width || b.Height != a.Height {
		return nil, bad
	}
	img, e := png.Decode(bytes.NewReader(raw))
	if e != nil {
		return nil, bad
	}
	mask := image.NewNRGBA(img.Bounds())
	marked := false
	for y := 0; y < a.Height; y++ {
		for x := 0; x < a.Width; x++ {
			_, _, _, alpha := img.At(x, y).RGBA()
			if alpha < 32768 {
				marked = true
			} else {
				mask.SetNRGBA(x, y, color.NRGBA{A: 255})
			}
		}
	}
	if !marked {
		return nil, bad
	}
	var buf bytes.Buffer
	e = png.Encode(&buf, mask)
	return buf.Bytes(), e
}
