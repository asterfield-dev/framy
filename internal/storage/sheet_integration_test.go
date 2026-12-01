// SPDX-License-Identifier: Apache-2.0
//go:build integration

package storage_test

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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/r2/r2test"
	"github.com/asterfield-dev/framy/internal/storage"
)

// runJob is a job of the site's of status, in the press batch when batch
// is not empty, as POST /api/batches leaves it: a run of its own.
func runJob(t *testing.T, h *harness, user int64, kind, status, batch string) int64 {
	t.Helper()
	return jobOn(t, h, user, "site", kind, status, batch)
}

// cliJob is a job of the agent API's POST runs, of status: the jobs of
// one batch are one run.
func cliJob(t *testing.T, h *harness, user int64, kind, status, batch string) int64 {
	t.Helper()
	allowCLI(t, h)
	return jobOn(t, h, user, "cli", kind, status, batch)
}

func jobOn(t *testing.T, h *harness, user int64, surface, kind, status, batch string) int64 {
	t.Helper()
	var b *string
	if batch != "" {
		b = &batch
	}
	var id int64
	err := h.pool.QueryRow(context.Background(), `
		INSERT INTO framy.job (user_id, surface, offer_id, model_id, provider, kind, status, finished_at, batch)
		VALUES ($1, $2, $3, 'test/image', 'openrouter', $4, $5,
		        CASE WHEN $5 IN ('done', 'failed', 'cancelled', 'expired') THEN now() END, $6)
		RETURNING id`, user, surface, offer.ID, kind, status, b).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// widened marks job_surface_check while allowCLI has widened it: the
// constraint's comment is the marker and then the definition it replaced.
const widened = "widened by the sheets' tests; was: "

// allowCLI lets the test write jobs of surface cli, which migration 038
// (#68) allows. Until the schema has it, the check is widened for the test
// and put back as it was read after, with the test's cli jobs gone. A run
// stopped before its cleanup leaves the definition in the constraint's
// comment, and the next run's testPool puts it back (healSurfaceCheck).
func allowCLI(t *testing.T, h *harness) {
	t.Helper()
	ctx := context.Background()
	var def string
	if err := h.pool.QueryRow(ctx, `
		SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conname = 'job_surface_check' AND conrelid = 'framy.job'::regclass`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(def, "'cli'") {
		return
	}
	if _, err := h.pool.Exec(ctx, `ALTER TABLE framy.job DROP CONSTRAINT job_surface_check,
		ADD CONSTRAINT job_surface_check CHECK (surface IN ('site', 'mini_app', 'group', 'dm', 'guest', 'cli')) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Exec(ctx, `COMMENT ON CONSTRAINT job_surface_check ON framy.job IS `+quote(widened+def)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := restoreSurfaceCheck(context.Background(), h.pool, def); err != nil {
			t.Error(err)
		}
	})
}

// restoreSurfaceCheck deletes the jobs of surface cli, their files first,
// and puts job_surface_check back as def, valid or not as it was.
func restoreSurfaceCheck(ctx context.Context, pool *pgxpool.Pool, def string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, stmt := range []string{
			`DELETE FROM framy.asset WHERE job_id IN (SELECT id FROM framy.job WHERE surface = 'cli')`,
			`DELETE FROM framy.job WHERE surface = 'cli'`,
			`ALTER TABLE framy.job DROP CONSTRAINT job_surface_check, ADD CONSTRAINT job_surface_check ` + def,
		} {
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("%s: %w", stmt, err)
			}
		}
		return nil
	})
}

// healSurfaceCheck puts back job_surface_check that a run stopped before
// its cleanup left widened.
func healSurfaceCheck(ctx context.Context, pool *pgxpool.Pool) error {
	var note *string
	if err := pool.QueryRow(ctx, `
		SELECT obj_description(oid, 'pg_constraint') FROM pg_constraint
		WHERE conname = 'job_surface_check' AND conrelid = 'framy.job'::regclass`).Scan(&note); err != nil {
		return err
	}
	if note == nil || !strings.HasPrefix(*note, widened) {
		return nil
	}
	return restoreSurfaceCheck(ctx, pool, strings.TrimPrefix(*note, widened))
}

// quote is s as an SQL string literal.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// keep puts data under key and records it as a file of user's: a result
// of job, or an upload when job is 0.
func keep(t *testing.T, h *harness, user, job int64, key, ctype string, data []byte, w, ht int) int64 {
	t.Helper()
	h.bucket.Put(key, r2test.Object{Data: data, ContentType: ctype})
	kind, jobID := "upload", (*int64)(nil)
	if job != 0 {
		kind, jobID = "result", &job
	}
	var id int64
	err := h.pool.QueryRow(context.Background(), `
		INSERT INTO framy.asset (user_id, kind, job_id, object_key, content_type, bytes, width, height, sha256)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		user, kind, jobID, key, ctype, len(data), w, ht, sum(data)).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func solidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sheetImage decodes the sheet's object.
func sheetImage(t *testing.T, h *harness, sh storage.Sheet) image.Image {
	t.Helper()
	o, ok := h.bucket.Get(sh.Asset.Key)
	if !ok {
		t.Fatalf("no object for sheet %d at %s", sh.Asset.ID, sh.Asset.Key)
	}
	img, err := jpeg.Decode(bytes.NewReader(o.Data))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(o.Data)) != sh.Asset.Bytes || o.ContentType != "image/jpeg" {
		t.Errorf("object of %d bytes as %s, row says %d", len(o.Data), o.ContentType, sh.Asset.Bytes)
	}
	return img
}

func (h *harness) sheetKeys(t *testing.T) []string {
	t.Helper()
	var keys []string
	for _, k := range h.bucket.Keys() {
		if strings.HasPrefix(k, "sheet/") {
			keys = append(keys, k)
		}
	}
	return keys
}

func (h *harness) sheetRows(t *testing.T, user int64) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM framy.asset WHERE user_id = $1 AND kind = 'sheet'`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A clip of 10 s gives 9 frames from its first to its last, at even times,
// each cell saying when.
func TestASheetOfAClipShowsItsFramesEvenly(t *testing.T) {
	h := newHarness(t, storage.Config{Media: videoConverter(t)})
	ctx := context.Background()
	job := runJob(t, h, alice, "video", "done", "")
	clipID := keep(t, h, alice, job, "out/clip.mp4", "video/mp4", clip(t, "10"), 320, 180)

	sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: job, Frames: 9, Side: 320}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !sh.Made || sh.Asset.ID == 0 || sh.Asset.Kind != "sheet" || sh.Asset.ContentType != "image/jpeg" ||
		!strings.HasPrefix(sh.Asset.Key, "sheet/") || !strings.HasSuffix(sh.Asset.Key, ".jpg") || sh.URL == "" {
		t.Fatalf("%+v", sh)
	}
	// 3 × 3 frames of 320 × 180 with a gap of 5 px between them.
	if sh.Asset.Width != 970 || sh.Asset.Height != 550 {
		t.Errorf("a sheet of %d×%d", sh.Asset.Width, sh.Asset.Height)
	}
	if b := sheetImage(t, h, sh).Bounds(); b.Dx() != 970 || b.Dy() != 550 {
		t.Errorf("the JPEG is %v", b)
	}
	if len(sh.Cells) != 9 {
		t.Fatalf("%d cells", len(sh.Cells))
	}
	// 300 frames at 30 a second: frames 0, 37, 75, … 299.
	for i, c := range sh.Cells {
		want := math.Round(float64(i)*299/8) / 30
		if c.N != i+1 || c.File != clipID || c.Result != 1 || c.At == nil || math.Abs(*c.At-want) > 0.002 {
			t.Errorf("cell %d: %+v (at %v), want at %.3f", i+1, c, deref(c.At), want)
		}
	}
	var of []int64
	var cells string
	if err := h.pool.QueryRow(ctx, `SELECT sheet_of, sheet_cells::text FROM framy.asset WHERE id = $1`, sh.Asset.ID).Scan(&of, &cells); err != nil ||
		len(of) != 1 || of[0] != clipID || !strings.Contains(cells, `"at": 0`) {
		t.Errorf("row: %v %s %v", of, cells, err)
	}
	h.workIsEmpty(t)

	// Asked again, the sheet is found, not drawn.
	again, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: job, Frames: 9, Side: 320}, nil)
	if err != nil || again.Made || again.Asset.ID != sh.Asset.ID || again.Asset.Width != 970 || len(again.Cells) != 9 ||
		*again.Cells[8].At != *sh.Cells[8].At || again.URL == "" {
		t.Fatalf("again: %+v, %v", again, err)
	}
	if keys := h.sheetKeys(t); len(keys) != 1 {
		t.Errorf("sheets in the bucket: %v", keys)
	}
	// Other frames are another sheet.
	four, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: job, Frames: 4, Side: 320}, nil)
	if err != nil || !four.Made || four.Asset.ID == sh.Asset.ID || len(four.Cells) != 4 || *four.Cells[3].At < 9.9 {
		t.Fatalf("four frames: %+v, %v", four, err)
	}
	if u, err := h.store.Usage(ctx, alice); err != nil || u.Files != 3 {
		t.Errorf("usage %+v, %v: the clip and two sheets", u, err)
	}
}

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

// A run of 4 pictures, one job each in one batch of POST runs, is a sheet
// of 4 cells at each density, numbered as the run's results.
func TestASheetOfARunOfPicturesAtEachDensity(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	colours := []color.NRGBA{{R: 220, A: 255}, {G: 200, A: 255}, {B: 220, A: 255}, {R: 230, G: 220, A: 255}}
	var jobs, files []int64
	for i, c := range colours {
		job := cliJob(t, h, alice, "image", "done", "run-1")
		jobs = append(jobs, job)
		files = append(files, keep(t, h, alice, job, fmt.Sprintf("out/%d.png", i), "image/png", solidPNG(t, 400, 300, c), 400, 300))
	}
	// Another run of hers is not part of it.
	other := cliJob(t, h, alice, "image", "done", "run-2")
	keep(t, h, alice, other, "out/other.png", "image/png", solidPNG(t, 400, 300, colours[0]), 400, 300)

	for _, c := range []struct {
		side, w, h, cellW, cellH int
	}{
		{192, 387, 291, 192, 144},
		{320, 645, 485, 320, 240},
		{512, 1032, 776, 512, 384},
	} {
		sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: jobs[0], Frames: 9, Side: c.side}, nil)
		if err != nil {
			t.Fatalf("%d px: %v", c.side, err)
		}
		if !sh.Made || sh.Asset.Width != c.w || sh.Asset.Height != c.h || len(sh.Cells) != 4 {
			t.Fatalf("%d px: %+v", c.side, sh)
		}
		img := sheetImage(t, h, sh)
		gap := (c.w - 2*c.cellW)
		for i, cell := range sh.Cells {
			if cell.N != i+1 || cell.File != files[i] || cell.Result != i+1 || cell.At != nil {
				t.Errorf("%d px, cell %d: %+v", c.side, i+1, cell)
			}
			// The middle of each cell is its picture's colour, in reading
			// order.
			x, y := (i%2)*(c.cellW+gap)+c.cellW/2, (i/2)*(c.cellH+gap)+c.cellH/2
			r, g, b, _ := img.At(x, y).RGBA()
			want := colours[i]
			if diff(r>>8, want.R) > 12 || diff(g>>8, want.G) > 12 || diff(b>>8, want.B) > 12 {
				t.Errorf("%d px, cell %d at %d,%d: %d %d %d, want %v", c.side, i+1, x, y, r>>8, g>>8, b>>8, want)
			}
		}
	}
	// A sheet of pictures only has no frames: other frames find it.
	again, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: jobs[0], Frames: 16, Side: 320}, nil)
	if err != nil || again.Made {
		t.Errorf("16 frames of no clip: %+v, %v", again, err)
	}
	// Any job of the run finds the run, and its sheet.
	byThird, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: jobs[2], Frames: 9, Side: 320}, nil)
	if err != nil || byThird.Made || len(byThird.Cells) != 4 || byThird.Cells[0].File != files[0] {
		t.Errorf("by its third job: %+v, %v", byThird, err)
	}
	if n := h.sheetRows(t, alice); n != 3 {
		t.Errorf("%d sheets kept", n)
	}

	// Files by id, in the order given, with an SVG, which shows as a blank
	// of its shape.
	svg := keep(t, h, alice, 0, "in/mark.svg", "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 100, 50)
	sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{files[2], svg}, Frames: 9, Side: 192}, nil)
	if err != nil || len(sh.Cells) != 2 || sh.Cells[0].File != files[2] || sh.Cells[1].File != svg || sh.Cells[0].Result != 0 {
		t.Fatalf("files: %+v, %v", sh, err)
	}
	h.workIsEmpty(t)
}

func diff(a uint32, b uint8) uint32 {
	if a > uint32(b) {
		return a - uint32(b)
	}
	return uint32(b) - a
}

// Four clips share the 36 cells: 9 frames each, whatever was asked.
func TestTheClipsOfARunShareTheSheet(t *testing.T) {
	h := newHarness(t, storage.Config{Media: videoConverter(t)})
	data := clip(t, "1")
	var first int64
	for i := range 4 {
		job := cliJob(t, h, alice, "video", "done", "run-v")
		if first == 0 {
			first = job
		}
		keep(t, h, alice, job, fmt.Sprintf("out/v%d.mp4", i), "video/mp4", data, 320, 180)
	}
	sh, err := h.store.Sheet(context.Background(), context.Background(), alice, storage.SheetRequest{Run: first, Frames: 16, Side: 192}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sh.Cells) != 36 {
		t.Fatalf("%d cells", len(sh.Cells))
	}
	for i, c := range sh.Cells {
		if c.Result != i/9+1 || c.At == nil || (i%9 == 0) != (*c.At == 0) {
			t.Errorf("cell %d: %+v at %v", i+1, c, deref(c.At))
		}
	}
}

// A press of several models on the site shares a batch, but each of its
// jobs is a run of its own, as the agent API's runs read it.
func TestASitePressIsARunPerJob(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	first := runJob(t, h, alice, "image", "done", "press-s")
	second := runJob(t, h, alice, "image", "done", "press-s")
	a := keep(t, h, alice, first, "out/s1.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	b := keep(t, h, alice, second, "out/s2.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{G: 200, A: 255}), 64, 64)
	for run, file := range map[int64]int64{first: a, second: b} {
		sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: run, Frames: 9, Side: 192}, nil)
		if err != nil || len(sh.Cells) != 1 || sh.Cells[0].File != file || sh.Cells[0].Result != 1 {
			t.Errorf("run %d: %+v, %v", run, sh, err)
		}
	}
	// A job of POST runs with the same batch is not part of the press.
	cli := cliJob(t, h, alice, "image", "done", "press-s")
	c := keep(t, h, alice, cli, "out/s3.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{B: 200, A: 255}), 64, 64)
	if sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: cli, Frames: 9, Side: 192}, nil); err != nil ||
		len(sh.Cells) != 1 || sh.Cells[0].File != c {
		t.Errorf("the cli run: %+v, %v", sh, err)
	}
}

// Somebody else's run or file is not found, as one that does not exist,
// and nothing is drawn.
func TestASheetIsOfThePersonsOwnFilesOnly(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	job := runJob(t, h, alice, "image", "done", "press-a")
	res := keep(t, h, alice, job, "out/a.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	up := keep(t, h, alice, 0, "in/a.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{G: 200, A: 255}), 64, 64)
	bobs := keep(t, h, bob, 0, "in/b.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{B: 200, A: 255}), 64, 64)
	bobsJob := runJob(t, h, bob, "image", "done", "press-a")

	for _, c := range []struct {
		name string
		req  storage.SheetRequest
	}{
		{"her run", storage.SheetRequest{Run: job}},
		{"her result", storage.SheetRequest{Files: []int64{res}}},
		{"her upload", storage.SheetRequest{Files: []int64{up}}},
		{"his and hers", storage.SheetRequest{Files: []int64{bobs, up}}},
		{"no such run", storage.SheetRequest{Run: job + 1000}},
		{"no such file", storage.SheetRequest{Files: []int64{bobs, bobs + 1000}}},
	} {
		c.req.Frames, c.req.Side = 9, 192
		if _, err := h.store.Sheet(ctx, context.Background(), bob, c.req, nil); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// His own run of the same press name holds only his jobs, and made
	// nothing.
	if _, err := h.store.Sheet(ctx, context.Background(), bob, storage.SheetRequest{Run: bobsJob, Frames: 9, Side: 192}, nil); !errors.Is(err, storage.ErrNoResults) {
		t.Errorf("his own empty run: %v", err)
	}
	if keys := h.sheetKeys(t); len(keys) != 0 {
		t.Errorf("drawn: %v", keys)
	}
}

func TestASheetWaitsForItsRunToEnd(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	img := solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255})
	done := cliJob(t, h, alice, "image", "done", "run-r")
	keep(t, h, alice, done, "out/r.png", "image/png", img, 64, 64)
	running := cliJob(t, h, alice, "image", "running", "run-r")
	alone := runJob(t, h, alice, "image", "queued", "")
	failed := runJob(t, h, alice, "image", "failed", "")
	deleted := runJob(t, h, alice, "image", "done", "")
	keep(t, h, alice, deleted, "out/d.png", "image/png", img, 64, 64)
	if _, err := h.pool.Exec(ctx, `UPDATE framy.job SET deleted_at = now() WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		run  int64
		want error
	}{
		{"a job of the run still running", done, storage.ErrRunActive},
		{"the running job itself", running, storage.ErrRunActive},
		{"queued", alone, storage.ErrRunActive},
		{"failed without a file", failed, storage.ErrNoResults},
		{"deleted", deleted, storage.ErrNotFound},
	} {
		if _, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: c.run, Frames: 9, Side: 192}, nil); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := h.pool.Exec(ctx, `UPDATE framy.job SET status = 'failed', finished_at = now() WHERE id = $1`, running); err != nil {
		t.Fatal(err)
	}
	if sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Run: done, Frames: 9, Side: 192}, nil); err != nil || len(sh.Cells) != 1 {
		t.Errorf("once the press ended: %+v, %v", sh, err)
	}
}

