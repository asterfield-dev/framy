// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

// framy voices (docs/agents.md, Voices): who a voice model can read as, and
// the recordings framy keeps of them. The voices are the values of the voice
// field on the model's card; the samples are the site's own public routes,
// which read no person, so the token never goes to them. A sample's audio
// route answers a redirect to a presigned link of the bucket, which the CLI
// takes by hand: its client follows none.

var voicesCmd = &Command{
	Name:    "voices",
	Summary: "A voice model's voices, and with --sample a recording of one as a file, free",
	Usage:   "framy voices <model> [--search <text>] [--sample <voice>] [-o <file>] [--out <folder>]",
	Example: "framy voices gemini-3.8-flash-tts --sample Kore -o kore.wav",
	MinArgs: 1,
	MaxArgs: 1,
	// It only reads and downloads.
	Repeat: true,
	Setup: func(fs *flag.FlagSet) Runner {
		o := &sampleOpts{}
		fs.StringVar(&o.search, "search", "", "list only the voices that have every word of this `text` in their id, name, description, language, group, gender, age, tones or uses")
		fs.StringVar(&o.voice, "sample", "", "fetch the recording of this `voice` instead of listing the voices")
		fs.StringVar(&o.file, "o", "", "the `file` the sample is written to, replacing one that is there")
		fs.StringVar(&o.out, "out", "", "the `folder` the sample goes into as <model>-<voice>.<ext>, without -o (default: framy config's out, ./framy-out)")
		return func(ctx context.Context, x *Exec) (any, error) {
			return voicesCommand(ctx, x, o)
		}
	},
}

// sampleOpts are the flags of framy voices.
type sampleOpts struct {
	voice, file, out, search string
}

func voicesCommand(ctx context.Context, x *Exec, o *sampleOpts) (any, error) {
	fetch := x.IsSet("sample")
	switch {
	case fetch && x.IsSet("search"):
		f := usageError("--search lists voices and --sample fetches one; give one")
		f.Field = "search"
		return nil, f
	case fetch && strings.TrimSpace(o.voice) == "":
		f := usageError("--sample takes a voice; framy voices %s lists them", x.Args[0])
		f.Field = "sample"
		return nil, f
	case !fetch && (x.IsSet("o") || x.IsSet("out")):
		f := usageError("-o and --out say where a sample goes; give --sample <voice> with them")
		f.Field = "sample"
		return nil, f
	case x.IsSet("o") && x.IsSet("out"):
		f := usageError("-o names the file and --out the folder; give one")
		f.Field = "out"
		return nil, f
	case x.IsSet("o") && o.file == "":
		f := usageError("-o takes a file")
		f.Field = "o"
		return nil, f
	}
	if x.IsSet("o") {
		if info, err := os.Stat(o.file); err == nil && !info.Mode().IsRegular() {
			f := usageError("-o %s is not a file; for a folder give --out", o.file)
			f.Field = "o"
			return nil, f
		}
	}

	card, err := x.fetchCard(ctx, x.Args[0])
	if err != nil {
		return nil, err
	}
	short := orDefault(card.ShortID, card.ID)
	if card.Kind != agentapi.KindSpeech {
		f := usageError("%s is a model of the kind %s, and only a voice model has voices; framy models --kind speech lists them", short, card.Kind).hint("framy models --kind speech")
		f.Field = "model"
		return nil, f
	}
	c, err := x.Client()
	if err != nil {
		return nil, err
	}
	samples, err := voiceSamples(ctx, c, card.ID)
	if !fetch {
		out := voicesOf(card, samples.Samples, samples.Voices)
		out.Voices = searched(out.Voices, o.search)
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			// The voices are the card's; only what the samples add is
			// missing.
			out.SamplesError = x.failure(err).Message
		}
		return voicesOut(out), nil
	}
	if err != nil {
		return nil, err
	}
	return x.fetchSample(ctx, c, card, samples.Samples, o)
}

// voiceSamples is GET /api/voice-samples of a model.
func voiceSamples(ctx context.Context, c *client.Client, model string) (agentapi.VoiceSamples, error) {
	var s agentapi.VoiceSamples
	err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathVoiceSamples, Auth: client.Anonymous,
		Query: url.Values{"model": {model}}}, &s)
	return s, err
}

