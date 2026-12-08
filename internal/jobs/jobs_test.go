// SPDX-License-Identifier: Apache-2.0
package jobs

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/asterfield-dev/framy/internal/catalog"
)

func TestRedactTakesPresignedLinksOut(t *testing.T) {
	link := "https://acc.r2.cloudflarestorage.com/framy/u/1/in/a.jpg?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=key%2F20261027%2Fauto%2Fs3%2Faws4_request&X-Amz-Date=20261027T100000Z&X-Amz-Expires=900&X-Amz-SignedHeaders=host&X-Amz-Signature=0123abcd"
	for _, msg := range []string{
		"refused: could not fetch " + link,
		`provider: {"error":{"message":"bad image at ` + link + `"}}`,
		"provider: input_references[0]: " + strings.ReplaceAll(link, "&", `&`) + " is not an image",
	} {
		got := redact(msg)
		if strings.Contains(got, "X-Amz-Signature") || strings.Contains(got, "X-Amz-Credential") || !strings.Contains(got, "<presigned link>") {
			t.Errorf("redact(%q) = %q", msg, got)
		}
	}
	if got := redact("rate_limited: 429 from https://openrouter.ai/api/v1/images"); got != "rate_limited: 429 from https://openrouter.ai/api/v1/images" {
		t.Errorf("an ordinary link was taken: %q", got)
	}
}

// The limits have to fit inside each other: a call, the writes that follow
// it, the copy of its results and the ending, each with its own limit,
// inside the attempt, and River's own attempt inside the time after which
// it rescues one.
func TestTheLimitsFitTogether(t *testing.T) {
	if imageCall+settleWrites+imageKeep+settleWrites >= imageAttempt {
		t.Errorf("an image: call %v, writes %v, copy %v and ending %v, attempt %v", imageCall, settleWrites, imageKeep, settleWrites, imageAttempt)
	}
	if videoPoll+settleWrites+videoKeep+settleWrites >= videoAttempt {
		t.Errorf("a video: poll %v, writes %v, copy %v and ending %v, attempt %v", videoPoll, settleWrites, videoKeep, settleWrites, videoAttempt)
	}
	if speechCall+SpeechCostWait+settleWrites+imageKeep+settleWrites >= speechAttempt {
		t.Errorf("a voice: call %v, cost %v, writes %v, copy %v and ending %v, attempt %v", speechCall, SpeechCostWait, settleWrites, imageKeep, settleWrites, speechAttempt)
	}
	if attemptLimit >= rescueAfter {
		t.Errorf("the sweep's attempt %v, rescue %v", attemptLimit, rescueAfter)
	}
	w := &generateWorker{}
	if got := w.Timeout(&river.Job[generateArgs]{Args: generateArgs{JobID: 1, Video: true}}); got != videoAttempt {
		t.Errorf("a video's attempt has %v", got)
	}
	if got := w.Timeout(&river.Job[generateArgs]{Args: generateArgs{JobID: 1}}); got != imageAttempt {
		t.Errorf("an image's attempt has %v", got)
	}
	if got := w.Timeout(&river.Job[generateArgs]{Args: generateArgs{JobID: 1, Speech: true}}); got != speechAttempt {
		t.Errorf("a voice's attempt has %v", got)
	}
}

// A voice's request has its own limit, on any provider, and the ask for its
// charge has time of its own after it.
func TestAVoiceHasItsOwnLimit(t *testing.T) {
	if got := callLimit(Job{Kind: catalog.Speech, Provider: "gemini"}); got != speechCall+SpeechCostWait {
		t.Errorf("a voice's call has %v", got)
	}
	if speechCall < 10*time.Minute || speechCall <= imageCall {
		t.Errorf("a voice's request has %v", speechCall)
	}
}

