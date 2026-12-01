// SPDX-License-Identifier: Apache-2.0
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSpreadTakesTheFirstAndTheLastFrame(t *testing.T) {
	// every is count frames at rate a second, from start.
	every := func(count int, rate, start float64) []float64 {
		out := make([]float64, count)
		for i := range out {
			out[i] = start + float64(i)/rate
		}
		return out
	}
	for _, c := range []struct {
		name  string
		times []float64
		n     int
		want  []int
	}{
		{"240 at 24", every(240, 24, 0), 9, []int{0, 30, 60, 90, 120, 149, 179, 209, 239}},
		{"started late", every(240, 24, 1.5), 9, []int{0, 30, 60, 90, 120, 149, 179, 209, 239}},
		{"10 at 30", every(10, 30, 0), 4, []int{0, 3, 6, 9}},
		{"as many as asked", every(9, 30, 0), 9, []int{0, 1, 2, 3, 4, 5, 6, 7, 8}},
		{"fewer than asked", every(3, 30, 0), 9, []int{0, 1, 2}},
		{"one frame", every(1, 30, 0), 4, []int{0}},
		{"one asked", every(50, 30, 0), 1, []int{0}},
		// 60 a second for the first second, then 10: even times, not every
		// so many frames, which would give 0, 17, 34, 52, 69.
		{"a varying rate", append(every(60, 60, 0), every(10, 10, 1)...), 5, []int{0, 29, 57, 64, 69}},
		// Frames bunched at the end still give a frame each, in order.
		{"bunched", []float64{0, 9.996, 9.997, 9.998, 9.999, 10}, 4, []int{0, 1, 2, 5}},
	} {
		if got := spread(c.times, c.n); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// numberedClip is a clip whose every frame shows its own number in binary:
// eight upright stripes, the lowest bit on the left, white for a one. A
// still of it says which frame it is, so a frame off by one is seen.
func numberedClip(t *testing.T, rate, secs string, extra ...string) string {
	t.Helper()
	return numbered(t, "mp4", "", rate, secs, extra...)
}

// numbered is numberedClip in container, with more filters after the
// numbers.
func numbered(t *testing.T, container, filters, rate, secs string, extra ...string) string {
	t.Helper()
	args := []string{
		"-f", "lavfi", "-i", "color=c=black:s=640x360:r=" + rate + ":d=" + secs,
		"-vf", "format=yuv420p,geq=lum='if(bitand(N,pow(2,floor(X/80))),235,16)':cb=128:cr=128" + filters,
		// B-frames: the packets come in another order than the frames show.
		"-c:v", "libx264", "-preset", "veryfast", "-bf", "3", "-pix_fmt", "yuv420p",
	}
	return filepath.Join(makeClip(t, append(append(args, extra...), "-f", container)...), In)
}

// frameNumber reads the number a still of numberedClip shows.
func frameNumber(t *testing.T, path string) int {
	t.Helper()
	pic := readPNG(t, path)
	b := pic.Bounds()
	n := 0
	for bit := range 8 {
		r, g, bl, _ := pic.At(b.Min.X+b.Dx()*(2*bit+1)/16, b.Min.Y+b.Dy()/2).RGBA()
		if (r+g+bl)/3>>8 > 128 {
			n |= 1 << bit
		}
	}
	return n
}

func TestTheFramesOfAClip(t *testing.T) {
	c := videoConverter(t)
	ctx := context.Background()
	for _, k := range []struct {
		name   string
		clip   string
		n      int
		frames []int // the frames' numbers, at 24 a second
	}{
		// Nine of 240: the first, the last, and evenly between.
		{"10 s at 9", numberedClip(t, "24", "10"), 9, []int{0, 30, 60, 90, 120, 149, 179, 209, 239}},
		// A clip whose stream does not start at nought counts from its first
		// frame.
		{"started late", numberedClip(t, "24", "2", "-output_ts_offset", "1.5"), 4, []int{0, 16, 31, 47}},
		// Fewer frames than asked: each of them.
		{"three frames", numberedClip(t, "24", "0.125"), 9, []int{0, 1, 2}},
		{"one frame", numberedClip(t, "24", "0.04"), 4, []int{0}},
		// Another container, read with its own demuxer.
		{"matroska", numbered(t, "matroska", "", "24", "2"), 4, []int{0, 16, 31, 47}},
	} {
		t.Run(k.name, func(t *testing.T) {
			stills, err := c.Frames(ctx, k.clip, t.TempDir(), k.n, 320)
			if err != nil {
				t.Fatal(err)
			}
			if len(stills) != len(k.frames) {
				t.Fatalf("%d stills, want %d", len(stills), len(k.frames))
			}
			for i, s := range stills {
				if got := frameNumber(t, s.Path); got != k.frames[i] {
					t.Errorf("still %d is frame %d, want %d", i+1, got, k.frames[i])
				}
				if want := float64(k.frames[i]) / 24; math.Abs(s.At-want) > 0.0005 {
					t.Errorf("still %d is at %.4f s, want %.4f", i+1, s.At, want)
				}
				if b := readPNG(t, s.Path).Bounds(); b.Dx() != 320 || b.Dy() != 180 {
					t.Errorf("still %d is %v, want 320×180", i+1, b)
				}
			}
		})
	}
}

// A clip whose frame rate changes, 60 a second for a second and then 10,
// as a phone's may: the frames are at even times, not every so many frames.
func TestAVaryingClipsFramesAreAtEvenTimes(t *testing.T) {
	c := videoConverter(t)
	clip := numbered(t, "mp4", ",select='lt(n,60)+not(mod(n-60,6))'", "60", "2", "-fps_mode", "vfr")
	stills, err := c.Frames(context.Background(), clip, t.TempDir(), 5, 192)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		frame int
		at    float64
	}{{0, 0}, {29, 29.0 / 60}, {57, 0.95}, {84, 1.4}, {114, 1.9}}
	if len(stills) != len(want) {
		t.Fatalf("%d stills", len(stills))
	}
	for i, s := range stills {
		if got := frameNumber(t, s.Path); got != want[i].frame || math.Abs(s.At-want[i].at) > 0.002 {
			t.Errorf("still %d is frame %d at %.4f s, want %d at %.4f", i+1, got, s.At, want[i].frame, want[i].at)
		}
	}
}

func TestAnHDRClipsFramesComeToSDR(t *testing.T) {
	c := videoConverter(t)
	dir := t.TempDir()
	cmd := exec.Command("ffmpeg", "-hide_banner", "-v", "error", "-nostdin",
		"-f", "lavfi", "-i", "testsrc2=s=640x360:r=30:d=1",
		"-vf", "setparams=color_primaries=bt2020:color_trc=arib-std-b67:colorspace=bt2020nc,format=yuv420p10le",
		"-c:v", "libx264", "-preset", "ultrafast",
		"-f", "mp4", "-y", filepath.Join(dir, In))
	if b, err := cmd.CombinedOutput(); err != nil {
		if os.Getenv("FRAMY_MEDIA_TESTS") != "" {
			t.Fatalf("a 10-bit clip: %v: %s", err, b)
		}
		t.Skipf("this ffmpeg makes no 10-bit H.264: %s", b)
	}
	stills, err := c.Frames(context.Background(), filepath.Join(dir, In), t.TempDir(), 4, 192)
	if err != nil || len(stills) != 4 {
		t.Fatalf("%d stills, %v", len(stills), err)
	}
	if b := readPNG(t, stills[3].Path).Bounds(); b.Dx() != 192 || b.Dy() != 108 {
		t.Errorf("a still of %v", b)
	}
}

// A subprocess that runs out of time says so: asking again may go
// through, where a file that cannot be read never will.
func TestASheetsTimeoutIsNoUnreadableFile(t *testing.T) {
	c := videoConverter(t)
	slow := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	stuck := &Converter{FFmpeg: slow, FFprobe: c.FFprobe, Timeout: 500 * time.Millisecond, VideoTimeout: 500 * time.Millisecond}
	ctx := context.Background()
	_, err := stuck.Frames(ctx, numberedClip(t, "24", "1"), t.TempDir(), 4, 192)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUnreadableVideo) {
		t.Errorf("frames: %v", err)
	}
	_, _, err = stuck.Fit(ctx, filepath.Join("testdata", "iphone.heic"), filepath.Join(t.TempDir(), "cell.png"), 192)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUnreadable) {
		t.Errorf("fit: %v", err)
	}
}

