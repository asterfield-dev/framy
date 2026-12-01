// SPDX-License-Identifier: Apache-2.0
package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/anim"
)

// Contact sheets (docs/agents.md, Sheets): one picture an agent looks at
// instead of many, a grid of a clip's frames or of pictures, each cell
// numbered in its corner. ffmpeg reads the files as everywhere else in this
// package: by the format their bytes name, from local files only, with an
// empty environment, a timeout, its threads and its pixels capped. It takes
// a clip's frames in one pass over the clip and fits each picture into its
// cell. Go lays the cells out, draws the numbers with internal/anim's faces
// (ffmpeg's drawtext would need fontconfig) and writes the JPEG.

const (
	// MaxSheetCells is the most cells a sheet holds. 36 cells of 512 px,
	// the densest, make a sheet of 3112 px a side: under 10 MP, far from
	// MaxPixels.
	MaxSheetCells = 36
	// sheetQuality is the sheet's JPEG quality: the numbers and the edges
	// of a frame stay clean, and a sheet of 36 large cells stays a few MB.
	sheetQuality = 85
	// sheetEps is how far before a frame's time the frame is looked for:
	// ffmpeg's times are the stream's own (-copyts), so only the rounding
	// of a double is in the way.
	sheetEps = 0.001
)

// The sheet's colours: a neutral grey between the cells and around a
// picture of another shape than its cell, a darker one for a cell ffmpeg
// does not draw, and the album preview's badge, a white square with the
// figure in framy's colour.
var (
	sheetGrey   = color.RGBA{0x80, 0x80, 0x80, 0xff}
	sheetBlank  = anim.Hex("#4D4D4D")
	sheetWhite  = anim.Hex("#FFFFFF")
	errNoFrames = fmt.Errorf("%w: ffmpeg took no frame of it", ErrUnreadableVideo)
)

// Still is the picture of one cell: a PNG fitted into the cell, and for a
// frame of a clip, when in the clip it was taken.
type Still struct {
	Path string
	// At is the frame's time in seconds from the clip's first frame.
	At float64
}

// Frames writes n frames of the clip at in as PNGs in dir, each fitted into
// side × side px, upright and in SDR: the first frame, the last, and the
// rest evenly between them by the frames' own order, so a clip whose frames
// come at uneven times still shows its whole length. A clip of fewer frames
// gives each of them. in is a clip framy keeps, refused as ProbeVideo
// refuses one.
func (c *Converter) Frames(ctx context.Context, in, dir string, n, side int) ([]Still, error) {
	if n < 1 || side < 1 {
		return nil, fmt.Errorf("media: %d frames of %d px", n, side)
	}
	k, err := c.readClip(ctx, in)
	if err != nil {
		return nil, err
	}
	times, err := c.frameTimes(ctx, k, in)
	if err != nil {
		return nil, err
	}
	picks := spread(times, n)
	vf := "select='" + selectFrames(times, picks) + "'," + into(side, "bicubic") + ",setsar=1"
	if k.hdr() {
		vf += "," + strings.Join(c.toSDR(ctx, k), ",")
	}
	vf += ",format=rgb24"
	args := []string{
		"-hide_banner", "-nostdin", "-v", "error", "-protocol_whitelist", "file",
		// The frames keep the times ffprobe read, which select looks for.
		"-copyts",
		"-max_pixels", strconv.FormatInt(c.maxPixels(), 10),
		"-threads", clipThreads, "-f", k.demuxer, "-i", "file:" + in, "-map", "0:" + strconv.Itoa(k.videoIndex),
		"-vf", vf, "-fps_mode", "passthrough", "-frames:v", strconv.Itoa(len(picks)),
		"-map_metadata", "-1", "-c:v", "png", "-start_number", "1",
		"-f", "image2", "-y", "file:" + filepath.Join(strings.ReplaceAll(dir, "%", "%%"), "frame-%02d.png"),
	}
	if _, err := c.runFor(ctx, c.videoTimeout(), c.ffmpeg(), args); err != nil {
		return nil, unreadable(ctx, ErrUnreadableVideo, err)
	}
	// A frame the decoder dropped moves the rest one frame on; the frames
	// written are the first of those asked for, in order.
	var out []Still
	for i, p := range picks {
		path := filepath.Join(dir, fmt.Sprintf("frame-%02d.png", i+1))
		if _, err := os.Stat(path); err != nil {
			break
		}
		out = append(out, Still{Path: path, At: times[p] - times[0]})
	}
	if len(out) == 0 {
		return nil, errNoFrames
	}
	return out, nil
}