// voicesOf are the voices of a card with what the server says of them: the
// values of its voice field in their order. A model that takes a voice as
// text lists the ones it has a recording of, and takes others too unless its
// voices are those of a library framy offers (library_voices).
func voicesOf(card *agentapi.Card, samples []agentapi.VoiceSample, known []agentapi.KnownVoice) agentapi.ModelVoices {
	out := agentapi.ModelVoices{Model: card.ID, ShortID: card.ShortID, Voices: []agentapi.ModelVoice{}, Speaking: card.Speaking}
	at := map[string]int{}
	add := func(id string) {
		if _, ok := at[id]; !ok {
			at[id] = len(out.Voices)
			out.Voices = append(out.Voices, agentapi.ModelVoice{Voice: id})
		}
	}
	text := false
	for _, f := range card.Fields {
		if f.Name != agentapi.FieldVoice {
			continue
		}
		for _, v := range f.Values {
			add(valueText(v))
		}
		text = f.Type == "text"
	}
	out.AnyID = text && (card.Speaking == nil || !card.Speaking.LibraryVoices)
	for _, s := range samples {
		if text {
			add(s.Voice)
		}
		i, ok := at[s.Voice]
		if !ok {
			// A recording of a voice the model no longer lists: a run could
			// not take it.
			continue
		}
		v := &out.Voices[i]
		v.Sample, v.Name, v.Description, v.Group, v.Language = true, s.Name, s.Description, s.Group, s.Language
	}
	for _, k := range known {
		i, ok := at[k.Voice]
		if !ok {
			continue
		}
		v := &out.Voices[i]
		v.Name, v.Description, v.Language = orDefault(v.Name, k.Name), orDefault(v.Description, k.Description), orDefault(k.Language, v.Language)
		v.VoiceFacts = k.VoiceFacts
	}
	return out
}

// searched are the voices that have every word of text, whatever the case;
// all of them for no text. Fish's library is hundreds of voices and Seed-TTS
// a thousand, so a search is by what is wanted: "female warm narration". A
// gender is compared whole where it is known, as "male" is in "female".
func searched(voices []agentapi.ModelVoice, text string) []agentapi.ModelVoice {
	words := strings.Fields(strings.ToLower(text))
	if len(words) == 0 {
		return voices
	}
	return slices.DeleteFunc(voices, func(v agentapi.ModelVoice) bool {
		has := strings.ToLower(strings.Join(slices.Concat([]string{v.Voice, v.Name, v.Description, v.Language, v.Group, v.Age}, v.Tones, v.Uses), "\n"))
		return slices.ContainsFunc(words, func(w string) bool {
			if v.Gender != "" && (w == "female" || w == "male" || w == "neutral") {
				return v.Gender != w && !slices.Contains(v.Tones, w)
			}
			return !strings.Contains(has, w)
		})
	})
}

// fetchSample writes the recording of a voice to a file.
func (x *Exec) fetchSample(ctx context.Context, c *client.Client, card *agentapi.Card, samples []agentapi.VoiceSample, o *sampleOpts) (any, error) {
	short := orDefault(card.ShortID, card.ID)
	i := slices.IndexFunc(samples, func(s agentapi.VoiceSample) bool { return s.Voice == o.voice })
	if i < 0 {
		f := fail(agentapi.ErrNotFound, "framy has no sample of the voice %q of %s; framy voices %s says which voices have one", o.voice, short, short).hint("framy voices " + short)
		f.Field = "sample"
		return nil, f
	}
	s := samples[i]
	path := o.file
	if path == "" {
		dir, err := x.outFolder(&waitOpts{out: o.out})
		if err != nil {
			return nil, err
		}
		path = filepath.Join(dir, sampleName(short, s.Voice, s.ContentType))
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, folderFailure(dir, err)
	}
	link, err := sampleLink(ctx, c, card.ID, s.Voice)
	if err != nil {
		return nil, err
	}
	// A part left under this name may be of another voice, so a sample is
	// always fetched whole.
	if err := os.Remove(partName(path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, folderFailure(dir, err)
	}
	if err := x.download(ctx, c, agentapi.File{URL: link, ContentType: s.ContentType, Bytes: s.SizeBytes}, path); err != nil {
		return nil, downloadFailure(err, "the sample")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, folderFailure(dir, err)
	}
	return sampleOut{Model: card.ID, Voice: s.Voice, Path: path, ContentType: s.ContentType, Bytes: info.Size()}, nil
}

// sampleLink is where the audio route of a sample redirects to: a link of
// the bucket, good for minutes.
func sampleLink(ctx context.Context, c *client.Client, model, voice string) (string, error) {
	resp, err := c.Open(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathVoiceSampleAudio, Auth: client.Anonymous,
		Query: url.Values{"model": {model}, "voice": {voice}}, Redirect: true})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	u, err := resp.Location()
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return "", fail(agentapi.ErrBadResponse, "framy answered the sample of %s with %d and no link to it", voice, resp.StatusCode)
	}
	return u.String(), nil
}