// What ffprobe prints of a clip's frames is bounded.
func TestFrameTimesAreBounded(t *testing.T) {
	c := videoConverter(t)
	defer func(n int64) { maxFrameTimes = n }(maxFrameTimes)
	maxFrameTimes = 512
	_, err := c.Frames(context.Background(), numberedClip(t, "24", "2"), t.TempDir(), 4, 192)
	if !errors.Is(err, ErrUnreadableVideo) || !strings.Contains(err.Error(), "printed more") {
		t.Errorf("%v", err)
	}
}

func TestATallClipsFramesStandUp(t *testing.T) {
	c := videoConverter(t)
	// Landscape frames a phone held upright turns by its display matrix.
	src := h264(t, "320x180", "1")
	clip := filepath.Join(makeClip(t, "-display_rotation", "90", "-i", filepath.Join(src, In), "-c", "copy", "-f", "mp4"), In)
	stills, err := c.Frames(context.Background(), clip, t.TempDir(), 4, 192)
	if err != nil {
		t.Fatal(err)
	}
	if b := readPNG(t, stills[0].Path).Bounds(); b.Dx() != 108 || b.Dy() != 192 {
		t.Errorf("a frame is %v, want 108×192", b)
	}
}

func TestFramesRefuseWhatIsNoClip(t *testing.T) {
	c := videoConverter(t)
	dir := t.TempDir()
	in := filepath.Join(dir, In)
	if err := os.WriteFile(in, pngOf(t, 32, 32, func(x, y int) color.NRGBA { return color.NRGBA{A: 255} }), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Frames(context.Background(), in, dir, 9, 320); !errors.Is(err, ErrUnsupportedVideo) {
		t.Errorf("a picture: %v", err)
	}
}

// fitFile writes data and fits it into side.
func fitFile(t *testing.T, c *Converter, data []byte, side int) (image.Image, error) {
	t.Helper()
	dir := t.TempDir()
	in, out := filepath.Join(dir, In), filepath.Join(dir, "cell.png")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		t.Fatal(err)
	}
	w, h, err := c.Fit(context.Background(), in, out, side)
	if err != nil {
		return nil, err
	}
	pic := readPNG(t, out)
	if b := pic.Bounds(); b.Dx() != w || b.Dy() != h {
		t.Fatalf("Fit says %d×%d, the picture is %v", w, h, b)
	}
	return pic, nil
}

