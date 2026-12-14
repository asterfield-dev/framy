// SPDX-License-Identifier: Apache-2.0

// Package samples keeps a short recording of each voice of each voice
// model, in R2, and serves it (docs/design.md, Voice samples). The voice
// picker and the CLI let a person hear a voice before paying for a run.
//
// Most samples are public files of the makers, which a sync downloads once:
// the makers' list pages and CDNs are not API contracts, so a file that is
// gone is "no sample", and framy's copy stays. The voices no maker publishes
// a sample of are synthesized once, on the owner's key and only on the
// owner's say (Plan, Synthesizer).
package samples

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/media"
	"github.com/asterfield-dev/framy/internal/r2"
)

// Origin says where a sample came from.
type Origin string

const (
	// Synced: a public file of the voice's maker, copied.
	Synced Origin = "synced"
	// Synthesized: made by framy, once, on the owner's key.
	Synthesized Origin = "synthesized"
)

// Group says whose a voice is where the maker's list tells it: Fish's library
// holds its own voices and clones that people uploaded, and a picker shows
// them apart.
type Group string

const (
	// Official: a voice of the maker's own. A sample with no group (the
	// makers whose list has no such split) is served as official.
	Official Group = "official"
	// Community: a voice a person uploaded to the maker's library.
	Community Group = "community"
)

// Info is what a source says of a voice besides its file.
type Info struct {
	Group Group
	// Name and Description are what the maker's list calls the voice, as it
	// gives them: cleaned of control characters and bounded (MaxName,
	// MaxDescription).
	Name, Description string
	// Facts are what its tags say the voice is like.
	Facts Facts
}

// equal reports whether two sources say the same of a voice.
func (i Info) equal(o Info) bool { return reflect.DeepEqual(i, o) }

// MaxName and MaxDescription are the longest name and description kept, in
// characters; migration 045 checks the same.
const (
	MaxName        = 200
	MaxDescription = 2000
)

// MaxBytes is the largest sample framy keeps. The makers' are 15 KB to
// 1 MB; a file past this is not a sample of a voice.
const MaxBytes = 4 << 20

// ErrNotFound: no sample of the voice.
var ErrNotFound = errors.New("no such sample")

// Sample is one voice of one model and the file that shows it.
type Sample struct {
	Model string
	Voice string
	Origin
	// SourceURL is where a synced sample was read; empty for a synthesized
	// one.
	SourceURL   string
	Key         string
	ContentType string
	Size        int64
	// Checksum is the file's SHA-256 in hex; the key is made of it, so the
	// same bytes under two models are one object.
	Checksum  string
	FetchedAt time.Time
	// Group, Name and Description are empty for a voice whose source says
	// nothing of them (stored as NULL).
	Group             Group
	Name, Description string
	Facts             Facts
}

// Info is what its source said of the voice.
func (s Sample) Info() Info {
	return Info{Group: s.Group, Name: s.Name, Description: s.Description, Facts: s.Facts}
}

// Records is what the sync, the handler and the synthesis read and write of
// the table: *Store.
type Records interface {
	List(ctx context.Context, model string) ([]Sample, error)
	Get(ctx context.Context, model, voice string) (Sample, error)
	Save(ctx context.Context, s Sample) error
	// Delete removes the row of a voice, and nothing else: the object in R2
	// is named by its checksum and another row may point at it, so a file is
	// never removed with a row.
	Delete(ctx context.Context, model, voice string) error
}

// Store is the table voice_sample (migrations 044, 045 and 057).
type Store struct{ pool *pgxpool.Pool }

// NewStore reads and writes the table through pool, whose search_path is
// framy.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

const columns = `model, voice, origin, source_url, r2_key, content_type, size_bytes, checksum, fetched_at,
	COALESCE(voice_group, ''), COALESCE(display_name, ''), COALESCE(description, ''), facts`

func scan(row pgx.Row) (Sample, error) {
	var s Sample
	var origin, group string
	var facts []byte
	err := row.Scan(&s.Model, &s.Voice, &origin, &s.SourceURL, &s.Key, &s.ContentType, &s.Size, &s.Checksum, &s.FetchedAt,
		&group, &s.Name, &s.Description, &facts)
	s.Origin = Origin(origin)
	s.Group = Group(group)
	if err == nil && facts != nil {
		err = json.Unmarshal(facts, &s.Facts)
	}
	return s, err
}

// List is the model's samples, by voice.
func (s *Store) List(ctx context.Context, model string) ([]Sample, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columns+` FROM voice_sample WHERE model = $1 ORDER BY voice`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Sample
	for rows.Next() {
		smp, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, smp)
	}
	return out, rows.Err()
}

// Get is the sample of a voice; ErrNotFound when there is none.
func (s *Store) Get(ctx context.Context, model, voice string) (Sample, error) {
	smp, err := scan(s.pool.QueryRow(ctx, `SELECT `+columns+` FROM voice_sample WHERE model = $1 AND voice = $2`, model, voice))
	if errors.Is(err, pgx.ErrNoRows) {
		return Sample{}, ErrNotFound
	}
	return smp, err
}

