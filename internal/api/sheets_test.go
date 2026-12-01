// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/media"
	"github.com/asterfield-dev/framy/internal/storage"
)

const sheetsPath = "/api/agent/v1/sheets"

// fakeSheets answers sheets from memory, drawing on bg as the store does
// and waiting for it within ctx. A test sets err for what the next sheet
// runs into, and hold to keep it drawing until hold is closed.
type fakeSheets struct {
	mu    sync.Mutex
	err   error
	hold  chan struct{}
	made  bool
	asked []sheetCall
	// ended gets the drawing's context error once a held sheet is done.
	ended chan error
}

type sheetCall struct {
	user int64
	req  storage.SheetRequest
}

func (f *fakeSheets) Sheet(ctx, bg context.Context, userID int64, req storage.SheetRequest, gate storage.Gate) (storage.Sheet, error) {
	f.mu.Lock()
	f.asked = append(f.asked, sheetCall{userID, req})
	err, hold, made, ended := f.err, f.hold, f.made, f.ended
	f.mu.Unlock()
	if err != nil {
		return storage.Sheet{}, err
	}
	drawn := make(chan error, 1)
	go func() {
		release, err := gate(bg)
		if err != nil {
			drawn <- err
			return
		}
		defer release()
		if hold != nil {
			<-hold
			if ended != nil {
				ended <- bg.Err()
			}
		}
		drawn <- nil
	}()
	select {
	case err := <-drawn:
		if err != nil {
			return storage.Sheet{}, err
		}
	case <-ctx.Done():
		return storage.Sheet{}, storage.ErrStillDrawing
	}
	at := 1.25
	return storage.Sheet{
		Asset: storage.Asset{ID: 900, Kind: "sheet", ContentType: "image/jpeg", Bytes: 81234, Width: 645, Height: 365},
		URL:   "https://bucket.example/u/1001/sheet/x.jpg?X-Amz-Signature=secret",
		Cells: []storage.SheetCell{
			{N: 1, File: 70, Result: 1, At: new(float64)},
			{N: 2, File: 70, Result: 1, At: &at},
			{N: 3, File: 71, Result: 2},
		},
		Made: made,
	}, nil
}

func (f *fakeSheets) set(err error, made bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err, f.made = err, made
}

func (f *fakeSheets) calls() []sheetCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sheetCall(nil), f.asked...)
}

func sheetRig(t *testing.T, cfg func(*Config)) (*rig, *fakeSheets) {
	t.Helper()
	f := &fakeSheets{made: true}
	return newRig(t, func(o *rigOptions) {
		o.cfg = func(c *Config) {
			c.Sheets = f
			if cfg != nil {
				cfg(c)
			}
		}
	}), f
}

func TestTheContractAndTheDrawingHoldAsManyCells(t *testing.T) {
	if media.MaxSheetCells != agentapi.SheetCellsMax || agentapi.SheetFramesMax > media.MaxSheetCells {
		t.Errorf("media draws %d cells, the contract promises %d and frames up to %d",
			media.MaxSheetCells, agentapi.SheetCellsMax, agentapi.SheetFramesMax)
	}
}

func TestASheetIsDrawnOnceAndThenFound(t *testing.T) {
	r, f := sheetRig(t, nil)
	resp := r.post(alice, sheetsPath, "", `{"run":812}`)
	m := jsonOf(t, resp)
	file, _ := m["file"].(map[string]any)
	cells, _ := m["cells"].([]any)
	if resp.StatusCode != http.StatusCreated || file["id"] != 900.0 || file["content_type"] != "image/jpeg" ||
		file["width"] != 645.0 || !strings.HasPrefix(file["url"].(string), "https://bucket.example/") || len(cells) != 3 {
		t.Fatalf("%d %v", resp.StatusCode, m)
	}
	first, second, third := cells[0].(map[string]any), cells[1].(map[string]any), cells[2].(map[string]any)
	if first["n"] != 1.0 || first["file"] != 70.0 || first["result"] != 1.0 || first["at"] != 0.0 {
		t.Errorf("the first cell: %v", first)
	}
	if second["at"] != 1.25 || third["result"] != 2.0 {
		t.Errorf("cells: %v %v", second, third)
	}
	if _, ok := third["at"]; ok {
		t.Errorf("a picture's cell has a time: %v", third)
	}
	c := f.calls()
	if len(c) != 1 || c[0].user != alice || c[0].req.Run != 812 || c[0].req.Files != nil ||
		c[0].req.Frames != agentapi.SheetFramesDefault || c[0].req.Side != 320 {
		t.Errorf("asked %+v", c)
	}

	f.set(nil, false)
	if resp := r.post(alice, sheetsPath, "", `{"run":812}`); resp.StatusCode != http.StatusOK {
		t.Errorf("found again: %d %v", resp.StatusCode, jsonOf(t, resp))
	}
}