func TestASheetShowsNoSoundAndNoSheet(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	sound := keep(t, h, alice, 0, "in/s.mp3", "audio/mpeg", []byte("ID3"), 0, 0)
	var fe *storage.FileError
	if _, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{pic, sound}, Frames: 9, Side: 192}, nil); !errors.Is(err, storage.ErrNoPicture) ||
		!errors.As(err, &fe) || fe.File != sound {
		t.Errorf("a sound: %v", err)
	}
	sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{sh.Asset.ID}, Frames: 9, Side: 192}, nil); !errors.Is(err, storage.ErrNoPicture) {
		t.Errorf("a sheet of a sheet: %v", err)
	}
}

// The same sheet asked for at once is drawn once, and waits for its gate.
func TestTheSameSheetAskedTogetherIsDrawnOnce(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 640, 480, color.NRGBA{R: 200, A: 255}), 640, 480)
	var gates atomic.Int32
	open := make(chan struct{})
	gate := func(ctx context.Context) (func(), error) {
		gates.Add(1)
		select {
		case <-open:
			return func() {}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	const n = 4
	var wg sync.WaitGroup
	got := make([]storage.Sheet, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			got[i], errs[i] = h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 320}, gate)
		})
	}
	// Every request is in before the gate opens.
	time.Sleep(200 * time.Millisecond)
	close(open)
	wg.Wait()
	made := 0
	for i := range n {
		if errs[i] != nil || got[i].Asset.ID != got[0].Asset.ID || len(got[i].Cells) != 1 {
			t.Errorf("request %d: %+v, %v", i, got[i], errs[i])
		}
		if got[i].Made {
			made++
		}
	}
	if made != 1 || gates.Load() != 1 {
		t.Errorf("drawn %d times through %d gates", made, gates.Load())
	}
	if keys := h.sheetKeys(t); len(keys) != 1 {
		t.Errorf("sheets in the bucket: %v", keys)
	}
}

