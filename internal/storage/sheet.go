// SPDX-License-Identifier: Apache-2.0
package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/asterfield-dev/framy/internal/media"
)

// Contact sheets (docs/agents.md, Sheets): one JPEG of numbered cells, the
// frames of a clip or the pictures of a run, kept as a file of the person's
// of kind sheet. A sheet is a copy the CLI downloads at once: it lives
// SheetTTL after it was last asked for, and asking later draws it again.
// It is linked, counted in the person's storage and deleted with them, as
// every file is, and also with any file it shows: a picture the person
// deleted does not stay behind in a sheet. The same request finds the
// sheet made before by sheet_key instead of drawing it again.

// sheetVersion names how sheets are drawn. A change to the drawing changes
// it, so a request draws the new sheet instead of finding one of the old.
const sheetVersion = "framy sheet 1"

const (
	// SheetTTL is how long a sheet stays after it was last asked for.
	SheetTTL = 24 * time.Hour
	// SheetTimeLimit bounds the drawing of one sheet, however large its
	// files; each subprocess keeps its own timeout within it.
	SheetTimeLimit = 10 * time.Minute
	// A sheet is drawn within sheetBase and sheetPerMiB for each MiB of the
	// files it reads from the bucket, the line the copy of a result
	// assumes (internal/jobs, keepPerMiB), up to SheetTimeLimit.
	sheetBase   = time.Minute
	sheetPerMiB = 2 * time.Second
	// sheetFetches is how many files of a sheet are read from the bucket
	// at once, ahead of the one ffmpeg works on.
	sheetFetches = 4
)

var (
	// ErrRunActive: the run has not finished, so it has no results yet.
	ErrRunActive = errors.New("the run has not finished")
	// ErrNoResults: the run ended without a file.
	ErrNoResults = errors.New("the run made no files")
	// ErrNoPicture: a sound, which a sheet cannot show, or a sheet.
	ErrNoPicture = errors.New("the file has no picture a sheet shows")
	// ErrTooManyCells: more files than a sheet has cells.
	ErrTooManyCells = fmt.Errorf("a sheet holds at most %d cells", media.MaxSheetCells)
	// ErrStillDrawing: the request stopped waiting while its sheet was
	// still being drawn. The drawing goes on, and the same request asked
	// again joins it or finds the sheet.
	ErrStillDrawing = errors.New("the sheet is still being drawn")
	// errDrawingPanicked is what the requests waiting for a drawing that
	// panicked get.
	errDrawingPanicked = errors.New("the drawing of the sheet stopped")
)

// FileError is what one file of a sheet ran into, a picture that cannot
// be read or a sound, which the person is told of by the file's id.
type FileError struct {
	File int64
	Err  error
}

func (e *FileError) Error() string { return fmt.Sprintf("file %d: %v", e.File, e.Err) }
func (e *FileError) Unwrap() error { return e.Err }

// SheetRequest is what a sheet shows: every result of the person's run, or
// the person's files in the order given, with Frames frames of each clip
// and cells of Side px on their long side. Run names any job of the run
// (runJobs).
type SheetRequest struct {
	Run    int64
	Files  []int64
	Frames int
	Side   int
}

// SheetCell is one cell of a sheet, numbered from 1 in reading order: the
// file it shows, in a sheet of a run the number of that result in the run
// from 1, and for a frame of a clip the time in seconds from the clip's
// first frame. Its JSON is the agent API's (agentapi.SheetCell).
type SheetCell struct {
	N      int      `json:"n"`
	File   int64    `json:"file"`
	Result int      `json:"result,omitempty"`
	At     *float64 `json:"at,omitempty"`
}

// Sheet is a contact sheet as kept, with the owner's link to it.
type Sheet struct {
	Asset Asset
	URL   string
	Cells []SheetCell
	// Made: drawn for this request, not found from an earlier one.
	Made bool
}

