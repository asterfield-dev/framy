// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/media"
	"github.com/asterfield-dev/framy/internal/storage"
)

// Sheets draws contact sheets of a person's runs and files: storage.Store.
// The drawing runs on bg; ctx bounds the wait for it.
type Sheets interface {
	Sheet(ctx, bg context.Context, userID int64, req storage.SheetRequest, gate storage.Gate) (storage.Sheet, error)
}

// sheetWait bounds the answer to a sheet request, the wait for a clip slot
// included: Cloudflare ends a request it has no answer to at about 100 s,
// and the agent's shell waits 120 s. A drawing that takes longer goes on,
// and the request is told to ask again (sheetStillDrawing).
const sheetWait = 90 * time.Second

// sheetStillDrawing is when to ask again for a sheet still being drawn.
const sheetStillDrawing = 15 * time.Second

// sheetSides is the long side of a cell, in px, at each density.
var sheetSides = map[string]int{
	agentapi.DensityLow:  192,
	agentapi.DensityMid:  320,
	agentapi.DensityHigh: 512,
}

// errClipSlots: every slot clips are worked in stayed taken while a sheet
// waited.
var errClipSlots = errors.New("every clip slot is taken")

// sheet answers POST /api/agent/v1/sheets: a contact sheet of a run's
// results or of files of the person's, drawn once and kept (docs/agents.md,
// Sheets). 201 when this request drew it, 200 when it was kept before.
func (a *API) sheet(w http.ResponseWriter, r *http.Request) {
	user, ok := a.person(w, r)
	if !ok {
		return
	}
	var body agentapi.SheetRequest
	if e := decodeSmall(r, &body); e != nil {
		e.write(w)
		return
	}
	req, e := sheetRequestOf(body)
	if e != nil {
		e.write(w)
		return
	}
	if a.cfg.Sheets == nil {
		storageDown(w)
		return
	}
	// The drawing runs apart from the request, bounded by the size of its
	// files, so asking again joins it or finds the sheet; the slot it waits
	// for is given up when the client leaves first. The request waits
	// SheetWait at most.
	ctx, cancel := context.WithTimeout(r.Context(), a.cfg.SheetWait)
	defer cancel()
	gate := func(ctx context.Context) (func(), error) { return a.clipSlot(ctx, r.Context()) }
	sh, err := a.cfg.Sheets.Sheet(ctx, a.bg, user, req, gate)
	if err != nil {
		if r.Context().Err() == nil {
			a.sheetFailed(r, err).write(w)
		}
		return
	}
	status := http.StatusOK
	if sh.Made {
		status = http.StatusCreated
	}
	writeJSON(w, status, sheetJSONOf(sh))
}

// sheetRequestOf checks body and fills its defaults.
func sheetRequestOf(body agentapi.SheetRequest) (storage.SheetRequest, *apiError) {
	req := storage.SheetRequest{Run: body.Run, Files: body.Files, Frames: body.Frames}
	switch {
	case body.Run < 0:
		return req, badRequest("run", "run is the id of a run of yours")
	case body.Run > 0 && len(body.Files) > 0:
		return req, badRequest("", "a sheet is of a run or of files, not both")
	case body.Run == 0 && len(body.Files) == 0:
		return req, badRequest("", "name a run, or the files to show")
	case len(body.Files) > agentapi.SheetCellsMax:
		return req, badRequest("files", fmt.Sprintf("a sheet shows at most %d files", agentapi.SheetCellsMax))
	}
	seen := make(map[int64]bool, len(body.Files))
	for _, id := range body.Files {
		switch {
		case id <= 0:
			return req, badRequest("files", "files are ids of files of yours")
		case seen[id]:
			return req, badRequest("files", fmt.Sprintf("file %d is named twice", id))
		}
		seen[id] = true
	}
	if req.Frames == 0 {
		req.Frames = agentapi.SheetFramesDefault
	}
	if req.Frames < agentapi.SheetFramesMin || req.Frames > agentapi.SheetFramesMax {
		return req, newError(http.StatusBadRequest, agentapi.ErrBadValue,
			fmt.Sprintf("frames is from %d to %d", agentapi.SheetFramesMin, agentapi.SheetFramesMax)).
			with("field", "frames").with("min", agentapi.SheetFramesMin).with("max", agentapi.SheetFramesMax)
	}
	density := body.Density
	if density == "" {
		density = agentapi.DensityMid
	}
	side, ok := sheetSides[density]
	if !ok {
		return req, newError(http.StatusBadRequest, agentapi.ErrBadValue, "density is low, mid or high").
			with("field", "density").with("allowed", []string{agentapi.DensityLow, agentapi.DensityMid, agentapi.DensityHigh})
	}
	req.Side = side
	return req, nil
}