// A sheet goes with any file it shows, however that file goes.
func TestASheetGoesWithItsFiles(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	img := solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255})
	a := keep(t, h, alice, 0, "in/a.png", "image/png", img, 64, 64)
	b := keep(t, h, alice, 0, "in/b.png", "image/png", img, 64, 64)
	sheet := func(files ...int64) storage.Sheet {
		t.Helper()
		sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: files, Frames: 9, Side: 192}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return sh
	}
	both, onlyB := sheet(a, b), sheet(b)

	// Deleting a file.
	if err := h.store.Delete(ctx, alice, a); err != nil {
		t.Fatal(err)
	}
	if h.assetExists(t, both.Asset.ID) || !h.assetExists(t, onlyB.Asset.ID) || !h.assetExists(t, b) {
		t.Error("deleting a: the wrong sheets went")
	}
	if _, ok := h.bucket.Get(both.Asset.Key); ok {
		t.Error("the sheet's object stayed")
	}

	// The sweep of an upload no job took.
	aged(t, h, b, 2*time.Hour)
	if n, err := h.store.SweepUploads(ctx, time.Hour); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
	if h.assetExists(t, onlyB.Asset.ID) {
		t.Error("the sweep left a sheet of what it took")
	}

	// A deleted job's results and the uploads only it took.
	in := keep(t, h, alice, 0, "in/c.png", "image/png", img, 64, 64)
	job := takenBy(t, h, "done", in)
	res := keep(t, h, alice, job, "out/c.png", "image/png", img, 64, 64)
	ofRun, ofInput := sheet(res), sheet(in)
	if _, err := h.store.DeleteJobFiles(ctx, alice, job); err != nil {
		t.Fatal(err)
	}
	if h.assetExists(t, ofRun.Asset.ID) || h.assetExists(t, ofInput.Asset.ID) {
		t.Error("a deleted job left sheets of its files")
	}

	// Every file of the person, sheets with them.
	d := keep(t, h, alice, 0, "in/d.png", "image/png", img, 64, 64)
	sheet(d)
	if n, err := h.store.DeleteAll(ctx, alice, time.Now().Add(time.Minute)); err != nil || n != 2 {
		t.Errorf("deleted %d, %v; want the file and its sheet", n, err)
	}
	if keys := h.sheetKeys(t); len(keys) != 0 || h.sheetRows(t, alice) != 0 {
		t.Errorf("sheets left: %v", keys)
	}
}