// sheetSource is a file a sheet shows, and its number among the results
// of a run (0 for a file asked for by its id).
type sheetSource struct {
	id               int64
	kind, key, ctype string
	width, height    int
	bytes            int64
	result           int
}

func (a sheetSource) clip() bool { return strings.HasPrefix(a.ctype, "video/") }

// Sheet finds or draws the sheet req asks for. A run or a file that is not
// the person's is ErrNotFound, as one that does not exist. The drawing runs
// on bg, not ctx: it waits for gate, when there is one, and then takes
// sheetBudget at most. ctx bounds only the wait for it; a request that
// stops waiting is ErrStillDrawing, and the same request asked again joins
// the drawing or finds its sheet. A drawing that fails leaves no sheet, so
// the next request draws it again.
func (s *Store) Sheet(ctx, bg context.Context, userID int64, req SheetRequest, gate Gate) (Sheet, error) {
	if req.Side < 1 || req.Frames < 1 || req.Frames > media.MaxSheetCells {
		return Sheet{}, fmt.Errorf("storage: a sheet of %d frames of %d px", req.Frames, req.Side)
	}
	srcs, run, err := s.sheetSources(ctx, userID, req)
	if err != nil {
		return Sheet{}, err
	}
	frames, err := framesPerClip(srcs, req.Frames)
	if err != nil {
		return Sheet{}, err
	}
	key := sheetKey(run, srcs, frames, req.Side)
	if sh, ok, err := s.findSheet(ctx, userID, key); err != nil || ok {
		return sh, err
	}
	return s.drawing.do(ctx, bg, fmt.Sprintf("%d/%x", userID, key), func(ctx context.Context) (Sheet, error) {
		// A drawing that ended as this one began left its sheet.
		if sh, ok, err := s.findSheet(ctx, userID, key); err != nil || ok {
			return sh, err
		}
		if gate != nil {
			release, err := gate(ctx)
			if err != nil {
				return Sheet{}, err
			}
			defer release()
		}
		ctx, cancel := context.WithTimeout(ctx, sheetBudget(srcs))
		defer cancel()
		sh, err := s.drawSheet(ctx, userID, srcs, frames, req.Side, key)
		// Nobody may be waiting to hear of it any more.
		if err != nil && !errors.Is(err, context.Canceled) && !ofTheFiles(err) {
			s.log.Warn("a contact sheet was not drawn", "user", userID, "error", err)
		}
		return sh, err
	})
}

