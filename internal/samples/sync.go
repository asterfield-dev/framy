// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/r2"
)

// Syncer copies the public samples of the voices the catalog offers into R2.
// It runs on production only, as the catalog sync does: the table is shared
// by the stacks, and two stacks would write the same rows.
type Syncer struct {
	// Models is the catalog as the site shows it (db.Store.Catalog).
	Models func(context.Context) ([]catalog.Model, error)
	// Sources is called once a sync: a source keeps what it read for it.
	Sources func() []Source
	Records Records
	Bucket  Bucket
	// Prefix goes before every object key (config.R2.Prefix).
	Prefix string
	// HTTP must be the dialer that refuses private addresses, safehttp.Client:
	// every URL it gets was named by a maker's page or list.
	HTTP *http.Client
	Log  *slog.Logger
	// Every is how often a sync runs, and First how long after the start the
	// first does, so the catalog has been synced by then. Refresh is how old a
	// sample may be before its file is read again, to see whether it changed.
	Every, First, Refresh time.Duration
	// Parallel bounds the files fetched at once; 4 when zero.
	Parallel int
	Now      func() time.Time
}

// Report is what a sync did.
type Report struct {
	// Models are the voice models read, Voices the samples the sources named.
	Models, Voices int
	// Fetched were read and kept new or changed, Unchanged were left as they
	// were (fresh, or the same bytes again), Missing were a 404 or no sound,
	// and Failed could not be read this time.
	Fetched, Unchanged, Missing, Failed int
	// Withdrawn are the samples whose voice its source no longer allows
	// (Authority): their rows were deleted.
	Withdrawn int
}

func (s *Syncer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Run syncs until ctx ends.
func (s *Syncer) Run(ctx context.Context) {
	wait := s.First
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		run, cancel := context.WithTimeout(ctx, 45*time.Minute)
		rep, err := s.Once(run)
		cancel()
		if err != nil {
			s.Log.Error("voice samples sync failed", "error", err)
			wait = 10 * time.Minute
			continue
		}
		s.Log.Info("voice samples synced", "models", rep.Models, "named", rep.Voices,
			"fetched", rep.Fetched, "unchanged", rep.Unchanged, "missing", rep.Missing, "failed", rep.Failed, "withdrawn", rep.Withdrawn)
		wait = s.Every
	}
}

// task is one file to bring in.
type task struct {
	model, voice, url, source string
	have                      *Sample
	info                      Info
}