// maxVoiceInName bounds a voice's id in a file's name.
const maxVoiceInName = 80

// sampleName is the file of a sample: <model>-<voice>.<ext>. A voice's id
// is a maker's own string, so anything but letters, digits, . _ and - is a
// - in the name.
func sampleName(model, voice, ct string) string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
				return r
			}
			return '-'
		}, s)
	}
	v := clean(voice)
	if len(v) > maxVoiceInName {
		v = v[:maxVoiceInName]
	}
	m := clean(model[strings.LastIndex(model, "/")+1:])
	return strings.TrimLeft(m, ".-") + "-" + v + extOf(ct)
}

// voicesOut is framy voices as it prints.
type voicesOut agentapi.ModelVoices

func (v voicesOut) writeText(w io.Writer) {
	short := orDefault(v.ShortID, v.Model)
	fmt.Fprintf(w, "%s (%s): %s\n", short, v.Model, plural(len(v.Voices), "voice"))
	if s := v.Speaking; s != nil {
		var parts []string
		if s.MaxChars > 0 {
			parts = append(parts, fmt.Sprintf("a run reads at most %d characters", s.MaxChars))
		}
		if len(s.Languages) > 0 {
			parts = append(parts, "languages: "+strings.Join(s.Languages, ", "))
		}
		if len(parts) > 0 {
			fmt.Fprintln(w, strings.Join(parts, "; "))
		}
	}
	// A column of what no voice has is left out.
	cols := []struct {
		head string
		of   func(agentapi.ModelVoice) string
	}{
		{"voice", func(v agentapi.ModelVoice) string { return v.Voice }},
		{"name", func(v agentapi.ModelVoice) string { return v.Name }},
		{"language", func(v agentapi.ModelVoice) string { return v.Language }},
		{"gender", func(v agentapi.ModelVoice) string { return v.Gender }},
		{"age", func(v agentapi.ModelVoice) string { return v.Age }},
		{"tones", func(v agentapi.ModelVoice) string { return strings.Join(v.Tones, ", ") }},
		{"uses", func(v agentapi.ModelVoice) string { return strings.Join(v.Uses, ", ") }},
		{"group", func(v agentapi.ModelVoice) string { return v.Group }},
		{"sample", func(v agentapi.ModelVoice) string {
			if v.Sample {
				return "yes"
			}
			return "no"
		}},
	}
	used := cols[:0]
	for _, col := range cols {
		if slices.ContainsFunc(v.Voices, func(v agentapi.ModelVoice) bool { return col.of(v) != "" }) {
			used = append(used, col)
		}
	}
	if len(v.Voices) > 0 {
		fmt.Fprintln(w)
		head := make([]string, len(used))
		for i, col := range used {
			head[i] = "  " + col.head
			if i > 0 {
				head[i] = col.head
			}
		}
		rows := [][]string{head}
		for _, voice := range v.Voices {
			row := make([]string, len(used))
			for i, col := range used {
				row[i] = col.of(voice)
			}
			row[0] = "  " + row[0]
			rows = append(rows, row)
		}
		writeTable(w, rows)
	}
	if v.AnyID {
		fmt.Fprintln(w, "\nthe model also takes another voice's id as --voice")
	}
	if v.SamplesError != "" {
		fmt.Fprintf(w, "\nthe samples could not be read: %s\n", v.SamplesError)
	}
	if slices.ContainsFunc(v.Voices, func(v agentapi.ModelVoice) bool { return v.Sample }) {
		fmt.Fprintf(w, "\nframy voices %s --sample <voice> fetches a recording, free\n", short)
	}
}

// sampleOut is framy voices --sample as it prints.
type sampleOut agentapi.SampleResult

func (s sampleOut) writeText(w io.Writer) {
	fmt.Fprintf(w, "%s (%s, %s)\n", s.Path, s.ContentType, bytesText(s.Bytes))
}
