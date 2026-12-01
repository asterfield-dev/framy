// SPDX-License-Identifier: Apache-2.0
package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/asterfield-dev/framy/internal/media"
)

// Contact sheets (docs/agents.md, Sheets): one JPEG of numbered cells, the
// frames of a clip or the pictures of a run, kept as a file of the person's
// of kind sheet. It is linked, counted in their storage and deleted with
// them, as every file is, and also with any file it shows: a picture the
// person deleted does not stay behind in a sheet. The same request finds
// the sheet made before by sheet_key instead of drawing it again.

// sheetVersion names how sheets are drawn. A change to the drawing changes
// it, so a request draws the new sheet instead of finding one of the old.
const sheetVersion = "framy sheet 1"

var (
	// ErrRunActive: the run has not finished, so it has no results yet.
	ErrRunActive = errors.New("the run has not finished")
	// ErrNoResults: the run ended without a file.
	ErrNoResults = errors.New("the run made no files")
	// ErrNoPicture: a sound, which a sheet cannot show, or a sheet.
	ErrNoPicture = errors.New("the file has no picture a sheet shows")
	// ErrTooManyCells: more files than a sheet has cells.
	ErrTooManyCells = fmt.Errorf("a sheet holds at most %d cells", media.MaxSheetCells)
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
// and cells of Side px on their long side. A run is one job, or every job
// of the batch the job is part of (POST /api/batches), as the agent API's
// POST runs makes one of several jobs when a model makes one result a call.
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
	result           int
}

func (a sheetSource) clip() bool { return strings.HasPrefix(a.ctype, "video/") }

// Sheet finds or draws the sheet req asks for. A run or a file that is not
// the person's is ErrNotFound, as one that does not exist. Drawing waits
// for gate, when there is one; a request for a sheet that another request
// is drawing waits for that one instead of drawing it twice. ctx bounds the
// drawing: the caller lets it go on when its own client leaves, so asking
// again finds the sheet.
func (s *Store) Sheet(ctx context.Context, userID int64, req SheetRequest, gate Gate) (Sheet, error) {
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
	return s.drawing.do(ctx, fmt.Sprintf("%d/%x", userID, key), func() (Sheet, error) {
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
		return s.drawSheet(ctx, userID, srcs, frames, req.Side, key)
	})
}