// A file deleted while its sheet waits to be drawn is not found: nothing
// is kept, and no object stays in the bucket.
func TestASheetOfAFileDeletedMeanwhileIsNotKept(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	gate := func(context.Context) (func(), error) {
		if err := h.store.Delete(ctx, alice, pic); err != nil {
			t.Error(err)
		}
		return func() {}, nil
	}
	if _, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, gate); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("drawn of a deleted file: %v", err)
	}
	if keys := h.sheetKeys(t); len(keys) != 0 || h.sheetRows(t, alice) != 0 {
		t.Errorf("kept: %v", keys)
	}
	h.workIsEmpty(t)
}

// The test bot keeps its sheets under its prefix, and sweeps the objects
// there that no row names, not production's.
func TestATestBotsSheetIsUnderItsPrefix(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t), Prefix: "test/"})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "test/in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	sh, err := h.store.Sheet(ctx, ctx, alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, nil)
	if err != nil || !strings.HasPrefix(sh.Asset.Key, "test/sheet/") {
		t.Errorf("%+v, %v", sh, err)
	}
	ours, theirs := "test/sheet/stray.jpg", "sheet/stray.jpg"
	for _, key := range []string{ours, theirs} {
		h.bucket.Put(key, r2test.Object{Data: []byte("jpeg"), ContentType: "image/jpeg"})
	}
	for i, want := range []int{0, 1} {
		if n, err := h.store.SweepStraySheets(ctx); err != nil || n != want {
			t.Fatalf("sweep %d: %d, %v", i+1, n, err)
		}
	}
	for key, want := range map[string]bool{ours: false, theirs: true, sh.Asset.Key: true} {
		if _, ok := h.bucket.Get(key); ok != want {
			t.Errorf("%s in the bucket: %v", key, ok)
		}
	}
}

