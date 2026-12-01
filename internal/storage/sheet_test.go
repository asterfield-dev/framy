// SPDX-License-Identifier: Apache-2.0
package storage

import (
	"context"
	"errors"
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
		defer func() {
			if r := recover(); r != nil {
				out <- errors.New("panicked")
			}
		}()
		_, err := f.do(context.Background(), key, func() (Sheet, error) {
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
func wait(f *flights, ctx context.Context, key string, draws *int) chan error {
	out := make(chan error, 1)
	go func() {
		sh, err := f.do(ctx, key, func() (Sheet, error) {
			*draws++
			return Sheet{Made: true}, nil
		})
		if err == nil && !sh.Made && *draws > 0 {
			err = errors.New("drew, and was told it found")
		}
		out <- err
	}()
	// The waiter is in before the drawing ends.
	time.Sleep(50 * time.Millisecond)
	return out
}

func TestAWaiterGetsTheDrawingsSheetOrDrawsItself(t *testing.T) {
	var f flights
	// The drawing made the sheet: the waiter gets it, drawn once.
	end := make(chan error)
	leader := startDrawing(&f, "a", end)
	draws := 0
	waiter := wait(&f, context.Background(), "a", &draws)
	end <- nil
	if err := <-leader; err != nil {
		t.Fatal(err)
	}
	if err := <-waiter; err != nil || draws != 0 {
		t.Errorf("waiter: %v, drew %d", err, draws)
	}

	// The drawing gave up on its own client: the waiter draws.
	leader = startDrawing(&f, "b", end)
	waiter = wait(&f, context.Background(), "b", &draws)
	end <- context.Canceled
	<-leader
	if err := <-waiter; err != nil || draws != 1 {
		t.Errorf("after a drawing whose client left: %v, drew %d", err, draws)
	}

	// The file could not be read: the waiter is told so, as the drawing was.
	draws = 0
	unreadable := errors.New("the file cannot be read")
	leader = startDrawing(&f, "c", end)
	waiter = wait(&f, context.Background(), "c", &draws)
	end <- unreadable
	<-leader
	if err := <-waiter; !errors.Is(err, unreadable) || draws != 0 {
		t.Errorf("after a failed drawing: %v, drew %d", err, draws)
	}

	// A drawing that panicked leaves its key free, and its waiters are told.
	leader = startDrawing(&f, "d", end)
	waiter = wait(&f, context.Background(), "d", &draws)
	end <- errors.New("panic")
	if err := <-leader; err == nil || err.Error() != "panicked" {
		t.Errorf("the drawing: %v", err)
	}
	if err := <-waiter; !errors.Is(err, errDrawingPanicked) {
		t.Errorf("its waiter: %v", err)
	}
	if sh, err := f.do(context.Background(), "d", func() (Sheet, error) { return Sheet{Made: true}, nil }); err != nil || !sh.Made {
		t.Errorf("after the panic: %+v, %v", sh, err)
	}
	if len(f.m) != 0 {
		t.Errorf("keys left: %v", f.m)
	}
}
