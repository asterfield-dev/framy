// SPDX-License-Identifier: Apache-2.0
package storage

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestASheetsTimeGrowsWithItsFiles(t *testing.T) {
	for _, c := range []struct {
		name string
		srcs []sheetSource
		want time.Duration
	}{
		{"nothing to read", nil, time.Minute},
		{"100 MiB", []sheetSource{{ctype: "image/png", bytes: 60 << 20}, {ctype: "video/mp4", bytes: 40 << 20}}, time.Minute + 200*time.Second},
		{"an SVG is not read", []sheetSource{{ctype: svgType, bytes: 500 << 20}}, time.Minute},
		{"36 large pictures", []sheetSource{{ctype: "image/png", bytes: 36 * 30 << 20}}, SheetTimeLimit},
	} {
		if got := sheetBudget(c.srcs); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// startDrawing begins a drawing of key that ends with what end sends, and
// returns once it is under way.
func startDrawing(f *flights, key string, end chan error) chan error {
	started, out := make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := f.do(context.Background(), context.Background(), key, func(context.Context) (Sheet, error) {
			close(started)
			if err := <-end; err != nil {
				if err.Error() == "panic" {
					panic("the drawing broke")
				}
				return Sheet{}, err
			}
			return Sheet{Made: true}, nil
		})
		out <- err
	}()
	<-started
	return out
}

// wait asks for key while a drawing of it is under way, and returns what
// it gets once the drawing ends; draws counts the drawings it made itself.
func wait(f *flights, ctx, bg context.Context, key string, draws *atomic.Int32) chan error {
	out := make(chan error, 1)
	go func() {
		sh, err := f.do(ctx, bg, key, func(context.Context) (Sheet, error) {
			draws.Add(1)
			return Sheet{Made: true}, nil
		})
		if err == nil && sh.Made != (draws.Load() > 0) {
			err = fmt.Errorf("drew %d, and was told made %v", draws.Load(), sh.Made)
		}
		out <- err
	}()
	// The waiter is in before the drawing ends.
	time.Sleep(50 * time.Millisecond)
	return out
}

func TestAWaiterGetsTheDrawingsSheetOrDrawsItself(t *testing.T) {
	var f flights
	bg := context.Background()
	// The drawing made the sheet: the waiter gets it, drawn once.
	end := make(chan error)
	leader := startDrawing(&f, "a", end)
	var draws atomic.Int32
	waiter := wait(&f, bg, bg, "a", &draws)
	end <- nil
	if err := <-leader; err != nil {
		t.Fatal(err)
	}
	if err := <-waiter; err != nil || draws.Load() != 0 {
		t.Errorf("waiter: %v, drew %d", err, draws.Load())
	}

	// The drawing was canceled, its client gone at the gate: the waiter
	// draws.
	leader = startDrawing(&f, "b", end)
	waiter = wait(&f, bg, bg, "b", &draws)
	end <- context.Canceled
	<-leader
	if err := <-waiter; err != nil || draws.Load() != 1 {
		t.Errorf("after a drawing whose client left: %v, drew %d", err, draws.Load())
	}

	// The drawing ran out of time: the waiter is told so, and does not
	// draw the slow sheet again.
	draws.Store(0)
	leader = startDrawing(&f, "c", end)
	waiter = wait(&f, bg, bg, "c", &draws)
	end <- fmt.Errorf("ffmpeg: %w", context.DeadlineExceeded)
	<-leader
	if err := <-waiter; !errors.Is(err, context.DeadlineExceeded) || draws.Load() != 0 {
		t.Errorf("after a drawing out of time: %v, drew %d", err, draws.Load())
	}

	// The file could not be read: the waiter is told so, as the drawing was.
	unreadable := errors.New("the file cannot be read")
	leader = startDrawing(&f, "d", end)
	waiter = wait(&f, bg, bg, "d", &draws)
	end <- unreadable
	<-leader
	if err := <-waiter; !errors.Is(err, unreadable) || draws.Load() != 0 {
		t.Errorf("after a failed drawing: %v, drew %d", err, draws.Load())
	}

	// framy stopping cancels the drawing: the waiter does not draw.
	stopping, stop := context.WithCancel(bg)
	stop()
	leader = startDrawing(&f, "e", end)
	waiter = wait(&f, bg, stopping, "e", &draws)
	end <- context.Canceled
	<-leader
	if err := <-waiter; !errors.Is(err, context.Canceled) || draws.Load() != 0 {
		t.Errorf("framy stopping: %v, drew %d", err, draws.Load())
	}

	// A drawing that panicked leaves its key free, and its waiters are told.
	leader = startDrawing(&f, "f", end)
	waiter = wait(&f, bg, bg, "f", &draws)
	end <- errors.New("panic")
	if err := <-leader; !errors.Is(err, errDrawingPanicked) {
		t.Errorf("the drawing: %v", err)
	}
	if err := <-waiter; !errors.Is(err, errDrawingPanicked) {
		t.Errorf("its waiter: %v", err)
	}
	if sh, err := f.do(bg, bg, "f", func(context.Context) (Sheet, error) { return Sheet{Made: true}, nil }); err != nil || !sh.Made {
		t.Errorf("after the panic: %+v, %v", sh, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.m) != 0 {
		t.Errorf("keys left: %v", f.m)
	}
}

// A request that stops waiting leaves the drawing going: the same request
// later joins it, and the sheet is drawn once.
func TestADrawingOutlivesTheWaitForIt(t *testing.T) {
	var f flights
	bg := context.Background()
	end, drawing := make(chan error), make(chan context.Context, 1)
	short, cancel := context.WithTimeout(bg, 50*time.Millisecond)
	defer cancel()
	_, err := f.do(short, bg, "a", func(ctx context.Context) (Sheet, error) {
		drawing <- ctx
		if err := <-end; err != nil {
			return Sheet{}, err
		}
		return Sheet{Made: true}, nil
	})
	if !errors.Is(err, ErrStillDrawing) {
		t.Fatalf("the first request: %v", err)
	}
	if ctx := <-drawing; ctx.Err() != nil {
		t.Fatalf("the drawing ended with the wait: %v", ctx.Err())
	}
	var draws atomic.Int32
	again := wait(&f, bg, bg, "a", &draws)
	end <- nil
	if err := <-again; err != nil || draws.Load() != 0 {
		t.Errorf("asked again: %v, drew %d", err, draws.Load())
	}
}