// A request that stops waiting leaves its drawing going: the same request
// asked again joins it and gets the sheet, drawn once.
func TestASheetIsDrawnOnAfterItsRequestStopsWaiting(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	req := storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}
	kept, release := make(chan struct{}), make(chan struct{})
	storage.SetSheetHook(h.store, func(stage string) {
		if stage == "kept" {
			close(kept)
			<-release
		}
	})
	short, cancel := context.WithCancel(ctx)
	go func() {
		<-kept
		cancel()
	}()
	if _, err := h.store.Sheet(short, ctx, alice, req, nil); !errors.Is(err, storage.ErrStillDrawing) {
		t.Fatalf("the first request: %v", err)
	}
	type answer struct {
		sh  storage.Sheet
		err error
	}
	again := make(chan answer, 1)
	go func() {
		sh, err := h.store.Sheet(ctx, ctx, alice, req, nil)
		again <- answer{sh, err}
	}()
	// The repeat is in, waiting for the drawing.
	time.Sleep(200 * time.Millisecond)
	close(release)
	a := <-again
	if a.err != nil || a.sh.Made || len(a.sh.Cells) != 1 {
		t.Fatalf("asked again: %+v, %v", a.sh, a.err)
	}
	if found, err := h.store.Sheet(ctx, ctx, alice, req, nil); err != nil || found.Made || found.Asset.ID != a.sh.Asset.ID {
		t.Errorf("asked a third time: %+v, %v", found, err)
	}
	if keys := h.sheetKeys(t); len(keys) != 1 || h.sheetRows(t, alice) != 1 {
		t.Errorf("sheets: %v", keys)
	}
}