// Save writes the sample, replacing the one of the same voice: a public file
// found later replaces a synthesized one, and a changed file its old copy.
func (s *Store) Save(ctx context.Context, smp Sample) error {
	var facts []byte
	if !smp.Facts.Empty() {
		var err error
		if facts, err = json.Marshal(smp.Facts); err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO voice_sample (model, voice, origin, source_url, r2_key, content_type, size_bytes, checksum, fetched_at,
			voice_group, display_name, description, facts)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, ''), NULLIF($11, ''), NULLIF($12, ''), $13)
		ON CONFLICT (model, voice) DO UPDATE SET
			origin = EXCLUDED.origin, source_url = EXCLUDED.source_url, r2_key = EXCLUDED.r2_key,
			content_type = EXCLUDED.content_type, size_bytes = EXCLUDED.size_bytes,
			checksum = EXCLUDED.checksum, fetched_at = EXCLUDED.fetched_at,
			voice_group = EXCLUDED.voice_group, display_name = EXCLUDED.display_name,
			description = EXCLUDED.description, facts = EXCLUDED.facts`,
		smp.Model, smp.Voice, string(smp.Origin), smp.SourceURL, smp.Key, smp.ContentType, smp.Size, smp.Checksum, smp.FetchedAt,
		string(smp.Group), smp.Name, smp.Description, facts)
	return err
}

// Delete removes the sample of a voice; none is no error.
func (s *Store) Delete(ctx context.Context, model, voice string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM voice_sample WHERE model = $1 AND voice = $2`, model, voice)
	return err
}

// VoicesOf are the voices the catalog offers for a model: the values of the
// voice setting of its offers and of their routes, in the order they are
// listed. A model whose voice is free text, as Fish's library ids, has none.
func VoicesOf(m catalog.Model) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p catalog.Param) {
		if p.Type != catalog.Enum {
			return
		}
		for _, v := range p.Values {
			if s, ok := v.(string); ok && s != "" && !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	for _, of := range m.Offers {
		if p, ok := of.Params["voice"]; ok {
			add(p)
		}
		for _, r := range of.Routes {
			if p, ok := r.Params["voice"]; ok {
				add(p)
			}
		}
	}
	return out
}

// takesTextVoice reports whether any offer of m takes a voice as free text.
func takesTextVoice(m catalog.Model) bool {
	for _, of := range m.Offers {
		if p, ok := of.Params["voice"]; ok && p.Type == catalog.Text {
			return true
		}
		for _, r := range of.Routes {
			if p, ok := r.Params["voice"]; ok && p.Type == catalog.Text {
				return true
			}
		}
	}
	return false
}

// excluded are the voices of Seed-TTS named after actors and singers, which
// the overlay leaves out of the catalog (owner, 2 December 2026). The sync
// checks them too, so no list a maker publishes brings one back.
var excluded = []string{"zendaya_p1", "brad_pitt_p1", "tom_hiddleston_p1", "lana_del_rey"}

// Excluded reports whether the voice is one of the five no sample is kept
// of.
func Excluded(voice string) bool {
	v := strings.ToLower(voice)
	for _, x := range excluded {
		if strings.Contains(v, x) {
			return true
		}
	}
	return false
}

// SoundType is the content type of a sound from its first bytes, or "" when
// they are not a sound framy serves: an MP3, a WAV, an Ogg, a FLAC, an AAC
// stream or an M4A. It does not trust a maker's Content-Type: a page that
// answers 200 with HTML is no sample.
func SoundType(head []byte) string {
	if len(head) >= 12 && string(head[4:8]) == "ftyp" {
		// The box says what the file is: a video, a HEIC photo or a 3GP clip
		// has the same ftyp, and is no sample of a voice.
		if audioBrands[string(head[8:12])] {
			return "audio/mp4"
		}
		return ""
	}
	switch media.SniffAudio(head) {
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "ogg":
		return "audio/ogg"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	}
	return ""
}

// audioBrands are the major brands of an MP4 file that holds sound only: the
// iTunes audio (M4A), audiobook (M4B), protected (M4P) and Adobe F4A.
var audioBrands = map[string]bool{"M4A ": true, "M4B ": true, "M4P ": true, "F4A ": true}

var extensions = map[string]string{
	"audio/mpeg": ".mp3", "audio/wav": ".wav", "audio/ogg": ".ogg",
	"audio/flac": ".flac", "audio/aac": ".aac", "audio/mp4": ".m4a",
}

// KeyOf is the object key of a file by its checksum, under the stack's
// prefix.
func KeyOf(prefix, checksum, contentType string) string {
	return prefix + "voice/" + checksum + extensions[contentType]
}

// Bucket is where the samples are put: *r2.Client.
type Bucket interface {
	Put(ctx context.Context, key, contentType string, body io.ReaderAt, size int64, sum string) error
	Head(ctx context.Context, key string) (r2.Object, error)
}
