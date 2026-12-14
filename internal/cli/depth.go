// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/depthmap"
)

// framy depth (docs/agents.md, Maps): a rainbow depth map read into meters
// and into the grey maps other tools take, on this machine and for nothing.

// maxMapPixels keeps a picture that would not fit in memory out.
const maxMapPixels = 64_000_000

// points are the --at of framy depth.
type points []image.Point

func (p *points) String() string { return "" }

func (p *points) Set(s string) error {
	a, b, ok := strings.Cut(strings.TrimSpace(s), ",")
	x, err1 := strconv.Atoi(strings.TrimSpace(a))
	y, err2 := strconv.Atoi(strings.TrimSpace(b))
	if !ok || err1 != nil || err2 != nil || x < 0 || y < 0 {
		return fmt.Errorf("it is a pixel as x,y from the top left, such as 640,360")
	}
	*p = append(*p, image.Pt(x, y))
	return nil
}

var depthCmd = &Command{
	Name:    "depth",
	Summary: "A rainbow depth map read into meters, and into the grey maps other tools take; on this machine, free",
	Usage:   "framy depth <file | <run>-<n>> [--at <x>,<y>]... [--out <folder>]",
	Example: "framy depth 812-1 --at 640,360",
	MinArgs: 1,
	MaxArgs: 1,
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		o := &waitOpts{}
		var at points
		fs.Var(&at, "at", "the distance at a pixel, as `x,y` from the top left; give it again for more")
		fs.StringVar(&o.out, "out", "", "the `folder` the maps go into (default: framy config's out, ./framy-out)")
		return func(ctx context.Context, x *Exec) (any, error) {
			return depthCommand(ctx, x, o, at)
		}
	},
}

func depthCommand(ctx context.Context, x *Exec, o *waitOpts, at points) (any, error) {
	in, err := parseInputArg("map", x.Args[0])
	if err != nil || in.File != 0 {
		return nil, usageError("framy depth takes a file, or a result of a run as <run>-<n> (812-1), not %q", x.Args[0])
	}
	if in.Path != "" {
		if info, err := os.Stat(in.Path); err != nil || info.IsDir() {
			return nil, usageError("%s: there is no such file", in.Path)
		}
	}
	dir, err := x.outDir(o)
	if err != nil {
		return nil, err
	}
	path := in.Path
	if in.Run != 0 {
		c, err := x.SignedIn()
		if err != nil {
			return nil, err
		}
		if path, err = x.mapOfRun(ctx, c, in, dir); err != nil {
			return nil, err
		}
	}
	img, err := readMap(path)
	if err != nil {
		return nil, err
	}
	m := depthmap.Read(img)
	if m.Off > 0.5 {
		return nil, usageError("%s is not a rainbow depth map: %.0f%% of its pixels are of other colours; framy models --search depth finds the models that make one", path, m.Off*100)
	}
	for _, p := range at {
		if p.X >= m.W || p.Y >= m.H {
			f := usageError("--at %d,%d is outside the picture, which is %dx%d", p.X, p.Y, m.W, m.H)
			f.Field = "at"
			return nil, f
		}
	}
	sorted := m.Sorted()
	near, far := depthmap.Quantile(sorted, 0.01), depthmap.Quantile(sorted, 0.99)
	out := agentapi.DepthReading{Source: path, Width: m.W, Height: m.H, Nearest: meters(near), Farthest: meters(far),
		Median: meters(depthmap.Quantile(sorted, 0.5)), Grid: m.Grid(min(3, m.H), min(3, m.W)), At: []agentapi.DepthPoint{}, Notes: []string{
			"the distances are what the model painted, its estimate and not a measurement; nearest and farthest leave out 1% of the pixels at each end"}}
	for _, row := range out.Grid {
		for i, d := range row {
			row[i] = meters(d)
		}
	}
	for _, p := range at {
		out.At = append(out.At, agentapi.DepthPoint{X: p.X, Y: p.Y, Meters: meters(m.Meters[p.Y*m.W+p.X])})
	}
	if far >= depthmap.Max {
		out.Notes = append(out.Notes, fmt.Sprintf("%.1f m stands for that far and farther, the sky included", depthmap.Max))
	}
	if m.Off > 0.02 {
		out.Notes = append(out.Notes, fmt.Sprintf("%.0f%% of the pixels are not colours of a depth map, so the distances there mean little", m.Off*100))
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	out.Grey, out.Millimeters = filepath.Join(dir, stem+".grey.png"), filepath.Join(dir, stem+".mm.png")
	if err := writePNG(out.Grey, m.Grey(near, far)); err != nil {
		return nil, err
	}
	if err := writePNG(out.Millimeters, m.Millimeters()); err != nil {
		return nil, err
	}
	return depthOut(out), nil
}

// mapOfRun is the map a run made, downloaded where its results go.
func (x *Exec) mapOfRun(ctx context.Context, c *client.Client, in inputFile, dir string) (string, error) {
	f, err := x.resultFile(ctx, c, in.Run, in.Result)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(f.ContentType, "image/") {
		return "", usageError("%d-%d is %s, not a picture", in.Run, in.Result, f.ContentType)
	}
	path := filepath.Join(dir, resultName(in.Run, in.Result, f.ContentType))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", folderFailure(dir, err)
	}
	if err := x.saveFile(ctx, c, f, path); err != nil {
		return "", downloadFailure(err, filepath.Base(path))
	}
	return path, nil
}

func readMap(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, usageError("%s: %v", path, err)
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, usageError("%s is not a PNG, JPEG or WebP picture", path)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxMapPixels/cfg.Height {
		return nil, usageError("%s is %dx%d, too large to read here", path, cfg.Width, cfg.Height)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, usageError("%s: %v", path, err)
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, usageError("%s could not be read: %v", path, err)
	}
	return img, nil
}

// writePNG writes a picture whole or not at all.
func writePNG(path string, img image.Image) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return folderFailure(dir, err)
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return folderFailure(dir, err)
	}
	defer os.Remove(f.Name())
	err = png.Encode(f, img)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return folderFailure(dir, err)
	}
	return nil
}

// meters is a distance to the centimeter.
func meters(d float64) float64 { return math.Round(d*100) / 100 }

// depthOut is framy depth: agentapi.DepthReading.
type depthOut agentapi.DepthReading

func (d depthOut) writeText(w io.Writer) {
	fmt.Fprintf(w, "%s, %dx%d: nearest %.2f m, median %.2f m, farthest %.2f m\n", d.Source, d.Width, d.Height, d.Nearest, d.Median, d.Farthest)
	for _, p := range d.At {
		fmt.Fprintf(w, "  at %d,%d: %.2f m\n", p.X, p.Y, p.Meters)
	}
	fmt.Fprintln(w, "by thirds of the picture, in meters:")
	for _, row := range d.Grid {
		for _, m := range row {
			fmt.Fprintf(w, "  %6.2f", m)
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "  %s  (grey, near light)\n  %s  (16-bit, millimeters)\n", d.Grey, d.Millimeters)
	for _, n := range d.Notes {
		fmt.Fprintln(w, n)
	}
}