func TestAPictureFitsItsCell(t *testing.T) {
	c := converter(t)
	red := func(x, y int) color.NRGBA { return color.NRGBA{R: 200, A: 255} }
	for _, k := range []struct {
		name       string
		w, h, side int
		wantW      int
		wantH      int
	}{
		{"wide, smaller", 1200, 600, 320, 320, 160},
		{"tall, larger", 100, 200, 320, 160, 320},
		{"square", 300, 300, 192, 192, 192},
		{"a strip", 2000, 20, 192, 192, 2},
	} {
		pic, err := fitFile(t, c, pngOf(t, k.w, k.h, red), k.side)
		if err != nil {
			t.Fatalf("%s: %v", k.name, err)
		}
		if b := pic.Bounds(); b.Dx() != k.wantW || b.Dy() != k.wantH {
			t.Errorf("%s: %v, want %d×%d", k.name, b, k.wantW, k.wantH)
		}
	}

	// The alpha stays for the sheet to lay on its grey.
	pic, err := fitFile(t, c, pngOf(t, 64, 64, func(x, y int) color.NRGBA {
		if x < 32 {
			return color.NRGBA{}
		}
		return color.NRGBA{B: 255, A: 255}
	}), 128)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := pic.At(10, 64).RGBA(); a != 0 {
		t.Errorf("the transparent half has alpha %d", a>>8)
	}

	// A GIF gives its first frame.
	if pic, err := fitFile(t, c, gifOf(t, 40, 20), 192); err != nil || pic.Bounds().Dx() != 192 || pic.Bounds().Dy() != 96 {
		t.Errorf("a GIF: %v, %v", pic, err)
	}

	if _, err := fitFile(t, c, []byte("not a picture at all"), 192); !errors.Is(err, ErrUnsupported) {
		t.Errorf("text: %v", err)
	}
}