// A video's request gets time for the files it may carry: a prompt alone is
// answered within a minute, a clip of 48 MiB sent inline is not cut short as
// a run that may be paid, and no request outlasts a poll.
func TestAVideoRequestHasTimeForTheFilesItCarries(t *testing.T) {
	clip := func(n int64) Input { return Input{ContentType: "video/mp4", Bytes: n << 20} }
	for _, c := range []struct {
		name string
		j    Job
		want time.Duration
	}{
		{"a picture", Job{Kind: catalog.Image, Inputs: []Input{clip(40)}}, imageCall},
		{"a prompt alone", Job{Kind: catalog.Video}, videoCall},
		{"a photo", Job{Kind: catalog.Video, Inputs: []Input{{ContentType: "image/jpeg", Bytes: 900 << 10}}}, videoCall},
		{"a clip and a frame", Job{Kind: catalog.Video, Inputs: []Input{clip(48), clip(2)}}, videoCall + 50*sendPerMiB},
		{"more than any adapter takes", Job{Kind: catalog.Video, Inputs: []Input{clip(200)}}, videoPoll},
	} {
		if got := callLimit(c.j); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if videoPoll+settleWrites >= videoAttempt {
		t.Errorf("the longest request %v and its writes %v, attempt %v", videoPoll, settleWrites, videoAttempt)
	}
}

// Pictures get time to be copied by their size: a small one fails soon when
// the bucket does not answer, four 4K ones and an 8K one are not cut short.
func TestTheCopyHasTimeForWhatItCopies(t *testing.T) {
	img, vid := Job{Kind: catalog.Image}, Job{Kind: catalog.Video}
	mib := func(n int) Result { return Result{ContentType: "image/png", Data: make([]byte, n<<20)} }
	for _, c := range []struct {
		name    string
		j       Job
		results []Result
		want    time.Duration
	}{
		{"a small picture", img, []Result{{ContentType: "image/png", Data: []byte("png")}}, settleWrites},
		{"four 4K pictures", img, []Result{mib(10), mib(10), mib(10), mib(10)}, settleWrites + 40*keepPerMiB},
		{"an 8K PNG", img, []Result{mib(120)}, settleWrites + 120*keepPerMiB},
		{"more than the most", img, []Result{mib(200)}, imageKeep},
		{"a picture as a link", img, []Result{{ContentType: "image/png", URL: "https://example.com/a.png"}}, imageKeep},
		{"a video", vid, []Result{{ContentType: "video/mp4", Data: []byte("mp4")}}, videoKeep},
	} {
		if got := keepLimit(c.j, c.results); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// A key the database could not give is sent again later, wrapped as the
// adapters wrap it; any other internal error is not.
func TestAKeyLookupThatFailedIsTriedAgain(t *testing.T) {
	lookup := &Error{Class: Internal, Err: fmt.Errorf("find the key: %w", fmt.Errorf("%w: %w", ErrKeyLookup, errors.New("connection refused")))}
	if !lookup.retryable() {
		t.Error("a failed key lookup is not tried again")
	}
	if (&Error{Class: Internal, Err: errors.New("no provider id")}).retryable() {
		t.Error("another internal error is tried again")
	}
}

// TestARunIsCostedAtTheDearestRateOfItsSpan: the worker hands the adapter
// the offer at the dearest rates from the job's creation to a minute after
// its request goes out, or, before it has gone, after now, when this
// attempt sends it. A rate that starts later, while a video is polled, is
// not the run's.
func TestARunIsCostedAtTheDearestRateOfItsSpan(t *testing.T) {
	rise := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	of := catalog.Offer{Routes: []catalog.Route{{Schedule: []catalog.DatedPrice{
		{Price: catalog.Price{Billable: catalog.OutputAudio, Unit: catalog.UnitToken, CostUSD: 1}},
		{From: "2027-01-01", Price: catalog.Price{Billable: catalog.OutputAudio, Unit: catalog.UnitToken, CostUSD: 2}},
	}}}}
	at := func(d time.Duration) *time.Time { x := rise.Add(d); return &x }
	for _, c := range []struct {
		name      string
		kind      catalog.Kind
		made      time.Time
		submitted *time.Time
		now       time.Time
		want      float64
	}{
		{"made and taken in 2026", catalog.Image, rise.Add(-time.Hour), nil, rise.Add(-50 * time.Minute), 1},
		{"taken seconds before midnight", catalog.Image, rise.Add(-time.Hour), nil, rise.Add(-10 * time.Second), 2},
		{"taken after midnight", catalog.Image, rise.Add(-time.Minute), nil, rise.Add(time.Second), 2},
		{"sent in 2026, polled in 2027", catalog.Image, rise.Add(-time.Hour), at(-50 * time.Minute), rise.Add(time.Hour), 1},
		{"sent at midnight", catalog.Image, rise.Add(-time.Hour), at(0), rise.Add(time.Hour), 2},
		{"image sent six minutes before midnight", catalog.Image, rise.Add(-time.Hour), at(-6 * time.Minute), rise.Add(time.Hour), 1},
		{"image sent four minutes before midnight, within its call", catalog.Image, rise.Add(-time.Hour), at(-4 * time.Minute), rise.Add(time.Hour), 2},
		{"voice sent at 23:55, read until 00:05", catalog.Speech, rise.Add(-time.Hour), at(-5 * time.Minute), rise.Add(time.Hour), 2},
		{"voice sent an hour before midnight", catalog.Speech, rise.Add(-2 * time.Hour), at(-time.Hour), rise.Add(time.Hour), 1},
	} {
		j := Job{Kind: c.kind, CreatedAt: c.made, SubmittedAt: c.submitted, Offer: of}
		got := j.Offer.PricedDuring(j.CreatedAt, billedBy(j, c.now)).Routes[0].Prices
		if len(got) != 1 || got[0].CostUSD != c.want {
			t.Errorf("%s: %+v, want %v", c.name, got, c.want)
		}
	}
}

// Each provider's runs go to its own queue, and fal.ai's to one per kind,
// each with workers of its own.
func TestQueueFor(t *testing.T) {
	for _, tc := range []struct {
		provider string
		kind     catalog.Kind
		want     string
	}{
		{catalog.OpenRouter, catalog.Image, QueueOpenRouterImage},
		{catalog.OpenRouter, catalog.Video, QueueOpenRouterVideo},
		{catalog.OpenRouter, catalog.Speech, QueueOpenRouterSpeech},
		{catalog.OpenAI, catalog.Image, QueueOpenAI},
		{catalog.Gemini, catalog.Video, QueueGemini},
		{catalog.XAI, catalog.Speech, QueueXAI},
		{catalog.Alibaba, catalog.Image, QueueAlibaba},
		{catalog.ElevenLabs, catalog.Speech, QueueElevenLabs},
		{catalog.Fal, catalog.Image, QueueFalImage},
		{catalog.Fal, catalog.Video, QueueFalVideo},
		{catalog.Fal, catalog.Speech, QueueFalSpeech},
	} {
		got := QueueFor(tc.provider, tc.kind)
		if got != tc.want {
			t.Errorf("QueueFor(%s, %s) = %q, want %q", tc.provider, tc.kind, got, tc.want)
		}
		if DefaultWorkers[got] < 1 {
			t.Errorf("queue %q has no workers", got)
		}
	}
}