// ofTheFiles: err is what the files of a sheet are, which the person is
// told, not something framy ran into.
func ofTheFiles(err error) bool {
	for _, e := range []error{ErrNotFound, ErrNoPicture, ErrTooBig, media.ErrUnsupported, media.ErrUnsupportedVideo,
		media.ErrUnreadable, media.ErrUnreadableVideo, media.ErrTooLarge, media.ErrVideoTooLarge} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// sheetBudget is how long a sheet of srcs may take to draw: the files'
// share of reading them from the bucket on top of the frames and cells.
func sheetBudget(srcs []sheetSource) time.Duration {
	var size int64
	for _, a := range srcs {
		if a.ctype != svgType {
			size += a.bytes
		}
	}
	return min(sheetBase+time.Duration(size>>20)*sheetPerMiB, SheetTimeLimit)
}

// sheetSources are the files req names, in order, and the run's id: a
// run's results, or the files given. Every one must be the person's.
func (s *Store) sheetSources(ctx context.Context, userID int64, req SheetRequest) ([]sheetSource, int64, error) {
	switch {
	case req.Run > 0 && len(req.Files) == 0:
		return s.runResults(ctx, userID, req.Run)
	case req.Run == 0 && len(req.Files) > 0 && len(req.Files) <= media.MaxSheetCells:
		rows, err := s.pool.Query(ctx, `
			SELECT u.id, a.kind, a.object_key, a.content_type, COALESCE(a.width, 0), COALESCE(a.height, 0), a.bytes
			FROM unnest($2::bigint[]) WITH ORDINALITY AS u(id, ord)
			JOIN asset a ON a.id = u.id AND a.user_id = $1
			ORDER BY u.ord`, userID, req.Files)
		if err != nil {
			return nil, 0, err
		}
		srcs, err := collectSources(rows)
		if err != nil {
			return nil, 0, err
		}
		if len(srcs) != len(req.Files) {
			return nil, 0, ErrNotFound
		}
		return srcs, 0, checkSources(srcs)
	case len(req.Files) > media.MaxSheetCells:
		return nil, 0, ErrTooManyCells
	}
	return nil, 0, errors.New("storage: a sheet of a run or of files, not both")
}

// runJob is a job of a run, as runJobs reads it.
type runJob struct {
	id     int64
	status string
}

// runJobs are the jobs of the person's run that job is part of, none of
// them deleted, in the order they were made; the run's id is the first's.
// The jobs of one POST runs of the agent API share a batch and are of
// surface cli: they are one run. Any other job is a run of its own, a
// press of several models on the site included, whose jobs share a batch
// too. The runs of the agent API (#68) keep the same rule; this is the
// sheets' reading of it until they hold one to share.
func (s *Store) runJobs(ctx context.Context, userID, job int64) ([]runJob, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT j.id, j.status
		FROM job r JOIN job j ON j.user_id = r.user_id AND j.deleted_at IS NULL
		  AND (j.id = r.id OR (r.surface = 'cli' AND r.batch IS NOT NULL AND j.surface = 'cli' AND j.batch = r.batch))
		WHERE r.id = $2 AND r.user_id = $1 AND r.deleted_at IS NULL
		ORDER BY j.id`, userID, job)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (runJob, error) {
		var j runJob
		return j, r.Scan(&j.id, &j.status)
	})
}

// runResults are every result of the person's run, numbered from 1 in the
// order its jobs and their results were made, and the run's id. A run a
// job of which is still on its way is ErrRunActive: its sheet would lack
// what that job makes.
func (s *Store) runResults(ctx context.Context, userID, run int64) ([]sheetSource, int64, error) {
	jobs, err := s.runJobs(ctx, userID, run)
	if err != nil {
		return nil, 0, err
	}
	if len(jobs) == 0 {
		return nil, 0, ErrNotFound
	}
	ids := make([]int64, len(jobs))
	for i, j := range jobs {
		if j.status == "draft" || j.status == "queued" || j.status == "running" {
			return nil, 0, ErrRunActive
		}
		ids[i] = j.id
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, kind, object_key, content_type, COALESCE(width, 0), COALESCE(height, 0), bytes
		FROM asset WHERE job_id = ANY($1) AND user_id = $2 AND kind = 'result'
		ORDER BY job_id, id`, ids, userID)
	if err != nil {
		return nil, 0, err
	}
	srcs, err := collectSources(rows)
	if err != nil {
		return nil, 0, err
	}
	if len(srcs) == 0 {
		return nil, 0, ErrNoResults
	}
	for i := range srcs {
		srcs[i].result = i + 1
	}
	return srcs, jobs[0].id, checkSources(srcs)
}

func collectSources(rows pgx.Rows) ([]sheetSource, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (sheetSource, error) {
		var a sheetSource
		return a, r.Scan(&a.id, &a.kind, &a.key, &a.ctype, &a.width, &a.height, &a.bytes)
	})
}

// checkSources refuses a sound, and a sheet of sheets.
func checkSources(srcs []sheetSource) error {
	for _, a := range srcs {
		if a.kind == "sheet" || !(strings.HasPrefix(a.ctype, "image/") || a.clip()) {
			return &FileError{File: a.id, Err: ErrNoPicture}
		}
	}
	return nil
}