// cellPNG writes a PNG of one colour as a cell of a sheet.
func cellPNG(t *testing.T, dir string, w, h int, col color.NRGBA) string {
	t.Helper()
	path := filepath.Join(dir, fmt.Sprintf("cell-%d.png", len(must(os.ReadDir(dir)))))
	if err := os.WriteFile(path, pngOf(t, w, h, func(x, y int) color.NRGBA { return col }), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func readJPEG(t *testing.T, path string) image.Image {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pic, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return pic
}

// The sheet's cells keep their shape: four pictures of one shape fill their
// boxes, a picture of another shape sits in the middle of a box on the grey,
// and each is numbered in its own top left corner.
func TestASheetLaysOutItsCells(t *testing.T) {
	dir := t.TempDir()
	red, blue := color.NRGBA{R: 220, G: 30, B: 30, A: 255}, color.NRGBA{R: 30, G: 30, B: 220, A: 255}
	for _, k := range []struct {
		side         int
		boxW, boxH   int
		gap          int
		sheetW, shtH int
	}{
		{192, 192, 108, 3, 387, 219},
		{320, 320, 180, 5, 645, 365},
		{512, 512, 288, 8, 1032, 584},
	} {
		t.Run(strconv.Itoa(k.side), func(t *testing.T) {
			sub := t.TempDir()
			var cells []Cell
			for range 4 {
				cells = append(cells, Cell{Path: cellPNG(t, sub, k.boxW, k.boxH, red)})
			}
			out := filepath.Join(dir, strconv.Itoa(k.side)+".jpg")
			l, err := Sheet(cells, k.side, out)
			if err != nil {
				t.Fatal(err)
			}
			if l.Cols != 2 || l.Rows != 2 || l.Gap != k.gap || l.Width != k.sheetW || l.Height != k.shtH {
				t.Errorf("layout %+v", l)
			}
			pic := readJPEG(t, out)
			if b := pic.Bounds(); b.Dx() != k.sheetW || b.Dy() != k.shtH {
				t.Fatalf("the JPEG is %v", b)
			}
			// The middle of the last cell is its picture; the gap is grey.
			if c := pic.At(k.sheetW-k.boxW/2, k.shtH-k.boxH/2); !near(c, "dc1e1e") {
				t.Errorf("the last cell is %s", hex(c))
			}
			if c := pic.At(k.boxW+k.gap/2, k.boxH/2); !near(c, "808080") {
				t.Errorf("the gap is %s", hex(c))
			}
			// The badge's white is in the corner of every cell.
			for i := range 4 {
				x, y := i%2*(k.boxW+k.gap)+3, i/2*(k.boxH+k.gap)+3
				// JPEG's halved colour tints the white beside the red a little.
				if r, g, b, _ := pic.At(x, y).RGBA(); min(r, g, b)>>8 < 230 {
					t.Errorf("the corner of cell %d is %s", i+1, hex(pic.At(x, y)))
				}
			}
		})
	}

	// A tall picture among wide ones: every box is as wide as the widest
	// and as high as the highest, and the tall one stands in the middle of
	// its box with grey beside it.
	sub := t.TempDir()
	cells := []Cell{
		{Path: cellPNG(t, sub, 320, 180, red)},
		{Path: cellPNG(t, sub, 180, 320, blue)},
		{Note: "SVG", Width: 100, Height: 50},
	}
	out := filepath.Join(dir, "mixed.jpg")
	l, err := Sheet(cells, 320, out)
	if err != nil {
		t.Fatal(err)
	}
	if l.BoxW != 320 || l.BoxH != 320 || l.Width != 645 || l.Height != 645 {
		t.Fatalf("layout %+v", l)
	}
	pic := readJPEG(t, out)
	x0 := 320 + 5
	if c := pic.At(x0+10, 160); !near(c, "808080") {
		t.Errorf("beside the tall picture: %s", hex(c))
	}
	if c := pic.At(x0+160, 300); !near(c, "1e1edc") {
		t.Errorf("the tall picture: %s", hex(c))
	}
	// The wide one sits in the middle of its square box.
	if c := pic.At(160, 10); !near(c, "808080") {
		t.Errorf("above the wide picture: %s", hex(c))
	}
	// A picture ffmpeg does not draw is a dark blank of its shape.
	if c := pic.At(300, 325+81); !near(c, "4d4d4d") {
		t.Errorf("the blank: %s", hex(c))
	}
}

// 36 cells of the densest sheet stay well under the pixel cap.
func TestTheLargestSheet(t *testing.T) {
	l := LayOut(MaxSheetCells, 512, 512, 512)
	if l.Cols != 6 || l.Rows != 6 || l.Width != 3112 || l.Height != 3112 {
		t.Fatalf("layout %+v", l)
	}
	if px := int64(l.Width) * int64(l.Height); px > DefaultMaxPixels/6 {
		t.Errorf("%d pixels", px)
	}
	dir := t.TempDir()
	cells := make([]Cell, MaxSheetCells)
	for i := range cells {
		cells[i] = Cell{Path: cellPNG(t, dir, 512, 512, color.NRGBA{G: uint8(i * 7), A: 255})}
	}
	out := filepath.Join(t.TempDir(), "sheet.jpg")
	if _, err := Sheet(cells, 512, out); err != nil {
		t.Fatal(err)
	}
	if b := readJPEG(t, out).Bounds(); b.Dx() != 3112 || b.Dy() != 3112 {
		t.Errorf("the sheet is %v", b)
	}
	if _, err := Sheet(append(cells, cells[0]), 512, filepath.Join(t.TempDir(), "more.jpg")); err == nil {
		t.Error("a sheet of 37 cells was made")
	}
	// A cell larger than the sheet's side was not made by Frames or Fit.
	big := Cell{Path: cellPNG(t, dir, 600, 300, color.NRGBA{A: 255})}
	if _, err := Sheet([]Cell{big}, 512, filepath.Join(t.TempDir(), "big.jpg")); err == nil {
		t.Error("a cell over the side was laid out")
	}
}

// The numbers are drawn, not left to ffmpeg: a badge has the white of its
// square and the figure's colour inside it.
func TestABadgeHasItsFigure(t *testing.T) {
	pic := badgeOf(36, 64)
	var white, dark int
	b := pic.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := pic.At(x, y).RGBA()
			switch {
			case r>>8 > 240 && g>>8 > 240 && bl>>8 > 240:
				white++
			case r>>8 < 40 && g>>8 < 120:
				dark++
			}
		}
	}
	if white < 64*64/3 || dark < 64*64/20 {
		t.Errorf("the badge has %d white and %d dark pixels", white, dark)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, pic); err != nil {
		t.Fatal(err)
	}
}