// clipSlot waits up to UploadWait for one of the slots clips are worked
// in, as a last frame does: storage.Gate. It gives up when the drawing's
// ctx ends or the client leaves.
func (a *API) clipSlot(ctx, client context.Context) (func(), error) {
	// A free slot and a client gone at once: the client wins.
	if err := client.Err(); err != nil {
		return nil, err
	}
	wait := time.NewTimer(a.cfg.UploadWait)
	defer wait.Stop()
	select {
	case a.videos.slots <- struct{}{}:
		return func() { <-a.videos.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-client.Done():
		return nil, client.Err()
	case <-wait.C:
		return nil, errClipSlots
	}
}

// sheetFailed is the answer to what drawing a sheet ran into.
func (a *API) sheetFailed(r *http.Request, err error) *apiError {
	var file *storage.FileError
	e := a.sheetError(r, err)
	if errors.As(err, &file) && e.status != http.StatusInternalServerError {
		e.with("file", file.File)
	}
	return e
}

func (a *API) sheetError(r *http.Request, err error) *apiError {
	switch {
	case errors.Is(err, errClipSlots):
		a.full(fullClipSlots)
		e := newError(http.StatusServiceUnavailable, codeBusy, "clips are being worked on; try again in a moment")
		e.retryAfter = 3 * time.Second
		return e
	case errors.Is(err, storage.ErrStillDrawing):
		e := newError(http.StatusServiceUnavailable, codeBusy, "the sheet is still being drawn; ask again with the same request, which costs nothing")
		e.retryAfter = sheetStillDrawing
		return e
	case errors.Is(err, context.Canceled):
		e := newError(http.StatusServiceUnavailable, codeShuttingDown, "framy restarted while the sheet was drawn; ask again")
		e.retryAfter = 10 * time.Second
		return e
	case errors.Is(err, context.DeadlineExceeded):
		// The drawing's time, or a subprocess's: a file that can be read
		// may go through when framy is less busy. A request answered this
		// way draws the sheet again.
		e := newError(http.StatusServiceUnavailable, codeBusy, "the sheet took too long; try again later, or with fewer files")
		e.retryAfter = 30 * time.Second
		return e
	case errors.Is(err, storage.ErrNotFound):
		return newError(http.StatusNotFound, codeNotFound, "no such run or file of yours")
	case errors.Is(err, storage.ErrRunActive):
		return newError(http.StatusConflict, codeJobActive, "the run has not finished; ask for its sheet once it has")
	case errors.Is(err, storage.ErrNoResults):
		return newError(http.StatusUnprocessableEntity, agentapi.ErrNoResults, "the run ended without a file to show")
	case errors.Is(err, storage.ErrNoPicture):
		return newError(http.StatusUnprocessableEntity, codeUnsupportedType, "a sheet shows pictures and clips, not sounds or other sheets")
	case errors.Is(err, storage.ErrTooManyCells):
		return badRequest("", fmt.Sprintf("a sheet shows at most %d files", agentapi.SheetCellsMax))
	case errors.Is(err, storage.ErrTooBig):
		return newError(http.StatusRequestEntityTooLarge, codeTooLarge, "the file is too big for a sheet")
	case errors.Is(err, media.ErrTooLarge):
		return newError(http.StatusRequestEntityTooLarge, codePictureTooLarge, "the picture has too many pixels; the limit is 64 megapixels")
	case errors.Is(err, media.ErrVideoTooLarge):
		return newError(http.StatusRequestEntityTooLarge, codeFrameTooLarge, "the clip's frames have too many pixels; the limit is 64 megapixels")
	case errors.Is(err, media.ErrUnsupported), errors.Is(err, media.ErrUnsupportedVideo):
		return newError(http.StatusUnprocessableEntity, codeUnsupportedType, "a sheet cannot show the file")
	case errors.Is(err, media.ErrUnreadable), errors.Is(err, media.ErrUnreadableVideo):
		return newError(http.StatusUnprocessableEntity, codeUnreadable, "the file cannot be read")
	}
	return a.internalError(r, err)
}

func sheetJSONOf(sh storage.Sheet) agentapi.Sheet {
	out := agentapi.Sheet{
		File: agentapi.File{
			ID: sh.Asset.ID, ContentType: sh.Asset.ContentType, Bytes: sh.Asset.Bytes,
			Width: sh.Asset.Width, Height: sh.Asset.Height, URL: sh.URL,
		},
		Cells: make([]agentapi.SheetCell, len(sh.Cells)),
	}
	for i, c := range sh.Cells {
		out.Cells[i] = agentapi.SheetCell{N: c.N, File: c.File, Result: c.Result, At: c.At}
	}
	return out
}