// framesPerClip is how many frames each clip of srcs gets: the frames
// asked for, or fewer, the same for each, when the clips and the pictures
// would not fit the sheet otherwise. 0 when there is no clip.
func framesPerClip(srcs []sheetSource, frames int) (int, error) {
	clips := 0
	for _, a := range srcs {
		if a.clip() {
			clips++
		}
	}
	pictures := len(srcs) - clips
	switch {
	case clips+pictures > media.MaxSheetCells:
		return 0, ErrTooManyCells
	case clips == 0:
		return 0, nil
	}
	return min(frames, (media.MaxSheetCells-pictures)/clips), nil
}

// sheetKey names what a sheet shows: the run or the files, in order, the
// frames of each clip and the side of a cell. A sheet of pictures only has
// no frames, so asking it with other frames finds the same sheet.
func sheetKey(run int64, srcs []sheetSource, frames, side int) []byte {
	h := sha256.New()
	fmt.Fprintf(h, "%s\nrun %d\nside %d\nframes %d\n", sheetVersion, run, side, frames)
	for _, a := range srcs {
		fmt.Fprintf(h, "file %d\n", a.id)
	}
	return h.Sum(nil)
}

// findSheet is the person's sheet made for key, if there is one, asked for
// again now: it lives SheetTTL from here. Its row's lock keeps the sweep
// from taking it meanwhile, and a sheet the sweep holds is found once it
// is gone, so it is drawn again.
func (s *Store) findSheet(ctx context.Context, userID int64, key []byte) (Sheet, bool, error) {
	sh := Sheet{Asset: Asset{UserID: userID, Kind: "sheet"}}
	var cells []byte
	err := s.pool.QueryRow(ctx, `
		UPDATE asset SET sheet_used_at = now() WHERE user_id = $1 AND sheet_key = $2
		RETURNING id, object_key, content_type, bytes, COALESCE(width, 0), COALESCE(height, 0), sha256, created_at, sheet_cells`,
		userID, key).Scan(
		&sh.Asset.ID, &sh.Asset.Key, &sh.Asset.ContentType, &sh.Asset.Bytes, &sh.Asset.Width, &sh.Asset.Height,
		&sh.Asset.SHA256, &sh.Asset.CreatedAt, &cells)
	if errors.Is(err, pgx.ErrNoRows) {
		return Sheet{}, false, nil
	}
	if err != nil {
		return Sheet{}, false, err
	}
	if err := json.Unmarshal(cells, &sh.Cells); err != nil {
		return Sheet{}, false, fmt.Errorf("the cells of sheet %d: %w", sh.Asset.ID, err)
	}
	if sh.URL, err = s.view(sh.Asset.Key, ""); err != nil {
		return Sheet{}, false, err
	}
	return sh, true, nil
}

// errSheetTaken: another process kept the same sheet first.
var errSheetTaken = errors.New("the sheet was kept by another request")

// fetched is a file of a sheet read from the bucket into path.
type fetched struct {
	path string
	err  error
}