// sheetSources are the files req names, in order, and the run's id, its
// first job's, whichever of its jobs req names: a run's results, or the
// files given. Every one must be the person's.
func (s *Store) sheetSources(ctx context.Context, userID int64, req SheetRequest) ([]sheetSource, int64, error) {
	switch {
	case req.Run > 0 && len(req.Files) == 0:
		return s.runResults(ctx, userID, req.Run)
	case req.Run == 0 && len(req.Files) > 0 && len(req.Files) <= media.MaxSheetCells:
		rows, err := s.pool.Query(ctx, `
			SELECT u.id, a.kind, a.object_key, a.content_type, COALESCE(a.width, 0), COALESCE(a.height, 0)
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

// runResults are every result of the person's run, numbered from 1: of
// the job, or of every job of its batch that is not deleted, in the order
// the jobs and their results were made; and the run's id, its first job's.
// A run a job of which is still on its way is ErrRunActive: its sheet
// would lack what that job makes.
func (s *Store) runResults(ctx context.Context, userID, run int64) ([]sheetSource, int64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT j.id, j.status FROM job j
		WHERE j.user_id = $1 AND j.deleted_at IS NULL AND (j.id = $2 OR j.batch = (
		  SELECT b.batch FROM job b WHERE b.id = $2 AND b.user_id = $1 AND b.deleted_at IS NULL))`, userID, run)
	if err != nil {
		return nil, 0, err
	}
	type job struct {
		id     int64
		status string
	}
	jobs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (job, error) {
		var j job
		return j, r.Scan(&j.id, &j.status)
	})
	if err != nil {
		return nil, 0, err
	}
	if !slices.ContainsFunc(jobs, func(j job) bool { return j.id == run }) {
		return nil, 0, ErrNotFound
	}
	ids := make([]int64, len(jobs))
	for i, j := range jobs {
		if j.status == "draft" || j.status == "queued" || j.status == "running" {
			return nil, 0, ErrRunActive
		}
		ids[i] = j.id
	}
	rows, err = s.pool.Query(ctx, `
		SELECT id, kind, object_key, content_type, COALESCE(width, 0), COALESCE(height, 0)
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
	return srcs, slices.Min(ids), checkSources(srcs)
}

func collectSources(rows pgx.Rows) ([]sheetSource, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (sheetSource, error) {
		var a sheetSource
		return a, r.Scan(&a.id, &a.kind, &a.key, &a.ctype, &a.width, &a.height)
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

// findSheet is the person's sheet made for key, if there is one.
func (s *Store) findSheet(ctx context.Context, userID int64, key []byte) (Sheet, bool, error) {
	sh := Sheet{Asset: Asset{UserID: userID, Kind: "sheet"}}
	var cells []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, object_key, content_type, bytes, COALESCE(width, 0), COALESCE(height, 0), sha256, created_at, sheet_cells
		FROM asset WHERE user_id = $1 AND sheet_key = $2`, userID, key).Scan(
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

// drawSheet draws the sheet of srcs and keeps it, the object before the
// row. The row goes in under a share lock of every file it shows, so a
// file deleted meanwhile either waits for the sheet and takes it along, or
// is gone first and the sheet is not kept.
func (s *Store) drawSheet(ctx context.Context, userID int64, srcs []sheetSource, frames, side int, key []byte) (Sheet, error) {
	dir, done, err := s.work.Dir("sheet")
	if err != nil {
		return Sheet{}, err
	}
	defer done()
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
		src := filepath.Join(dir, fmt.Sprintf("file-%02d", i+1))
		if err := s.fetchObject(ctx, a.key, src, s.cfg.MaxResult); err != nil {
			if errors.Is(err, ErrNoUpload) {
				return Sheet{}, ErrNotFound
			}
			return Sheet{}, &FileError{File: a.id, Err: err}
		}
		if a.clip() {
			sub := filepath.Join(dir, fmt.Sprintf("frames-%02d", i+1))
			if err := os.Mkdir(sub, 0o700); err != nil {
				return Sheet{}, err
			}
			stills, err := s.media.Frames(ctx, src, sub, frames, side)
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
			if _, _, err := s.media.Fit(ctx, src, cell, side); err != nil {
				return Sheet{}, &FileError{File: a.id, Err: err}
			}
			cells = append(cells, media.Cell{Path: cell})
			out = append(out, SheetCell{File: a.id, Result: a.result})
		}
		// A clip may be large: only its frames stay for the sheet.
		_ = os.Remove(src)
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
	ids := make([]int64, len(srcs))
	for i, src := range srcs {
		ids[i] = src.id
	}
	cellsJSON, err := json.Marshal(out)
	if err != nil {
		return Sheet{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		distinct := slices.Compact(slices.Sorted(slices.Values(ids)))
		var held int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM (SELECT id FROM asset WHERE id = ANY($1) AND user_id = $2 ORDER BY id FOR SHARE) f`,
			distinct, userID).Scan(&held); err != nil {
			return err
		}
		if held != len(distinct) {
			return ErrNotFound
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO asset (user_id, kind, object_key, content_type, bytes, width, height, sha256, sheet_of, sheet_key, sheet_cells)
			VALUES ($1, 'sheet', $2, $3, $4, $5, $6, $7, $8, $9, $10)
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

// flights are the sheets being drawn, by the person and the sheet's key,
// so a request for a sheet that is being drawn waits for it.
type flights struct {
	mu sync.Mutex
	m  map[string]*flight
}

type flight struct {
	done  chan struct{}
	sheet Sheet
	err   error
}

// do runs draw unless a drawing of key is under way, and then waits for
// that one, or for ctx. The sheet a waiter gets was not made for it.
func (f *flights) do(ctx context.Context, key string, draw func() (Sheet, error)) (Sheet, error) {
	f.mu.Lock()
	if c, ok := f.m[key]; ok {
		f.mu.Unlock()
		select {
		case <-c.done:
			sh := c.sheet
			sh.Made = false
			return sh, c.err
		case <-ctx.Done():
			return Sheet{}, ctx.Err()
		}
	}
	if f.m == nil {
		f.m = map[string]*flight{}
	}
	c := &flight{done: make(chan struct{})}
	f.m[key] = c
	f.mu.Unlock()
	c.sheet, c.err = draw()
	f.mu.Lock()
	delete(f.m, key)
	f.mu.Unlock()
	close(c.done)
	return c.sheet, c.err
}
