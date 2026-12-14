// SPDX-License-Identifier: Apache-2.0
package depthmap

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// The stops of Google's recipe, each half an edge of the cube on from the
// one before.
func TestTheCurveGoesThroughEveryStop(t *testing.T) {
	for _, s := range []struct {
		name    string
		r, g, b uint8
		meters  float64
	}{
		{"black", 0, 0, 0, 0}, {"dark red", 128, 0, 0, 0.38}, {"red", 255, 0, 0, 0.80}, {"orange", 255, 128, 0, 1.28},
		{"yellow", 255, 255, 0, 1.83}, {"yellow-green", 128, 255, 0, 2.47}, {"green", 0, 255, 0, 3.23},
		{"aquamarine", 0, 255, 128, 4.14}, {"cyan", 0, 255, 255, 5.28}, {"sky blue", 0, 128, 255, 6.73},
		{"blue", 0, 0, 255, 8.71}, {"violet", 128, 0, 255, 11.6}, {"magenta", 255, 0, 255, 16.5}, {"pink", 255, 128, 255, 27.4},
	} {
		d, off := At(s.r, s.g, s.b)
		if math.Abs(d-s.meters) > 0.012*s.meters+0.005 || off != 0 {
			t.Errorf("%s: %.3f m, off by %.0f; the recipe says %.2f", s.name, d, off, s.meters)
		}
	}
	if d, _ := At(255, 206, 255); math.Abs(d-50) > 1 {
		t.Errorf("pale pink: %.1f m", d)
	}
	if d, _ := At(255, 255, 255); !math.IsInf(d, 1) {
		t.Errorf("white: %v", d)
	}
}

func TestRead(t *testing.T) {
	img := image.NewRGBA(image.Rect(3, 5, 7, 7))
	for y := 5; y < 7; y++ {
		for x := 3; x < 7; x++ {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 5 {
				c = color.RGBA{255, 255, 255, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	img.SetRGBA(3, 5, color.RGBA{120, 120, 120, 255})
	m := Read(img)
	if m.W != 4 || m.H != 2 || m.Off != 1.0/8 || m.Meters[3] != Max {
		t.Fatalf("%+v", m)
	}
	if g := m.Grid(1, 2); math.Abs(g[0][0]-0.80) > 0.01 || g[0][1] != Max {
		t.Errorf("grid %v", g)
	}
	if v := m.Millimeters().Gray16At(3, 1).Y; v != 65535 {
		t.Errorf("white is %d mm", v)
	}
	if v := m.Millimeters().Gray16At(1, 1).Y; v < 795 || v > 805 {
		t.Errorf("red is %d mm", v)
	}
	g := m.Grey(0.8, Max)
	if g.GrayAt(1, 1).Y < 254 || g.GrayAt(3, 1).Y != 0 {
		t.Errorf("grey %v", g.Pix)
	}
}