// drawSheet draws the sheet of srcs and keeps it, the object before the
// row. The files come from the bucket sheetFetches at a time, ahead of the
// one ffmpeg works on, and each goes once its cells are made, so the
// working directory holds a few at most. The row goes in under a share
// lock of every file it shows, so a file deleted meanwhile either waits
// for the sheet and takes it along, or is gone first and the sheet is not
// kept.
func (s *Store) drawSheet(ctx context.Context, userID int64, srcs []sheetSource, frames, side int, key []byte) (Sheet, error) {
	dir, done, err := s.work.Dir("sheet")
	if err != nil {
		return Sheet{}, err
	}
	defer done()
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	room := make(chan struct{}, sheetFetches)
	got := make([]chan fetched, len(srcs))
	for i := range got {
		got[i] = make(chan fetched, 1)
	}
	wg.Go(func() {
		for i, a := range srcs {
			if a.ctype == svgType {
				continue
			}
			select {
			case room <- struct{}{}:
			case <-ctx.Done():
				return
			}
			wg.Go(func() {
				path := filepath.Join(dir, fmt.Sprintf("file-%02d", i+1))
				got[i] <- fetched{path, s.fetchObject(ctx, a.key, path, s.cfg.MaxResult)}
			})
		}
	})

	var cells []media.Cell
	var out []SheetCell
	for i, a := range srcs {
		if a.ctype == svgType {
			// ffmpeg does not draw an SVG: its cell has its shape and says
			// what it is.
			cells = append(cells, media.Cell{Width: a.width, Height: a.height, Note: "SVG"})
			out = append(out, SheetCell{File: a.id, Result: a.result})
			continue
		}
		var f fetched
		select {
		case f = <-got[i]:
		case <-ctx.Done():
			return Sheet{}, ctx.Err()
		}
		switch {
		case errors.Is(f.err, ErrNoUpload):
			return Sheet{}, ErrNotFound
		case f.err != nil:
			return Sheet{}, &FileError{File: a.id, Err: f.err}
		}
		if a.clip() {
			sub := filepath.Join(dir, fmt.Sprintf("frames-%02d", i+1))
			if err := os.Mkdir(sub, 0o700); err != nil {
				return Sheet{}, err
			}
			stills, err := s.media.Frames(ctx, f.path, sub, frames, side)
			if err != nil {
				return Sheet{}, &FileError{File: a.id, Err: err}
			}
			for _, st := range stills {
				at := math.Round(st.At*1000) / 1000
				cells = append(cells, media.Cell{Path: st.Path})
				out = append(out, SheetCell{File: a.id, Result: a.result, At: &at})
			}
		} else {
			cell := filepath.Join(dir, fmt.Sprintf("cell-%02d.png", i+1))
			if _, _, err := s.media.Fit(ctx, f.path, cell, side); err != nil {
				return Sheet{}, &FileError{File: a.id, Err: err}
			}
			cells = append(cells, media.Cell{Path: cell})
			out = append(out, SheetCell{File: a.id, Result: a.result})
		}
		// A clip may be large: only its frames stay for the sheet.
		_ = os.Remove(f.path)
		<-room
	}
	for i := range out {
		out[i].N = i + 1
	}
	path := filepath.Join(dir, "sheet.jpg")
	l, err := media.Sheet(cells, side, path)
	if err != nil {
		return Sheet{}, err
	}
	a := Asset{
		UserID: userID, Kind: "sheet", Key: s.cfg.Prefix + "sheet/" + random() + ".jpg",
		ContentType: "image/jpeg", Width: l.Width, Height: l.Height,
	}
	if err := s.putFile(ctx, &a, path); err != nil {
		return Sheet{}, err
	}
	s.sheetStage("kept")
	ids := make([]int64, len(srcs))
	for i, src := range srcs {
		ids[i] = src.id
	}
	cellsJSON, err := json.Marshal(out)
	if err != nil {
		return Sheet{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var held, distinct int
		if err := tx.QueryRow(ctx, `
			SELECT count(*), cardinality(ARRAY(SELECT DISTINCT unnest($1::bigint[]))) FROM (
			  SELECT id FROM asset WHERE id = ANY($1) AND user_id = $2 ORDER BY id FOR SHARE) f`,
			ids, userID).Scan(&held, &distinct); err != nil {
			return err
		}
		if held != distinct {
			return ErrNotFound
		}
		s.sheetStage("locked")
		err := tx.QueryRow(ctx, `
			INSERT INTO asset (user_id, kind, object_key, content_type, bytes, width, height, sha256,
			                   sheet_of, sheet_key, sheet_cells, sheet_used_at)
			VALUES ($1, 'sheet', $2, $3, $4, $5, $6, $7, $8, $9, $10, now())
			ON CONFLICT (user_id, sheet_key) WHERE sheet_key IS NOT NULL DO NOTHING
			RETURNING id, created_at`,
			userID, a.Key, a.ContentType, a.Bytes, a.Width, a.Height, a.SHA256, ids, key, cellsJSON).Scan(&a.ID, &a.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSheetTaken
		}
		return err
	})
	if err != nil {
		// No row names the object: take it back rather than leave it.
		if derr := s.bucket.Delete(context.WithoutCancel(ctx), a.Key); derr != nil {
			s.log.Error("a sheet's object outlived its row", "key", a.Key, "error", derr)
		}
		if errors.Is(err, errSheetTaken) {
			if sh, ok, ferr := s.findSheet(ctx, userID, key); ferr != nil || ok {
				return sh, ferr
			}
		}
		if errors.Is(err, ErrNotFound) {
			return Sheet{}, err
		}
		return Sheet{}, fmt.Errorf("record the sheet: %w", err)
	}
	s.checkBucket(ctx)
	url, err := s.view(a.Key, "")
	if err != nil {
		return Sheet{}, err
	}
	return Sheet{Asset: a, URL: url, Cells: out, Made: true}, nil
}