// Once reads the catalog's voice models and brings in the sample of each
// voice a source names. It is idempotent: a sample read from the same URL
// less than Refresh ago is left alone, and a file that comes back with the
// bytes it had is not written again.
func (s *Syncer) Once(ctx context.Context) (Report, error) {
	models, err := s.Models(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("read the catalog: %w", err)
	}
	var rep Report
	var tasks []task
	sources := s.Sources()
	for _, m := range models {
		if m.Kind != catalog.Speech {
			continue
		}
		rep.Models++
		voices := VoicesOf(m)
		have := map[string]*Sample{}
		list, err := s.Records.List(ctx, m.ID)
		if err != nil {
			return rep, fmt.Errorf("list the samples of %s: %w", m.ID, err)
		}
		for i := range list {
			have[list[i].Voice] = &list[i]
		}
		named := map[string]bool{}
		for _, src := range sources {
			urls, err := src.URLs(ctx, m.ID, voices)
			if err != nil {
				// A maker's list that fails costs this source its models for
				// this sync; the others go on, and a sample already kept stays.
				s.Log.Warn("voice samples: a source did not answer", "source", src.Name(), "model", m.ID, "error", err)
				rep.Failed++
				continue
			}
			if a, ok := src.(Authority); ok && a.Authoritative(m.ID) {
				// The source answered, so a synced sample of a voice it does
				// not name is one it no longer allows. The row goes; the file
				// stays, for another row may point at it.
				for _, voice := range sortedVoices(have) {
					if h := have[voice]; h.Origin == Synced && urls[voice] == "" {
						if err := s.Records.Delete(ctx, m.ID, voice); err != nil {
							s.Log.Error("voice samples: a sample could not be withdrawn", "model", m.ID, "voice", voice, "error", err)
							rep.Failed++
							continue
						}
						s.Log.Info("voice samples: the voice is no longer allowed", "source", src.Name(), "model", m.ID, "voice", voice)
						rep.Withdrawn++
						delete(have, voice)
					}
				}
			}
			var details map[string]Info
			if d, ok := src.(Describer); ok {
				details = d.Describe(m.ID)
			}
			for _, voice := range sortedKeys(urls) {
				switch {
				case Excluded(voice), named[voice]:
					continue
				case len(voices) > 0 && !takesTextVoice(m) && !slices.Contains(voices, voice):
					// Only the voices the catalog offers.
					continue
				}
				named[voice] = true
				tasks = append(tasks, task{model: m.ID, voice: voice, url: urls[voice], source: src.Name(), have: have[voice], info: details[voice]})
			}
		}
	}
	rep.Voices = len(tasks)
	// A file several models name (Fish's voices, ElevenLabs' previews) is read
	// once for all of them; one named once is not kept in memory.
	reads := &readCache{}
	for _, t := range tasks {
		reads.expect(t.url)
	}
	var mu sync.Mutex
	work := make(chan task)
	var wg sync.WaitGroup
	parallel := s.Parallel
	if parallel <= 0 {
		parallel = 4
	}
	for range parallel {
		wg.Go(func() {
			for t := range work {
				res := s.bring(ctx, t, reads)
				mu.Lock()
				switch res {
				case fetched:
					rep.Fetched++
				case unchanged:
					rep.Unchanged++
				case missing:
					rep.Missing++
				default:
					rep.Failed++
				}
				mu.Unlock()
			}
		})
	}
feed:
	for _, t := range tasks {
		select {
		case work <- t:
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()
	return rep, ctx.Err()
}

type result int

const (
	failed result = iota
	fetched
	unchanged
	missing
)

// bring reads one file and keeps it.
func (s *Syncer) bring(ctx context.Context, t task, reads *readCache) result {
	now := s.now()
	if h := t.have; h != nil && h.Origin == Synced && h.SourceURL == t.url && now.Sub(h.FetchedAt) < s.Refresh {
		if !h.Info().equal(t.info) {
			// The file is fresh but the maker's list says something else of
			// the voice (a rename, a voice that is now Fish's own): the row
			// is brought up to date without reading the file again.
			upd := *h
			upd.Group, upd.Name, upd.Description, upd.Facts = t.info.Group, t.info.Name, t.info.Description, t.info.Facts
			if err := s.Records.Save(ctx, upd); err != nil {
				s.Log.Error("voice samples: the row could not be written", "model", t.model, "voice", t.voice, "error", err)
				return failed
			}
		}
		return unchanged
	}
	body, status, err := reads.get(t.url, func() ([]byte, int, error) { return s.read(ctx, t.url) })
	switch {
	case err != nil:
		s.Log.Warn("voice samples: a file could not be read", "source", t.source, "model", t.model, "voice", t.voice, "error", err)
		return failed
	case status == http.StatusNotFound || status == http.StatusGone:
		// The maker's page moved its files: no sample, not a failure. A copy
		// already kept stays.
		s.Log.Info("voice samples: no file at the maker's URL", "source", t.source, "model", t.model, "voice", t.voice, "status", status)
		return missing
	case status != http.StatusOK:
		s.Log.Warn("voice samples: a file was refused", "source", t.source, "model", t.model, "voice", t.voice, "status", status)
		return failed
	}
	ct := SoundType(body)
	if ct == "" {
		s.Log.Warn("voice samples: the file is not a sound", "source", t.source, "model", t.model, "voice", t.voice)
		return missing
	}
	sum := sha256.Sum256(body)
	checksum := hex.EncodeToString(sum[:])
	smp := Sample{
		Model: t.model, Voice: t.voice, Origin: Synced, SourceURL: t.url,
		Key: KeyOf(s.Prefix, checksum, ct), ContentType: ct, Size: int64(len(body)), Checksum: checksum, FetchedAt: now,
		Group: t.info.Group, Name: t.info.Name, Description: t.info.Description, Facts: t.info.Facts,
	}
	if h := t.have; h != nil && h.Checksum == checksum && h.Origin == Synced {
		// The same bytes: only the day is new, once the object is known to be
		// there (a bucket that lost it, or a stack pointed at another, would
		// leave a row that plays nothing).
		if err := s.put(ctx, smp, body); err != nil {
			s.Log.Error("voice samples: the file could not be kept", "model", t.model, "voice", t.voice, "error", err)
			return failed
		}
		if err := s.Records.Save(ctx, smp); err != nil {
			s.Log.Error("voice samples: the row could not be written", "model", t.model, "voice", t.voice, "error", err)
			return failed
		}
		return unchanged
	}
	if err := s.put(ctx, smp, body); err != nil {
		s.Log.Error("voice samples: the file could not be kept", "model", t.model, "voice", t.voice, "error", err)
		return failed
	}
	if err := s.Records.Save(ctx, smp); err != nil {
		s.Log.Error("voice samples: the row could not be written", "model", t.model, "voice", t.voice, "error", err)
		return failed
	}
	return fetched
}

// put stores the bytes under their checksum, once.
func (s *Syncer) put(ctx context.Context, smp Sample, body []byte) error {
	return Put(ctx, s.Bucket, smp, body)
}

// Put stores the bytes of a sample under its key unless the object is there:
// the key is the checksum, so an object that exists holds the same bytes.
func Put(ctx context.Context, b Bucket, smp Sample, body []byte) error {
	if _, err := b.Head(ctx, smp.Key); err == nil {
		return nil
	} else if !errors.Is(err, r2.ErrNotFound) {
		return err
	}
	return b.Put(ctx, smp.Key, smp.ContentType, bytes.NewReader(body), int64(len(body)), smp.Checksum)
}

// read gets at most MaxBytes of a file. A body longer than that is no
// sample of a voice, and is reported as an error.
func (s *Syncer) read(ctx context.Context, u string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, resp.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(body) > MaxBytes {
		return nil, 0, fmt.Errorf("longer than %d bytes", MaxBytes)
	}
	return body, resp.StatusCode, nil
}

// readCache holds the bodies of the URLs more than one task names, for the
// length of a sync, and reads each once however many workers ask at once.
type readCache struct {
	mu      sync.Mutex
	counts  map[string]int
	entries map[string]*readEntry
}

type readEntry struct {
	once   sync.Once
	body   []byte
	status int
	err    error
}

func (c *readCache) expect(u string) {
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	c.counts[u]++
}

func (c *readCache) get(u string, read func() ([]byte, int, error)) ([]byte, int, error) {
	if c.counts[u] < 2 {
		return read()
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]*readEntry{}
	}
	e := c.entries[u]
	if e == nil {
		e = &readEntry{}
		c.entries[u] = e
	}
	c.mu.Unlock()
	e.once.Do(func() { e.body, e.status, e.err = read() })
	return e.body, e.status, e.err
}

func sortedVoices(m map[string]*Sample) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
