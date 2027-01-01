// SPDX-License-Identifier: Apache-2.0
//go:build integration

package db

import (
	"context"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

var siteJobs atomic.Int64

// siteJobOf makes a job of person user on surface, done finished ago, and
// deleted when asked.
func siteJobOf(t *testing.T, store *Store, user int64, surface string, ago time.Duration, deleted bool) int64 {
	t.Helper()
	ctx := context.Background()
	draft := chatJob(t, store, user, "site:"+strconv.FormatInt(siteJobs.Add(1), 10))
	_, err := store.pool.Exec(ctx, `
		UPDATE job SET surface = $2, chat_id = NULL, message_id = NULL, status = 'done', results = 1,
		       finished_at = now() - make_interval(secs => $3), deleted_at = CASE WHEN $4 THEN now() END
		WHERE id = $1`, draft, surface, ago.Seconds(), deleted)
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func TestASiteResultIsSentOnce(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	job := siteJobOf(t, store, 4401, "site", time.Minute, false)
	siteJobOf(t, store, 4401, "site", 2*time.Hour, false)     // too old
	siteJobOf(t, store, 4401, "site", time.Minute, true)      // deleted
	siteJobOf(t, store, 4401, "mini_app", time.Minute, false) // in Telegram already
	siteJobOf(t, store, 4401, "dm", time.Minute, false)
	// A voice: the bot and the chats send none.
	voice := siteJobOf(t, store, 4401, "site", time.Minute, false)
	if _, err := store.pool.Exec(ctx, `UPDATE job SET kind = 'speech' WHERE id = $1`, voice); err != nil {
		t.Fatal(err)
	}

	since := time.Now().Add(-time.Hour)
	listed := func() []SiteResult {
		t.Helper()
		got, err := store.SiteResults(ctx, since, 20)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := listed()
	if len(got) != 1 || !reflect.DeepEqual(got[0], SiteResult{JobID: job, UserID: 4401, Prompt: "a fox", Kind: "image", Model: "Chat image", Deliver: true}) {
		t.Fatalf("site results = %+v", got)
	}

	if ok, err := store.ClaimSiteResult(ctx, job); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if ok, err := store.ClaimSiteResult(ctx, job); err != nil || ok {
		t.Fatalf("a second claim: %v %v", ok, err)
	}
	if got := listed(); len(got) != 0 {
		t.Fatalf("claimed and listed: %+v", got)
	}
	// Released, it is listed again.
	if err := store.ReleaseSiteResult(ctx, job); err != nil {
		t.Fatal(err)
	}
	if got := listed(); len(got) != 1 {
		t.Fatalf("released and not listed: %+v", got)
	}

	if ok, err := store.ClaimSiteResult(ctx, job); err != nil || !ok {
		t.Fatalf("claim again: %v %v", ok, err)
	}
	// The result went as the clip Continue joined it to.
	var joined int64
	if err := store.pool.QueryRow(ctx, `
		INSERT INTO asset (user_id, kind, job_id, object_key, content_type, bytes, sha256)
		VALUES (4401, 'joined', $1, $2, 'video/mp4', 4096, 'x') RETURNING id`, job, "site/joined/"+strconv.FormatInt(job, 10)).Scan(&joined); err != nil {
		t.Fatal(err)
	}
	if err := store.SentSiteResult(ctx, ChatRun{JobID: job, ChatID: 4401, Lang: "uk"},
		ChatResult{MessageID: 77, FileID: "f", FileUniqueID: "u", FileType: FileVideo, AssetID: joined}); err != nil {
		t.Fatal(err)
	}
	var sentAsset int64
	if err := store.pool.QueryRow(ctx, `SELECT result_asset_id FROM chat_run WHERE job_id = $1`, job).Scan(&sentAsset); err != nil || sentAsset != joined {
		t.Fatalf("result asset %d, want %d: %v", sentAsset, joined, err)
	}
	var state string
	var message int64
	if err := store.pool.QueryRow(ctx, `SELECT state, message_id FROM site_delivery WHERE job_id = $1`, job).Scan(&state, &message); err != nil ||
		state != DeliverySent || message != 77 {
		t.Fatalf("delivery %q %d %v", state, message, err)
	}
	// A sent result is not given back, and its run is done in the DM.
	if err := store.ReleaseSiteResult(ctx, job); err != nil {
		t.Fatal(err)
	}
	if got := listed(); len(got) != 0 {
		t.Fatalf("sent and listed: %+v", got)
	}
	run, err := store.ChatRun(ctx, job)
	if err != nil || run.Stage != StageDone || run.ChatID != 4401 || run.ResultMessageID != 77 || run.UserID != 4401 || run.Lang != "uk" ||
		run.Prompt != "a fox" || run.CommandMessageID != 0 {
		t.Fatalf("run = %+v, %v", run, err)
	}
	if id, found, err := store.ResultRun(ctx, 4401, 77); err != nil || !found || id != job {
		t.Fatalf("result run: %d %v %v", id, found, err)
	}
	if open, err := store.OpenChatRuns(ctx); err != nil || len(open) != 0 {
		t.Fatalf("open runs: %+v %v", open, err)
	}
}

func TestASiteResultThatWillNotGoEnds(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	closed := siteJobOf(t, store, 4402, "site", time.Minute, false)
	failed := siteJobOf(t, store, 4402, "site", time.Minute, false)
	for _, c := range []struct {
		job   int64
		state string
	}{{closed, DeliveryClosed}, {failed, DeliveryFailed}} {
		if ok, err := store.ClaimSiteResult(ctx, c.job); err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		if err := store.EndSiteResult(ctx, c.job, c.state); err != nil {
			t.Fatal(err)
		}
		var state string
		if err := store.pool.QueryRow(ctx, `SELECT state FROM site_delivery WHERE job_id = $1`, c.job).Scan(&state); err != nil || state != c.state {
			t.Fatalf("state %q, want %q: %v", state, c.state, err)
		}
	}
	if err := store.EndSiteResult(ctx, closed, DeliverySent); err == nil {
		t.Fatal("sent taken as an end")
	}
	if got, err := store.SiteResults(ctx, time.Now().Add(-time.Hour), 20); err != nil || len(got) != 0 {
		t.Fatalf("ended and listed: %+v %v", got, err)
	}
	if _, err := store.ChatRun(ctx, closed); err != ErrNoRun {
		t.Fatalf("a run for a result not sent: %v", err)
	}
}

// A job the person deletes while its result goes to the DM is recorded as
// sent, so it does not go again, but framy keeps neither the message nor a
// chat run of it: the delete waits for nothing and the send waits for it.
func TestASiteResultDeletedOnTheWayKeepsNoMessage(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	job := siteJobOf(t, store, 4403, "site", time.Minute, false)
	if ok, err := store.ClaimSiteResult(ctx, job); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	// The delete has the job and has not committed when the send ends.
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE job SET deleted_at = now(), prompt = '' WHERE id = $1`, job); err != nil {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() {
		sent <- store.SentSiteResult(ctx, ChatRun{JobID: job, ChatID: 4403, Lang: "en"},
			ChatResult{MessageID: 78, FileID: "f", FileUniqueID: "u", FileType: FilePhoto})
	}()
	select {
	case err := <-sent:
		t.Fatalf("the send did not wait for the delete: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	var state string
	var message *int64
	if err := store.pool.QueryRow(ctx, `SELECT state, message_id FROM site_delivery WHERE job_id = $1`, job).Scan(&state, &message); err != nil ||
		state != DeliverySent || message != nil {
		t.Fatalf("delivery %q %v %v", state, message, err)
	}
	if _, err := store.ChatRun(ctx, job); err != ErrNoRun {
		t.Fatalf("a run of a deleted job: %v", err)
	}
	if _, found, err := store.ResultRun(ctx, 4403, 78); err != nil || found {
		t.Fatalf("the message leads to the deleted job: %v %v", found, err)
	}
}

// pressJobOf makes a site job of person user part of press batch at frames,
// in status, ended ago unless it is running.
func pressJobOf(t *testing.T, store *Store, user int64, batch string, frames []int32, status string, ago time.Duration) int64 {
	t.Helper()
	job := siteJobOf(t, store, user, "site", ago, false)
	_, err := store.pool.Exec(context.Background(), `
		UPDATE job SET batch = $2, batch_frames = $3, status = $4,
		       finished_at = CASE WHEN $4 = 'running' THEN NULL ELSE finished_at END
		WHERE id = $1`, job, batch, frames, status)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// A press comes whole, once its last job ended, its jobs next to each
// other, and the hour is counted from its last end.
func TestAPressComesWholeAfterItsLastJob(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	const user = 4411
	alone := siteJobOf(t, store, user, "site", 2*time.Minute, false)
	first := pressJobOf(t, store, user, "p-now", []int32{1, 2}, "done", 5*time.Minute)
	slow := pressJobOf(t, store, user, "p-now", []int32{0}, "running", 0)
	early := pressJobOf(t, store, user, "p-slow", []int32{0}, "done", 90*time.Minute)
	late := pressJobOf(t, store, user, "p-slow", []int32{1}, "done", 10*time.Minute)
	pressJobOf(t, store, user, "p-old", []int32{0}, "done", 100*time.Minute)
	pressJobOf(t, store, user, "p-old", []int32{1}, "done", 70*time.Minute)
	kept := pressJobOf(t, store, user, "p-failed", []int32{0}, "done", 3*time.Minute)
	pressJobOf(t, store, user, "p-failed", []int32{1}, "failed", time.Minute)
	// Presses that took longer than an hour: every frame comes, the first
	// ended long before the last, done or failed.
	longFirst := pressJobOf(t, store, user, "p-long", []int32{0}, "done", 3*time.Hour)
	longLast := pressJobOf(t, store, user, "p-long", []int32{1}, "done", 20*time.Minute)
	longDone := pressJobOf(t, store, user, "p-long-failed", []int32{0}, "done", 4*time.Hour)
	pressJobOf(t, store, user, "p-long-failed", []int32{1}, "failed", 30*time.Second)
	gone := pressJobOf(t, store, user, "p-deleted", []int32{0}, "done", 4*time.Minute)
	deleted := pressJobOf(t, store, user, "p-deleted", []int32{1}, "running", 0)
	if _, err := store.pool.Exec(ctx, `UPDATE job SET deleted_at = now() WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}

	listed := func() []int64 {
		t.Helper()
		got, err := store.SiteResults(ctx, time.Now().Add(-time.Hour), 20)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, r := range got {
			ids = append(ids, r.JobID)
			if r.Batch == "p-slow" && r.JobID == late && !reflect.DeepEqual(r.Frames, []int32{1}) {
				t.Fatalf("frames of %d = %v", late, r.Frames)
			}
			if r.JobID == alone && (r.Batch != "" || r.Frames != nil) {
				t.Fatalf("a job made alone = %+v", r)
			}
		}
		return ids
	}
	// The press p-now waits for its slow job; p-slow and p-long come whole,
	// by their last end; p-old ended over an hour ago; a failed or deleted
	// job holds nothing back, and p-failed and p-long-failed come when their
	// failed job ended.
	if got, want := listed(), []int64{longFirst, longLast, early, late, gone, alone, kept, longDone}; !reflect.DeepEqual(got, want) {
		t.Fatalf("listed %v, want %v", got, want)
	}

	if _, err := store.pool.Exec(ctx, `UPDATE job SET status = 'done', finished_at = now() WHERE id = $1`, slow); err != nil {
		t.Fatal(err)
	}
	if got, want := listed(), []int64{longFirst, longLast, early, late, gone, alone, kept, longDone, first, slow}; !reflect.DeepEqual(got, want) {
		t.Fatalf("listed %v, want %v", got, want)
	}
}

// A run of the agent API goes to the DM when it asked (deliver), a press
// of it whole; the person's own switch still wins, as for the site's.
func TestARunOfTheAgentAPIGoesToTheDMWhenItAsks(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	const user = 4421
	asked := siteJobOf(t, store, user, "cli", 3*time.Minute, false)
	silent := siteJobOf(t, store, user, "cli", 2*time.Minute, false)
	first := pressJobOf(t, store, user, "agent-press", []int32{0}, "done", 4*time.Minute)
	last := pressJobOf(t, store, user, "agent-press", []int32{1}, "done", time.Minute)
	for _, id := range []int64{first, last} {
		if _, err := store.pool.Exec(ctx, `UPDATE job SET surface = 'cli' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.pool.Exec(ctx, `UPDATE job SET deliver = true WHERE id = ANY($1)`, []int64{asked, first, last}); err != nil {
		t.Fatal(err)
	}
	listed := func() []SiteResult {
		t.Helper()
		got, err := store.SiteResults(ctx, time.Now().Add(-time.Hour), 20)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := listed()
	var ids []int64
	for _, r := range got {
		ids = append(ids, r.JobID)
		if !r.Deliver {
			t.Errorf("%d: the switch is on, deliver %v", r.JobID, r.Deliver)
		}
	}
	if want := []int64{asked, first, last}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("listed %v, want %v (%d did not ask)", ids, want, silent)
	}
	if err := store.SetDelivery(ctx, user, false); err != nil {
		t.Fatal(err)
	}
	for _, r := range listed() {
		if r.Deliver {
			t.Errorf("%d: the switch is off, deliver %v", r.JobID, r.Deliver)
		}
	}
}

// Whether the bot may write to a person is known per stack: refused once it
// is closed, and open again once a result gets through or the person starts
// the bot, who can have what did not come of the last hour sent again.
func TestAClosedDMIsKnownAndOpensAgain(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	const user = 4431
	job := siteJobOf(t, store, user, "site", time.Minute, false)
	closed := func(s *Store) bool {
		t.Helper()
		st, err := s.Settings(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Deliver {
			t.Error("the DM reads as turned off by the person")
		}
		return st.DMClosed
	}
	end := func(id int64, state string) {
		t.Helper()
		if ok, err := store.ClaimSiteResult(ctx, id); err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		if err := store.EndSiteResult(ctx, id, state); err != nil {
			t.Fatal(err)
		}
	}
	listed := func() int {
		t.Helper()
		got, err := store.SiteResults(ctx, time.Now().Add(-time.Hour), 20)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	if closed(store) {
		t.Error("closed before anything was sent")
	}
	failed := siteJobOf(t, store, user, "site", time.Minute, false)
	end(failed, DeliveryFailed)
	if closed(store) {
		t.Error("a refused file closed the DM")
	}
	end(job, DeliveryClosed)
	test := *store
	test.stack = "test"
	if !closed(store) || closed(&test) {
		t.Errorf("after a refusal: production %v, the test bot %v", closed(store), closed(&test))
	}

	// An ordinary start: known to be open, nothing comes on its own.
	if err := store.OpenDM(ctx, user, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if closed(store) || listed() != 0 {
		t.Errorf("after a start: closed %v, %d to send", closed(store), listed())
	}
	if err := store.CloseDM(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := store.CloseDM(ctx, user); err != nil {
		t.Fatal(err)
	}
	// By the site's link: what could not come is to be sent, what Telegram
	// refused for itself is not, nor what is no news any more.
	if err := store.OpenDM(ctx, user, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := listed(); n != 0 {
		t.Errorf("%d from before the hour to send again", n)
	}
	if err := store.OpenDM(ctx, user, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := listed(); n != 1 || closed(store) {
		t.Errorf("after the site's link: %d to send, closed %v", n, closed(store))
	}

	// One that gets through opens it as well.
	if err := store.CloseDM(ctx, user); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.ClaimSiteResult(ctx, job); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if err := store.SentSiteResult(ctx, ChatRun{JobID: job, ChatID: user, Lang: "en"}, ChatResult{MessageID: 7}); err != nil {
		t.Fatal(err)
	}
	if closed(store) {
		t.Error("closed after a result got through")
	}
}
