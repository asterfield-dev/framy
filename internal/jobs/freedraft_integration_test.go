// SPDX-License-Identifier: Apache-2.0
//go:build integration

package jobs

import (
	"context"
	"errors"
	"testing"
)

// A draft made for the free allowance framy had until 10 December 2026 is
// never queued: framy has no key of its own to run it. A revision makes it
// one its person pays, and then it goes.
func TestADraftOfTheFormerFreeAllowanceIsNotQueued(t *testing.T) {
	q, pool := testQueue(t, newFake())
	ctx := context.Background()
	id, _, err := q.Draft(ctx, job(alice, imageOffer))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE framy.job SET free = true WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := q.Generate(ctx, id); !errors.Is(err, ErrFreeDraft) {
		t.Fatalf("a free draft: %v, want ErrFreeDraft", err)
	}
	if j := get(t, q, id); j.Status != Draft {
		t.Fatalf("a free draft became %s", j.Status)
	}
	if err := q.Revise(ctx, id, job(alice, imageOffer)); err != nil {
		t.Fatal(err)
	}
	if j := get(t, q, id); j.Free {
		t.Fatal("a revised draft is still free")
	}
	if err := q.Generate(ctx, id); err != nil {
		t.Fatalf("a revised draft: %v", err)
	}
}