// A request waiting for another's drawing draws the sheet itself when that
// one gave up on its own client: nothing restarted, and its own client is
// still there.
func TestAWaiterDrawsWhenTheDrawingItWaitedForGaveUp(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	req := storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}
	// The first request's client leaves while its drawing waits for a
	// slot: the gate gives the slot up, as the API's does.
	leaderCtx, leave := context.WithCancel(context.Background())
	waiting := make(chan struct{})
	gate := func(context.Context) (func(), error) {
		close(waiting)
		<-leaderCtx.Done()
		return nil, leaderCtx.Err()
	}
	leaderErr := make(chan error, 1)
	go func() {
		_, err := h.store.Sheet(leaderCtx, context.Background(), alice, req, gate)
		leaderErr <- err
	}()
	<-waiting
	type answer struct {
		sh  storage.Sheet
		err error
	}
	waiter := make(chan answer, 1)
	go func() {
		sh, err := h.store.Sheet(context.Background(), context.Background(), alice, req, nil)
		waiter <- answer{sh, err}
	}()
	// The second request is in, waiting for the first.
	time.Sleep(200 * time.Millisecond)
	leave()
	if err := <-leaderErr; !errors.Is(err, context.Canceled) && !errors.Is(err, storage.ErrStillDrawing) {
		t.Errorf("the first: %v", err)
	}
	if a := <-waiter; a.err != nil || !a.sh.Made || len(a.sh.Cells) != 1 {
		t.Errorf("the second: %+v, %v", a.sh, a.err)
	}
}