// sheetStage calls the tests' hook, when there is one, as a drawing passes
// stage: "kept" once the object is in the bucket, "locked" once the files
// it shows are held for the row.
func (s *Store) sheetStage(stage string) {
	if s.sheetHook != nil {
		s.sheetHook(stage)
	}
}

// dropSheets deletes the person's sheets that show any of ids, each object
// before its row. A file is deleted after its sheets, so a failure keeps
// the file and the delete can be made again.
func (s *Store) dropSheets(ctx context.Context, userID int64, ids ...int64) error {
	rows, err := s.pool.Query(ctx, `
		SELECT id, object_key FROM asset
		WHERE user_id = $1 AND kind = 'sheet' AND sheet_of IS NOT NULL AND sheet_of && $2::bigint[]
		ORDER BY id`, userID, ids)
	if err != nil {
		return err
	}
	type sheet struct {
		id  int64
		key string
	}
	sheets, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sheet, error) {
		var sh sheet
		return sh, r.Scan(&sh.id, &sh.key)
	})
	if err != nil {
		return err
	}
	for _, sh := range sheets {
		if err := s.bucket.Delete(ctx, sh.key); err != nil {
			return fmt.Errorf("delete the sheet %d: %w", sh.id, err)
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM asset WHERE id = $1 AND kind = 'sheet'`, sh.id); err != nil {
			return err
		}
	}
	return nil
}

// sheetSwept is what makes a sheet go in the sweep: nobody asked for it in
// $1 seconds and no job takes it as an input, as an upload a job takes
// stays; or a file it shows is no longer there, deleted by a release that
// knows no sheets or after a dropSheets that failed.
const sheetSwept = `s.kind = 'sheet' AND (
	(s.sheet_used_at <= now() - make_interval(secs => $1)
	 AND NOT EXISTS (SELECT 1 FROM job_input i WHERE i.asset_id = s.id))
	OR EXISTS (SELECT 1 FROM unnest(s.sheet_of) f(id) WHERE NOT EXISTS (SELECT 1 FROM asset a WHERE a.id = f.id)))`

// SweepSheets deletes the sheets sheetSwept names, age being SheetTTL in
// production, each object before its row and under the row's lock, so a
// request finding the sheet at that moment either keeps it first or draws
// it again. The rows are every stack's, so production sweeps them. It
// returns how many went.
func (s *Store) SweepSheets(ctx context.Context, age time.Duration) (int, error) {
	n := 0
	var after int64
	for {
		rows, err := s.pool.Query(ctx, `
			SELECT s.id FROM asset s WHERE `+sheetSwept+` AND s.id > $2
			ORDER BY s.id LIMIT $3`, age.Seconds(), after, sweepBatch)
		if err != nil {
			return n, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return n, err
		}
		for _, id := range ids {
			gone, err := s.sweepSheet(ctx, id, age)
			if err != nil {
				return n, err
			}
			if gone {
				n++
			}
		}
		if len(ids) < sweepBatch {
			break
		}
		after = ids[len(ids)-1]
	}
	return n, nil
}

func (s *Store) sweepSheet(ctx context.Context, id int64, age time.Duration) (bool, error) {
	var gone bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var key string
		err := tx.QueryRow(ctx, `
			SELECT s.object_key FROM asset s WHERE `+sheetSwept+` AND s.id = $2
			FOR UPDATE SKIP LOCKED`, age.Seconds(), id).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.bucket.Delete(ctx, key); err != nil {
			return fmt.Errorf("delete the sheet %d: %w", id, err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM asset WHERE id = $1`, id); err != nil {
			return err
		}
		gone = true
		return nil
	})
	return gone, err
}