func TestADensityIsTheSideOfACell(t *testing.T) {
	r, f := sheetRig(t, nil)
	for _, c := range []struct {
		body   string
		frames int
		side   int
		files  []int64
	}{
		{`{"files":[71,70],"density":"low"}`, 9, 192, []int64{71, 70}},
		{`{"files":[70],"frames":4,"density":"mid"}`, 4, 320, []int64{70}},
		{`{"run":5,"frames":36,"density":"high"}`, 36, 512, nil},
	} {
		before := len(f.calls())
		if resp := r.post(alice, sheetsPath, "", c.body); resp.StatusCode != http.StatusCreated {
			t.Errorf("%s: %d %v", c.body, resp.StatusCode, jsonOf(t, resp))
			continue
		}
		got := f.calls()[before].req
		if got.Frames != c.frames || got.Side != c.side || len(got.Files) != len(c.files) {
			t.Errorf("%s: asked %+v", c.body, got)
		}
		for i := range c.files {
			if got.Files[i] != c.files[i] {
				t.Errorf("%s: files %v", c.body, got.Files)
			}
		}
	}
}

func TestABadSheetRequestReachesNoStore(t *testing.T) {
	r, f := sheetRig(t, nil)
	many := "[" + strings.TrimSuffix(strings.Repeat("1,", 37), ",") + "]"
	for _, c := range []struct {
		body, code, field string
	}{
		{`{}`, "bad_request", ""},
		{`{"run":5,"files":[70]}`, "bad_request", ""},
		{`{"run":-5}`, "bad_request", "run"},
		{`{"files":[0]}`, "bad_request", "files"},
		{`{"files":[70,70]}`, "bad_request", "files"},
		{`{"files":` + many + `}`, "bad_request", "files"},
		{`{"run":5,"frames":3}`, "bad_value", "frames"},
		{`{"run":5,"frames":37}`, "bad_value", "frames"},
		{`{"run":5,"frames":-1}`, "bad_value", "frames"},
		{`{"run":5,"density":"huge"}`, "bad_value", "density"},
		{`{"run":5,"size":512}`, "bad_request", ""},
		{`{"run":"5"}`, "bad_request", ""},
	} {
		resp := r.post(alice, sheetsPath, "", c.body)
		m := jsonOf(t, resp)
		if resp.StatusCode != http.StatusBadRequest || m["error"] != c.code || (c.field != "" && m["field"] != c.field) {
			t.Errorf("%s: %d %v", c.body, resp.StatusCode, m)
		}
		switch {
		case c.field == "density":
			if allowed, _ := m["allowed"].([]any); len(allowed) != 3 {
				t.Errorf("%s: allowed %v", c.body, m["allowed"])
			}
		case c.field == "frames":
			if m["min"] != 4.0 || m["max"] != 36.0 {
				t.Errorf("%s: the range %v to %v", c.body, m["min"], m["max"])
			}
		}
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("a bad request reached the store %d times", n)
	}
	if resp := r.post(0, sheetsPath, "", `{"run":5}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("nobody: %d", resp.StatusCode)
	}
}

func TestWhatASheetRunsIntoIsAnswered(t *testing.T) {
	r, f := sheetRig(t, nil)
	for _, c := range []struct {
		name   string
		err    error
		status int
		code   string
		file   float64
	}{
		{"somebody else's", storage.ErrNotFound, http.StatusNotFound, "not_found", 0},
		{"still running", storage.ErrRunActive, http.StatusConflict, "job_active", 0},
		{"no results", storage.ErrNoResults, http.StatusUnprocessableEntity, "no_results", 0},
		{"a sound", &storage.FileError{File: 72, Err: storage.ErrNoPicture}, http.StatusUnprocessableEntity, "unsupported_type", 72},
		{"too many", storage.ErrTooManyCells, http.StatusBadRequest, "bad_request", 0},
		{"unreadable", &storage.FileError{File: 73, Err: media.ErrUnreadableVideo}, http.StatusUnprocessableEntity, "unreadable", 73},
		{"too many pixels", &storage.FileError{File: 74, Err: media.ErrTooLarge}, http.StatusRequestEntityTooLarge, "picture_too_large", 74},
		{"too big", &storage.FileError{File: 76, Err: storage.ErrTooBig}, http.StatusRequestEntityTooLarge, "too_large", 76},
		{"too long", context.DeadlineExceeded, http.StatusServiceUnavailable, "busy", 0},
		{"still drawn", storage.ErrStillDrawing, http.StatusServiceUnavailable, "busy", 0},
		// ffmpeg out of time on a file: busy, not unreadable.
		{"a slow file", &storage.FileError{File: 77, Err: fmt.Errorf("ffmpeg: %w", context.DeadlineExceeded)}, http.StatusServiceUnavailable, "busy", 77},
		{"broken", &storage.FileError{File: 75, Err: errors.New("the bucket said no")}, http.StatusInternalServerError, "internal", 0},
	} {
		f.set(c.err, true)
		resp := r.post(alice, sheetsPath, "", `{"run":5}`)
		m := jsonOf(t, resp)
		if resp.StatusCode != c.status || m["error"] != c.code {
			t.Errorf("%s: %d %v", c.name, resp.StatusCode, m)
		}
		if file, _ := m["file"].(float64); file != c.file {
			t.Errorf("%s: names file %v", c.name, m["file"])
		}
	}
}

func TestNoSheetsWithoutStorage(t *testing.T) {
	r := newRig(t)
	resp := r.post(alice, sheetsPath, "", `{"run":5}`)
	if m := jsonOf(t, resp); resp.StatusCode != http.StatusServiceUnavailable || m["error"] != "storage_unavailable" {
		t.Errorf("%d %v", resp.StatusCode, m)
	}
}

// A sheet waits for a slot clips are worked in, and is sent away when none
// frees in time.
func TestASheetWaitsForAClipSlot(t *testing.T) {
	r, f := sheetRig(t, func(c *Config) { c.VideoSlots, c.UploadWait = 1, 100*time.Millisecond })
	r.api.videos.slots <- struct{}{}
	before := busyCount(t, fullClipSlots)
	resp := r.post(alice, sheetsPath, "", `{"run":5}`)
	if m := jsonOf(t, resp); resp.StatusCode != http.StatusServiceUnavailable || m["error"] != "busy" || resp.Header.Get("Retry-After") == "" {
		t.Errorf("every slot taken: %d %v", resp.StatusCode, m)
	}
	if busyCount(t, fullClipSlots) != before+1 {
		t.Error("the full slots were not counted")
	}
	<-r.api.videos.slots
	if resp := r.post(alice, sheetsPath, "", `{"run":5}`); resp.StatusCode != http.StatusCreated {
		t.Errorf("a slot free: %d", resp.StatusCode)
	}
	if len(f.calls()) != 2 {
		t.Errorf("calls: %+v", f.calls())
	}
}

// A client that leaves while its sheet is drawn does not stop it: asking
// again finds the sheet kept.
func TestASheetOutlivesItsClient(t *testing.T) {
	r, f := sheetRig(t, nil)
	f.hold, f.ended = make(chan struct{}), make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.srv.URL+sheetsPath, strings.NewReader(`{"run":5}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Test-User", "1001")
	req.Header.Set("Content-Type", "application/json")
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("answered %d while the sheet was held", resp.StatusCode)
	}
	close(f.hold)
	select {
	case err := <-f.ended:
		if err != nil {
			t.Errorf("the drawing ended with its client: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the drawing never ended")
	}
}

// A sheet whose drawing outlasts SheetWait is answered 503 busy within it,
// to be asked for again in 15 s, while the drawing goes on.
func TestASheetIsAnsweredBeforeItsDrawingEnds(t *testing.T) {
	r, f := sheetRig(t, func(c *Config) { c.SheetWait = 200 * time.Millisecond })
	f.hold, f.ended = make(chan struct{}), make(chan error, 1)
	start := time.Now()
	resp := r.post(alice, sheetsPath, "", `{"run":5}`)
	if m := jsonOf(t, resp); resp.StatusCode != http.StatusServiceUnavailable || m["error"] != "busy" ||
		resp.Header.Get("Retry-After") != "15" {
		t.Errorf("%d %v, Retry-After %q", resp.StatusCode, m, resp.Header.Get("Retry-After"))
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("answered after %v", took)
	}
	close(f.hold)
	select {
	case err := <-f.ended:
		if err != nil {
			t.Errorf("the drawing ended with the answer: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the drawing never ended")
	}
}