// waitForALock waits until a query of the test's database waits for a
// row's lock.
func waitForALock(t *testing.T, h *harness) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := h.pool.QueryRow(context.Background(), `
			SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("nothing waited for the sheet's lock")
}

// The file goes between the drawing and the row: the sheet is not kept,
// and its object is taken back.
func TestAFileDeletedBeforeItsSheetIsRecordedLeavesNoSheet(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	storage.SetSheetHook(h.store, func(stage string) {
		if stage == "kept" {
			if err := h.store.Delete(ctx, alice, pic); err != nil {
				t.Error(err)
			}
		}
	})
	if _, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, nil); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("drawn of a deleted file: %v", err)
	}
	if keys := h.sheetKeys(t); len(keys) != 0 || h.sheetRows(t, alice) != 0 {
		t.Errorf("kept: %v", keys)
	}
	h.workIsEmpty(t)
}

// The file's delete comes while the sheet's row goes in: it waits for the
// row, and takes the sheet along after it.
func TestAFileDeletedWhileItsSheetIsRecordedTakesIt(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	deleted := make(chan error, 1)
	storage.SetSheetHook(h.store, func(stage string) {
		if stage == "locked" {
			go func() { deleted <- h.store.Delete(ctx, alice, pic) }()
			waitForALock(t, h)
		}
	})
	sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, nil)
	if err != nil || !sh.Made {
		t.Fatalf("%+v, %v", sh, err)
	}
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	if keys := h.sheetKeys(t); len(keys) != 0 || h.sheetRows(t, alice) != 0 || h.assetExists(t, pic) {
		t.Errorf("left: %v", keys)
	}
}

// The upload sweep passes by a file whose sheet is being recorded, and
// takes both at its next look.
func TestTheSweepPassesByAFileWhoseSheetIsRecorded(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	aged(t, h, pic, 2*time.Hour)
	storage.SetSheetHook(h.store, func(stage string) {
		if stage == "locked" {
			if n, err := h.store.SweepUploads(ctx, time.Hour); err != nil || n != 0 {
				t.Errorf("swept %d, %v while the sheet held the file", n, err)
			}
		}
	})
	sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, nil)
	if err != nil || !sh.Made {
		t.Fatalf("%+v, %v", sh, err)
	}
	storage.SetSheetHook(h.store, nil)
	if n, err := h.store.SweepUploads(ctx, time.Hour); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
	if h.assetExists(t, sh.Asset.ID) || len(h.sheetKeys(t)) != 0 {
		t.Error("the sheet outlived its upload")
	}
}

// usedAgo marks a sheet as last asked for ago.
func usedAgo(t *testing.T, h *harness, id int64, ago time.Duration) {
	t.Helper()
	if _, err := h.pool.Exec(context.Background(),
		`UPDATE framy.asset SET sheet_used_at = now() - make_interval(secs => $2) WHERE id = $1`, id, ago.Seconds()); err != nil {
		t.Fatal(err)
	}
}

// A sheet lives a day after it was last asked for, unless a job takes it;
// one that shows a file no longer there goes at once; an object with no
// row goes at the second look for strays that finds it.
func TestTheSweepTakesSheetsNobodyAsksFor(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	img := solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255})
	sheet := func(files ...int64) storage.Sheet {
		t.Helper()
		sh, err := h.store.Sheet(ctx, context.Background(), alice, storage.SheetRequest{Files: files, Frames: 9, Side: 192}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return sh
	}
	a := keep(t, h, alice, 0, "in/a.png", "image/png", img, 64, 64)
	b := keep(t, h, alice, 0, "in/b.png", "image/png", img, 64, 64)
	c := keep(t, h, alice, 0, "in/c.png", "image/png", img, 64, 64)
	d := keep(t, h, alice, 0, "in/d.png", "image/png", img, 64, 64)
	old, asked, taken, orphan := sheet(a), sheet(b), sheet(c), sheet(d)
	for _, id := range []int64{old.Asset.ID, asked.Asset.ID, taken.Asset.ID} {
		usedAgo(t, h, id, storage.SheetTTL+time.Hour)
	}
	// Asked for again: a day from now.
	if again := sheet(b); again.Made || again.Asset.ID != asked.Asset.ID {
		t.Fatalf("asked again: %+v", again)
	}
	takenBy(t, h, "done", taken.Asset.ID)
	// A release without sheets deletes a file: the object, then the row.
	if err := h.bucket.Client(t).Delete(ctx, "in/d.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Exec(ctx, `DELETE FROM framy.asset WHERE id = $1`, d); err != nil {
		t.Fatal(err)
	}
	stray := "sheet/stray.jpg"
	h.bucket.Put(stray, r2test.Object{Data: []byte("jpeg"), ContentType: "image/jpeg"})

	if n, err := h.store.SweepSheets(ctx, storage.SheetTTL); err != nil || n != 2 {
		t.Fatalf("swept %d, %v; want the old sheet and the one of a file gone", n, err)
	}
	if n, err := h.store.SweepStraySheets(ctx); err != nil || n != 0 {
		t.Fatalf("the first look for strays: %d, %v", n, err)
	}
	for id, want := range map[int64]bool{old.Asset.ID: false, orphan.Asset.ID: false, asked.Asset.ID: true, taken.Asset.ID: true} {
		if h.assetExists(t, id) != want {
			t.Errorf("sheet %d is there: %v", id, !want)
		}
	}
	for key, want := range map[string]bool{old.Asset.Key: false, orphan.Asset.Key: false, asked.Asset.Key: true, stray: true} {
		if _, ok := h.bucket.Get(key); ok != want {
			t.Errorf("%s in the bucket: %v", key, ok)
		}
	}
	// The next look takes the stray object, and nothing else.
	if n, err := h.store.SweepStraySheets(ctx); err != nil || n != 1 {
		t.Fatalf("the second look for strays: %d, %v", n, err)
	}
	if _, ok := h.bucket.Get(stray); ok {
		t.Error("the stray object stayed")
	}
	if _, ok := h.bucket.Get(asked.Asset.Key); !ok {
		t.Error("a sheet kept by its row went")
	}
}