// SweepStraySheets deletes the objects under the stack's own sheet/ that
// no row named at this sweep or the one before: what a drawing that
// stopped between its object and its row left. A drawing writes its
// object a moment before its row, so one sweep may find a sheet on its
// way. Every stack sweeps its own prefix. It returns how many went.
func (s *Store) SweepStraySheets(ctx context.Context) (int, error) {
	keys, err := s.bucket.List(ctx, s.cfg.Prefix+"sheet/")
	if err != nil {
		return 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT object_key FROM asset WHERE object_key = ANY($1)`, keys)
	if err != nil {
		return 0, err
	}
	named, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	known := make(map[string]bool, len(named))
	for _, k := range named {
		known[k] = true
	}
	s.strayMu.Lock()
	defer s.strayMu.Unlock()
	next := map[string]bool{}
	n := 0
	for _, k := range keys {
		switch {
		case known[k]:
		case s.strays[k]:
			if err := s.bucket.Delete(ctx, k); err != nil {
				return n, fmt.Errorf("delete the stray sheet %s: %w", k, err)
			}
			n++
		default:
			next[k] = true
		}
	}
	s.strays = next
	return n, nil
}

// flights are the sheets being drawn, by the person and the sheet's key,
// so a request for a sheet that is being drawn waits for it. log hears of
// a drawing that panicked.
type flights struct {
	mu  sync.Mutex
	m   map[string]*flight
	log *slog.Logger
}

type flight struct {
	done  chan struct{}
	sheet Sheet
	err   error
}

// do waits, within ctx, for the sheet of key: the drawing of it under
// way, or one that draw makes on bg. The drawing does not end with ctx:
// the request is told ErrStillDrawing, and the same request later joins
// the drawing or finds its sheet. The sheet a waiter gets was not made for
// it. A drawing canceled, its client gone before it began or framy
// stopping, says nothing of a waiter whose client is still there: the
// waiter draws the sheet itself, while framy runs. Any other failure, a
// drawing out of time included, is the waiter's too.
func (f *flights) do(ctx, bg context.Context, key string, draw func(bg context.Context) (Sheet, error)) (Sheet, error) {
	for {
		f.mu.Lock()
		c, waiter := f.m[key]
		if !waiter {
			if f.m == nil {
				f.m = map[string]*flight{}
			}
			c = &flight{done: make(chan struct{}), err: errDrawingPanicked}
			f.m[key] = c
			go f.draw(bg, key, c, draw)
		}
		f.mu.Unlock()
		select {
		case <-c.done:
		case <-ctx.Done():
			return Sheet{}, ErrStillDrawing
		}
		if !waiter {
			return c.sheet, c.err
		}
		if errors.Is(c.err, context.Canceled) && ctx.Err() == nil && bg.Err() == nil {
			continue
		}
		sh := c.sheet
		sh.Made = false
		return sh, c.err
	}
}

// draw runs the drawing of key in c, and frees the key once it ends.
func (f *flights) draw(bg context.Context, key string, c *flight, draw func(context.Context) (Sheet, error)) {
	defer func() {
		if r := recover(); r != nil && f.log != nil {
			f.log.Error("drawing a contact sheet panicked", "panic", r, "stack", string(debug.Stack()))
		}
		f.mu.Lock()
		delete(f.m, key)
		f.mu.Unlock()
		close(c.done)
	}()
	c.sheet, c.err = draw(bg)
}
