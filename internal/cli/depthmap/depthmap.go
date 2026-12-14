// SPDX-License-Identifier: Apache-2.0

// Package depthmap reads a rainbow depth map back into meters.
//
// Google's recipe for a metric depth map (its image generation page, 14
// December 2026; internal/providers/gemini/recipes.go) names sixteen colours
// with their distances: black at 0 m, dark red 0.38, red 0.80 and so on to
// white at infinity. The colours walk the edges of the RGB cube, black, red,
// yellow, green, cyan, blue, magenta, white, half an edge a stop, and the
// distances are those of one curve: with u the part of the walk done,
// d = 10 * ((1 - u)^-0.5 - 1) meters. The package's test holds the curve to
// every stop of the recipe.
package depthmap

import (
	"image"
	"image/color"
	"math"
	"slices"
)

// corners is the walk along the cube, from 0 m to infinity.
var corners = [8][3]float64{
	{0, 0, 0}, {255, 0, 0}, {255, 255, 0}, {0, 255, 0}, {0, 255, 255}, {0, 0, 255}, {255, 0, 255}, {255, 255, 255},
}

// Max is the farthest distance a Map holds, in meters: what a 16-bit
// picture in millimeters can. Anything farther, infinity too, is Max.
const Max = 65.535

// offColour is how far, in RGB, a pixel may be from the walk and still
// count as a depth: a JPEG's noise is within it.
const offColour = 48

// Map is the distances of a picture.
type Map struct {
	W, H int
	// Meters has a distance for each pixel, row by row, Max at most.
	Meters []float64
	// Off is the share of pixels whose colour is not one of a depth map.
	Off float64
}

// At is the distance a colour says, and how far the colour is from the
// nearest one of the rainbow.
func At(r, g, b uint8) (meters, off float64) {
	p := [3]float64{float64(r), float64(g), float64(b)}
	best, pos := math.Inf(1), 0.0
	for i := range len(corners) - 1 {
		a, z := corners[i], corners[i+1]
		// One channel changes along an edge, so the nearest point is that
		// channel's own value.
		t, miss := 0.0, 0.0
		for c := range p {
			if a[c] == z[c] {
				miss += (p[c] - a[c]) * (p[c] - a[c])
				continue
			}
			t = (p[c] - a[c]) / (z[c] - a[c])
		}
		if miss < best {
			best, pos = miss, float64(i)+t
		}
	}
	u := pos / float64(len(corners)-1)
	if u >= 1 {
		return math.Inf(1), math.Sqrt(best)
	}
	return 10 * (1/math.Sqrt(1-u) - 1), math.Sqrt(best)
}

// Read reads a picture's distances.
func Read(img image.Image) Map {
	b := img.Bounds()
	m := Map{W: b.Dx(), H: b.Dy(), Meters: make([]float64, 0, b.Dx()*b.Dy())}
	off := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			d, miss := At(c.R, c.G, c.B)
			if miss > offColour {
				off++
			}
			m.Meters = append(m.Meters, min(d, Max))
		}
	}
	if len(m.Meters) > 0 {
		m.Off = float64(off) / float64(len(m.Meters))
	}
	return m
}

// Quantile is the distance a share q of the pixels are nearer than.
func Quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[int(math.Round(q*float64(len(sorted)-1)))]
}

// Sorted is the distances, nearest first.
func (m Map) Sorted() []float64 {
	s := slices.Clone(m.Meters)
	slices.Sort(s)
	return s
}

// Grid is the median distance of each cell of the picture cut into rows
// and cols.
func (m Map) Grid(rows, cols int) [][]float64 {
	out := make([][]float64, rows)
	for r := range out {
		out[r] = make([]float64, cols)
		for c := range out[r] {
			var cell []float64
			for y := r * m.H / rows; y < (r+1)*m.H/rows; y++ {
				cell = append(cell, m.Meters[y*m.W+c*m.W/cols:y*m.W+(c+1)*m.W/cols]...)
			}
			slices.Sort(cell)
			out[r][c] = Quantile(cell, 0.5)
		}
	}
	return out
}

// Millimeters is a 16-bit grey picture, a pixel's value its distance in
// millimeters, 65535 for that far and farther.
func (m Map) Millimeters() *image.Gray16 {
	out := image.NewGray16(image.Rect(0, 0, m.W, m.H))
	for i, d := range m.Meters {
		out.SetGray16(i%m.W, i/m.W, color.Gray16{Y: uint16(math.Round(d * 1000))})
	}
	return out
}

// Grey is the 8-bit map most tools take, near light and far dark: one over
// the distance, stretched between near and far.
func (m Map) Grey(near, far float64) *image.Gray {
	out := image.NewGray(image.Rect(0, 0, m.W, m.H))
	inv := func(d float64) float64 { return 1 / max(d, 0.01) }
	lo, hi := inv(far), inv(near)
	for i, d := range m.Meters {
		v := 0.0
		if hi > lo {
			v = min(max((inv(d)-lo)/(hi-lo), 0), 1)
		}
		out.Pix[i] = uint8(math.Round(v * 255))
	}
	return out
}