// maxFrameTimes bounds what ffprobe prints of a clip's packets, about 35
// bytes each: some 240 000 frames, over an hour at 60 a second. A clip of
// more, which only a provider could send, is not read. A variable, so a
// test can lower it.
var maxFrameTimes int64 = 8 << 20

// unreadable is what a subprocess of a sheet ran into, as the caller is
// told it: a timeout, its own or ctx's, stays one, since asking again may
// go through; anything else is the file's, as kind.
func unreadable(ctx context.Context, kind, err error) error {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w: %v", kind, err)
}

// frameTimes are the times of the clip's frames in seconds, as its stream
// stamps them, in the order they are shown: read from its packets, which
// needs no decoding. A packet the container marks to be dropped, the start
// of a cut an edit list made, shows no frame.
func (c *Converter) frameTimes(ctx context.Context, k clip, in string) ([]float64, error) {
	raw, err := c.runLimited(ctx, c.videoTimeout(), maxFrameTimes, c.ffprobe(), []string{
		"-hide_banner", "-v", "error", "-protocol_whitelist", "file",
		"-select_streams", strconv.Itoa(k.videoIndex),
		"-show_entries", "packet=pts,flags:stream=time_base",
		"-of", "json=c=1", "-f", k.demuxer, "file:" + in,
	})
	if err != nil {
		return nil, unreadable(ctx, ErrUnreadableVideo, err)
	}
	var out struct {
		Packets []struct {
			PTS   *int64 `json:"pts"`
			Flags string `json:"flags"`
		} `json:"packets"`
		Streams []struct {
			TimeBase string `json:"time_base"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%w: ffprobe: %v", ErrUnreadableVideo, err)
	}
	if len(out.Streams) != 1 {
		return nil, fmt.Errorf("%w: no time base", ErrUnreadableVideo)
	}
	num, den, ok := strings.Cut(out.Streams[0].TimeBase, "/")
	n, nerr := strconv.ParseInt(num, 10, 64)
	d, derr := strconv.ParseInt(den, 10, 64)
	if !ok || nerr != nil || derr != nil || n <= 0 || d <= 0 {
		return nil, fmt.Errorf("%w: time base %q", ErrUnreadableVideo, out.Streams[0].TimeBase)
	}
	pts := make([]int64, 0, len(out.Packets))
	for _, p := range out.Packets {
		if p.PTS != nil && !strings.Contains(p.Flags, "D") {
			pts = append(pts, *p.PTS)
		}
	}
	slices.Sort(pts)
	pts = slices.Compact(pts)
	if len(pts) == 0 {
		return nil, errNoFrames
	}
	times := make([]float64, len(pts))
	for i, p := range pts {
		times[i] = float64(p) * float64(n) / float64(d)
	}
	return times, nil
}

// spread picks n of the frames shown at times, in order: the first, the
// last, and between them the frame nearest each of the times evenly apart,
// the later of two as near. A clip whose frame rate varies, as a phone's
// does, gets frames at even times, not every so many frames. A clip of no
// more than n frames gives every frame.
func spread(times []float64, n int) []int {
	count := len(times)
	if count <= n {
		out := make([]int, count)
		for i := range out {
			out[i] = i
		}
		return out
	}
	if n == 1 {
		return []int{0}
	}
	first, span := times[0], times[count-1]-times[0]
	out := make([]int, n)
	for i := range out {
		at := first + span*float64(i)/float64(n-1)
		j := sort.SearchFloat64s(times, at)
		if j == count || (j > 0 && at-times[j-1] < times[j]-at-1e-9) {
			j--
		}
		// Each pick after the last, and room left for the rest.
		if i > 0 {
			j = max(j, out[i-1]+1)
		}
		out[i] = min(j, count-(n-i))
	}
	return out
}

// selectFrames is the select filter's expression that passes, for each pick
// in order, the first frame shown at or after its time, and nothing after
// the last: variable 0 counts the frames passed. Each time is a frame's own,
// so the frame passed is the one picked; a frame the decoder drops gives its
// place to the next one, and the count of frames written stays right.
func selectFrames(times []float64, picks []int) string {
	next := "1e10"
	for k := len(picks) - 1; k >= 0; k-- {
		i := picks[k]
		from := -1.0
		if i > 0 {
			from = times[i] - min(sheetEps, (times[i]-times[i-1])/2)
		}
		next = "if(eq(ld(0)," + strconv.Itoa(k) + ")," + strconv.FormatFloat(from, 'f', 9, 64) + "," + next + ")"
	}
	return "if(gte(t," + next + "),st(0,ld(0)+1)*0+1,0)"
}

// into is the scale filter that fits a picture of any shape into side ×
// side px, larger or smaller, at least a pixel on its short side.
func into(side int, flags string) string {
	s := strconv.Itoa(side)
	return "scale=w='if(gte(iw,ih)," + s + ",max(1,round(" + s + "*iw/ih)))'" +
		":h='if(gte(iw,ih),max(1,round(" + s + "*ih/iw))," + s + ")':flags=" + flags
}

// Fit writes the picture at in as the PNG out, fitted into side × side px,
// upright and in sRGB as Normalize makes it, with its alpha, and returns
// its size. in is a file framy keeps, read as Thumb reads one: a GIF gives
// its first frame.
func (c *Converter) Fit(ctx context.Context, in, out string, side int) (width, height int, err error) {
	if side < 1 {
		return 0, 0, fmt.Errorf("media: a cell of %d px", side)
	}
	h, p, err := c.readPicture(ctx, in)
	if err != nil {
		return 0, 0, err
	}
	pixFmt := "rgb24"
	if p.alpha {
		pixFmt = "rgba"
	}
	args := []string{
		"-hide_banner", "-nostdin", "-v", "error",
		"-protocol_whitelist", "file",
		"-max_pixels", strconv.FormatInt(c.maxPixels(), 10),
		"-threads", pictureThreads,
		"-f", demuxer[h.format], "-i", "file:" + in,
		"-filter_complex", p.input + into(side, "lanczos") + toSRGB(h.p3) + ",format=" + pixFmt + "[v]", "-map", "[v]",
		"-map_metadata", "-1", "-frames:v", "1",
		"-c:v", "png", "-f", "image2", "-update", "1", "-y", "file:" + out,
	}
	if _, err := c.run(ctx, c.ffmpeg(), args); err != nil {
		return 0, 0, unreadable(ctx, ErrUnreadable, err)
	}
	cfg, err := pngConfig(out)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: ffmpeg wrote no PNG: %v", ErrUnreadable, err)
	}
	return cfg.Width, cfg.Height, nil
}

func pngConfig(path string) (image.Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return image.Config{}, err
	}
	defer f.Close()
	return png.DecodeConfig(f)
}

// Cell is one cell of a sheet: a PNG that Frames or Fit wrote, or, with no
// Path, a blank of Width × Height (a square when unknown) that says Note:
// a picture ffmpeg does not draw, such as an SVG.
type Cell struct {
	Path          string
	Width, Height int
	Note          string
}

// SheetLayout is where the cells of a sheet go: Cols × Rows boxes of
// BoxW × BoxH px with Gap px between them, in a sheet of Width × Height.
type SheetLayout struct {
	Cols, Rows, BoxW, BoxH, Gap, Width, Height int
}

// LayOut places n cells whose boxes are boxW × boxH, of a sheet of the given
// cell side: as many columns as rows, or one more, filled in reading order.
func LayOut(n, boxW, boxH, side int) SheetLayout {
	cols := int(math.Ceil(math.Sqrt(float64(n))))
	rows := (n + cols - 1) / cols
	gap := max(2, side/64)
	return SheetLayout{
		Cols: cols, Rows: rows, BoxW: boxW, BoxH: boxH, Gap: gap,
		Width: cols*boxW + (cols-1)*gap, Height: rows*boxH + (rows-1)*gap,
	}
}

// Sheet lays the cells out in reading order, numbers them from 1 in the top
// left corner of each picture and writes the sheet to out as a JPEG; side
// is the long side of a cell. Each box is as wide as the widest picture and
// as high as the highest, so pictures of one shape fill their boxes and one
// of another shape sits in the middle of its box on the grey. A cell's PNG
// must fit in side × side, as Frames and Fit write it.
func Sheet(cells []Cell, side int, out string) (SheetLayout, error) {
	n := len(cells)
	if n < 1 || n > MaxSheetCells || side < 1 {
		return SheetLayout{}, fmt.Errorf("media: a sheet of %d cells of %d px", n, side)
	}
	sizes := make([]image.Point, n)
	boxW, boxH := 1, 1
	for i, c := range cells {
		w, h := c.Width, c.Height
		if c.Path != "" {
			cfg, err := pngConfig(c.Path)
			if err != nil {
				return SheetLayout{}, fmt.Errorf("cell %d: %w", i+1, err)
			}
			w, h = cfg.Width, cfg.Height
			if w < 1 || h < 1 || w > side || h > side {
				return SheetLayout{}, fmt.Errorf("cell %d is %d×%d, not within %d px", i+1, w, h, side)
			}
		} else {
			w, h = fitSize(w, h, side)
		}
		sizes[i] = image.Pt(w, h)
		boxW, boxH = max(boxW, w), max(boxH, h)
	}
	l := LayOut(n, boxW, boxH, side)
	if int64(l.Width)*int64(l.Height) > DefaultMaxPixels {
		return SheetLayout{}, fmt.Errorf("media: a sheet of %d×%d", l.Width, l.Height)
	}
	sheet := image.NewRGBA(image.Rect(0, 0, l.Width, l.Height))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(sheetGrey), image.Point{}, draw.Src)
	// A badge stays inside its box, which a strip of a panorama may make
	// lower than the badge would be.
	badge := min(max(28, side/8), boxW, boxH)
	for i, c := range cells {
		box := image.Pt(i%l.Cols*(boxW+l.Gap), i/l.Cols*(boxH+l.Gap))
		at := box.Add(image.Pt((boxW-sizes[i].X)/2, (boxH-sizes[i].Y)/2))
		var pic image.Image
		if c.Path != "" {
			var err error
			if pic, err = decodePNG(c.Path); err != nil {
				return SheetLayout{}, fmt.Errorf("cell %d: %w", i+1, err)
			}
		} else {
			pic = blank(sizes[i].X, sizes[i].Y, c.Note, side)
		}
		draw.Draw(sheet, image.Rectangle{Min: at, Max: at.Add(sizes[i])}, pic, pic.Bounds().Min, draw.Over)
		corner := image.Pt(min(at.X, box.X+boxW-badge), min(at.Y, box.Y+boxH-badge))
		draw.Draw(sheet, image.Rectangle{Min: corner, Max: corner.Add(image.Pt(badge, badge))}, badgeOf(i+1, badge), image.Point{}, draw.Src)
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return SheetLayout{}, err
	}
	err = jpeg.Encode(f, sheet, &jpeg.Options{Quality: sheetQuality})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return SheetLayout{}, fmt.Errorf("write the sheet: %w", err)
	}
	return l, nil
}

// fitSize is the size of a w × h picture fitted into side × side, or the
// whole square when its size is unknown.
func fitSize(w, h, side int) (int, int) {
	switch {
	case w < 1 || h < 1:
		return side, side
	case w >= h:
		return side, max(1, int(math.Round(float64(side)*float64(h)/float64(w))))
	}
	return max(1, int(math.Round(float64(side)*float64(w)/float64(h)))), side
}

func decodePNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	pic, err := png.Decode(f)
	if err != nil {
		return nil, errors.Join(ErrUnreadable, err)
	}
	return pic, nil
}

// badgeOf is the badge of cell no: a white square of side size with the
// figure in framy's colour, as the album preview numbers its photos.
func badgeOf(no, size int) image.Image {
	c := anim.NewCanvas(size, size)
	c.Fill(sheetWhite)
	s := float64(size)
	c.Figure(anim.Display, math.Round(s*0.86), strconv.Itoa(no), s/2, s/2, anim.Field, 1)
	return c.Image()
}

// blank is a cell ffmpeg does not draw: dark grey, with note in the middle.
func blank(w, h int, note string, side int) image.Image {
	c := anim.NewCanvas(w, h)
	c.Fill(sheetBlank)
	if note != "" {
		size := math.Round(float64(max(16, side/8)))
		for size > 8 && c.Measure(anim.Body, size, note) > float64(w)*0.8 {
			size--
		}
		c.Figure(anim.Body, size, note, float64(w)/2, float64(h)/2, sheetWhite, 1)
	}
	return c.Image()
}
