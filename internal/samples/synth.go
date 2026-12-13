// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/price"
	"github.com/asterfield-dev/framy/internal/providers/openrouter"
)

// The voices no maker publishes a sample of are synthesized once on the
// owner's OpenRouter key, each reading one short line in the language of the
// voice, and kept as the sample (docs/design.md, Voice samples). Nothing
// here spends a cent until Synthesizer.Run is called: the command that calls
// it does so only with an explicit flag, after Plan was shown.

// Lines are the text of a sample by language, one short greeting of 30 to 53
// characters, except Chinese (15), Japanese (22) and Korean (23), which
// say the same in fewer. Long enough to hear a voice,
// short enough that every sample on every model costs well under a dollar in
// all (owner, 2 December 2026).
var Lines = map[string]string{
	"ar": "مرحبا، هذه عينة قصيرة من صوتي.",
	"cs": "Dobrý den, toto je krátká ukázka mého hlasu.",
	"da": "Goddag, dette er en kort prøve på min stemme.",
	"de": "Guten Tag, das ist eine kurze Hörprobe meiner Stimme.",
	"en": "Hello, this is a short sample of how I sound.",
	"es": "Hola, esta es una breve muestra de mi voz.",
	"fi": "Hei, tämä on lyhyt näyte äänestäni.",
	"fr": "Bonjour, voici un court extrait de ma voix.",
	"hi": "नमस्ते, यह मेरी आवाज़ का एक छोटा सा नमूना है।",
	"hu": "Üdvözlöm, ez egy rövid hangminta a hangomról.",
	"id": "Halo, ini adalah contoh singkat suara saya.",
	"it": "Ciao, questo è un breve esempio della mia voce.",
	"ja": "こんにちは、これは私の声の短いサンプルです。",
	"ko": "안녕하세요, 제 목소리의 짧은 샘플입니다.",
	"nb": "Hei, dette er en kort prøve på stemmen min.",
	"nl": "Hallo, dit is een kort voorbeeld van mijn stem.",
	"pl": "Dzień dobry, to jest krótka próbka mojego głosu.",
	"pt": "Olá, esta é uma breve amostra da minha voz.",
	"ru": "Здравствуйте, это короткий образец моего голоса.",
	"sv": "Hej, det här är ett kort prov på min röst.",
	"tr": "Merhaba, bu sesimin kısa bir örneğidir.",
	"uk": "Вітаю, це короткий зразок мого голосу.",
	"zh": "你好，这是我声音的一小段示范。",
}

// kokoro names the language of a Kokoro voice by the first letter of its id
// (af_heart: American English female, jf_alpha: Japanese female).
var kokoro = map[byte]string{'a': "en", 'b': "en", 'e': "es", 'f': "fr", 'h': "hi", 'i': "it", 'j': "ja", 'p': "pt", 'z': "zh"}

// locale is the start of a Microsoft MAI voice id: de-DE-Klaus:MAI-Voice-2.1.
var locale = regexp.MustCompile(`^([a-z]{2,3})-[A-Z]{2}-`)

// voxtral names the language of a Voxtral preset by the start of its id
// (en_paul_happy, gb_oliver_sad, fr_marie_neutral); the voice_N ids say none.
var voxtral = map[string]string{"en": "en", "gb": "en", "fr": "fr"}

// qwenOwn is a Qwen-Audio voice that speaks one language, which ends its id,
// a region after it where there is one: qwen-audio-3.1-tts-flash-veter_ru,
// qwen-audio-3.1-tts-flash-brisa_es_mx.
var qwenOwn = regexp.MustCompile(`^qwen-audio-[0-9.]+-tts-[a-z]+-[a-z]+_([a-z]{2,3})(?:_[a-z]{2})?$`)

// qwenCodes are the codes of a Qwen-Audio voice's id that framy writes
// otherwise: Alibaba calls solglimt_nn Norwegian and hiraya_tl Filipino,
// and framy writes Norwegian nb and Filipino fil (catalog/overlay.yaml).
var qwenCodes = map[string]string{"nn": "nb", "tl": "fil"}

// VoiceLanguage is the language a voice speaks, where its id says so: a MAI
// voice's locale, a Kokoro voice's first letter, the end of a Deepgram id
// (aura-2-thalia-en), the start of a Voxtral preset's, the end of a
// Qwen-Audio voice of one language (veter_ru; brisa_es_mx is es); "" for
// every other voice.
func VoiceLanguage(model, voice string) string {
	switch {
	case strings.HasPrefix(model, "qwen/"):
		if m := qwenOwn.FindStringSubmatch(voice); m != nil {
			if code, ok := qwenCodes[m[1]]; ok {
				return code
			}
			return m[1]
		}
	case strings.HasPrefix(model, "microsoft/"):
		if m := locale.FindStringSubmatch(voice); m != nil {
			return m[1]
		}
	case model == "hexgrad/kokoro-82m":
		if len(voice) >= 3 && voice[2:3] == "_" {
			return kokoro[voice[0]]
		}
	case strings.HasPrefix(model, "deepgram/"):
		if i := strings.LastIndexByte(voice, '-'); i >= 0 && len(voice)-i == 3 {
			if _, ok := Lines[voice[i+1:]]; ok {
				return voice[i+1:]
			}
		}
	case strings.HasPrefix(model, "mistralai/"):
		prefix, _, _ := strings.Cut(voice, "_")
		return voxtral[prefix]
	}
	return ""
}

// LanguageOf is the language of the line a voice's sample reads: the voice's
// own where its id (VoiceLanguage) or its maker's documentation (known) says
// it and framy has a line in it, else English, the language every model has a
// voice for; a model whose voices each speak their own language and of which
// neither says which would be read by an English line, which is the plan's one
// guess (docs/design.md).
func LanguageOf(model, voice string) string {
	lang := VoiceLanguage(model, voice)
	if lang == "" {
		for _, v := range VoicesKnown(model, nil) {
			if v.Voice == voice {
				lang, _, _ = strings.Cut(v.Language, "-")
				break
			}
		}
	}
	if _, ok := Lines[lang]; !ok {
		return "en"
	}
	return lang
}

// Planned is one voice to synthesize.
type Planned struct {
	Model, Voice, Language, Text string
	// Format is the response_format asked for: mp3, wav where the model has
	// no mp3, or pcm where it makes nothing else and the rate of it is known
	// (HeyGen's), which framy puts in a WAV at PCMRate. A model whose PCM
	// has no known rate cannot be played by a browser and is skipped.
	Format  string
	PCMRate int
	USD     float64
	Kind    price.Kind
	Note    string
}

// Skip is a model or a voice the plan leaves out and why.
type Skip struct {
	Model  string
	Voices int
	Why    string
}

// Plan is what a synthesis would do and what the estimate says it costs.
type Plan struct {
	Items   []Planned
	Skipped []Skip
	// USD is the sum of the estimates, each the most its run can cost, so
	// the total does not come out low. Unpriced is how many items have no
	// price, and are not in the sum.
	USD      float64
	Unpriced int
}

// Have says whether a voice already has a sample, or a public file of one is
// named, so nothing needs to be made for it.
type Have func(model, voice string) bool

// BuildPlan lists the voices of the shown voice models that have no sample,
// the line each reads, and what it costs on OpenRouter at the catalog's
// rates. A model that its maker is shutting down is left out: a voice no one
// will be able to run needs no sample. A model whose voice is free text or
// not named (Fish's library, Seed Audio) has no list of voices to go through.
func BuildPlan(models []catalog.Model, have Have, now time.Time) Plan {
	var p Plan
	for _, m := range models {
		if m.Kind != catalog.Speech {
			continue
		}
		voices := VoicesOf(m)
		if len(voices) == 0 {
			continue
		}
		missing := slices.DeleteFunc(slices.Clone(voices), func(v string) bool { return Excluded(v) || have(m.ID, v) })
		if len(missing) == 0 {
			continue
		}
		if d := m.Traits.Deprecated; d != nil {
			why := "its maker deprecated it"
			if d.ShutsDown != "" {
				why = "its maker is shutting it down on " + d.ShutsDown
			}
			p.Skipped = append(p.Skipped, Skip{Model: m.ID, Voices: len(missing), Why: why})
			continue
		}
		of, ok := openRouterOffer(m)
		if !ok {
			p.Skipped = append(p.Skipped, Skip{Model: m.ID, Voices: len(missing), Why: "no OpenRouter offer to run it on"})
			continue
		}
		// The synthesis runs on OpenRouter, so it makes only the voices
		// OpenRouter's offer takes. Another provider's voices of the model
		// (fal.ai's HeyGen voices are other names) are left out.
		takes := VoicesOf(catalog.Model{Offers: []catalog.Offer{of}})
		if elsewhere := slices.DeleteFunc(slices.Clone(missing), func(v string) bool { return slices.Contains(takes, v) }); len(elsewhere) > 0 {
			p.Skipped = append(p.Skipped, Skip{Model: m.ID, Voices: len(elsewhere), Why: "voices OpenRouter does not take, only another provider"})
			missing = slices.DeleteFunc(missing, func(v string) bool { return !slices.Contains(takes, v) })
			if len(missing) == 0 {
				continue
			}
		}
		format, rate, ok := formatOf(of)
		if !ok {
			p.Skipped = append(p.Skipped, Skip{Model: m.ID, Voices: len(missing), Why: "OpenRouter serves it as raw PCM at a rate framy does not know, which no browser plays"})
			continue
		}
		for _, v := range missing {
			lang := LanguageOf(m.ID, v)
			it := Planned{Model: m.ID, Voice: v, Language: lang, Text: Lines[lang], Format: format, PCMRate: rate}
			settings := map[string]any{"voice": v}
			if format != "" {
				settings["response_format"] = format
			}
			est := price.Of(m, paid(of), price.Request{Prompt: it.Text, Settings: settings, Now: now})
			it.Kind = est.Kind
			switch {
			case est.Kind == price.Unknown || len(est.Unknown) > 0:
				it.Note = "price unknown"
				p.Unpriced++
			default:
				it.USD = est.Most()
				p.USD += it.USD
			}
			if est.Free {
				it.Note = "free variant"
			}
			p.Items = append(p.Items, it)
		}
	}
	sort.SliceStable(p.Items, func(i, j int) bool { return p.Items[i].Model < p.Items[j].Model })
	return p
}

// paid is the offer without the free variants of its routes. The synthesis
// asks for the model's own id, which is billed (a free variant is another id,
// with limits of its own), so pricing it free would show $0 for runs that
// cost money.
func paid(of catalog.Offer) catalog.Offer {
	of.Routes = slices.Clone(of.Routes)
	for i := range of.Routes {
		of.Routes[i].Free = nil
	}
	return of
}

func openRouterOffer(m catalog.Model) (catalog.Offer, bool) {
	for _, of := range m.Offers {
		if of.Provider == catalog.OpenRouter {
			return of, true
		}
	}
	return catalog.Offer{}, false
}

// formatOf picks mp3, then wav, among the formats the offer takes, and then
// raw PCM where its rate is known (rate is that rate); "" when the offer
// names no format, which asks for the model's own. ok is false when only
// formats no browser plays are left.
func formatOf(of catalog.Offer) (format string, rate int, ok bool) {
	p, listed := of.Params["response_format"]
	if !listed || p.Type != catalog.Enum {
		return "", 0, true
	}
	for _, want := range []string{"mp3", "wav"} {
		for _, v := range p.Values {
			if s, _ := v.(string); s == want {
				return want, 0, true
			}
		}
	}
	for _, v := range p.Values {
		if s, _ := v.(string); s == "pcm" {
			if rate := openrouter.PCMRate(of); rate > 0 {
				return "pcm", rate, true
			}
		}
	}
	return "", 0, false
}

// Synthesizer makes the samples of a Plan on OpenRouter, on framy's own key.
// It exists for one command, run once, and only with the owner's go.
type Synthesizer struct {
	HTTP *http.Client
	// Base is OpenRouter's API, https://openrouter.ai/api/v1.
	Base string
	// Key is the owner's OpenRouter key; it never goes into a log or an error.
	Key       string
	UserAgent string
	Records   Records
	Bucket    Bucket
	Prefix    string
	Log       *slog.Logger
	Now       func() time.Time
}

// Result is what a synthesis did.
type Result struct {
	Made, Skipped, Failed int
	// SpentUSD is the sum of the estimates of the runs that were made, not
	// what OpenRouter charged, which a speech answer does not say.
	SpentUSD float64
}

// MaxInRow is how many runs in a row may fail before the synthesis stops: a
// key that is refused or an account with no credits fails every run, and each
// is a request.
const MaxInRow = 3

// Run synthesizes the plan's items one after another. A voice that already
// has a sample is skipped, so a second run pays for nothing it did before.
// It stops when budgetUSD, the sum of the estimates of what it has made,
// would be passed, or MaxInRow runs fail in a row.
func (s *Synthesizer) Run(ctx context.Context, p Plan, budgetUSD float64) (Result, error) {
	var res Result
	row := 0
	for _, it := range p.Items {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if _, err := s.Records.Get(ctx, it.Model, it.Voice); err == nil {
			res.Skipped++
			continue
		} else if !errors.Is(err, ErrNotFound) {
			return res, err
		}
		if it.Note == "price unknown" || res.SpentUSD+it.USD > budgetUSD {
			res.Skipped++
			s.Log.Warn("voice samples: not made, over the budget or unpriced", "model", it.Model, "voice", it.Voice, "note", it.Note)
			continue
		}
		if err := s.one(ctx, it); err != nil {
			res.Failed++
			row++
			s.Log.Error("voice samples: a voice could not be synthesized", "model", it.Model, "voice", it.Voice, "error", err)
			if row >= MaxInRow {
				return res, fmt.Errorf("stopped after %d runs failed in a row, the last on %s: %w", row, it.Model, err)
			}
			continue
		}
		row = 0
		res.Made++
		res.SpentUSD += it.USD
	}
	return res, nil
}

func (s *Synthesizer) one(ctx context.Context, it Planned) error {
	body := map[string]any{"model": it.Model, "input": it.Text, "voice": it.Voice}
	if it.Format != "" {
		body["response_format"] = it.Format
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Base+"/audio/speech", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	req.Header.Set("Content-Type", "application/json")
	if s.UserAgent != "" {
		req.Header.Set("User-Agent", s.UserAgent)
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return redact(err, s.Key)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	if err != nil {
		return redact(err, s.Key)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("openrouter answered %s", resp.Status)
	}
	if len(data) > MaxBytes {
		return fmt.Errorf("the sound is longer than %d bytes", MaxBytes)
	}
	if ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); ct == "application/json" || strings.HasPrefix(ct, "text/") {
		return fmt.Errorf("openrouter answered with %s, not a sound", ct)
	}
	if it.Format == "pcm" && it.PCMRate > 0 && !bytes.HasPrefix(data, []byte("RIFF")) {
		// Raw PCM has no header a browser can read: it is put in a WAV, as the
		// speech adapter does.
		data = openrouter.WAV(data, it.PCMRate)
	}
	ct := SoundType(data)
	if ct == "" {
		return errors.New("the answer is not a sound framy serves")
	}
	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	smp := Sample{
		Model: it.Model, Voice: it.Voice, Origin: Synthesized,
		Key: KeyOf(s.Prefix, checksum, ct), ContentType: ct, Size: int64(len(data)), Checksum: checksum, FetchedAt: now,
	}
	if err := Put(ctx, s.Bucket, smp, data); err != nil {
		return fmt.Errorf("keep the sound: %w", err)
	}
	return s.Records.Save(ctx, smp)
}

// redact keeps the key out of an error: a transport error quotes the URL and
// never the header, but this error is logged, so it is made sure.
func redact(err error, key string) error {
	if key == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), key, "[key]"))
}

// Coverage reads which voices of the models have a sample kept, and which
// have a public file named by a source and not yet kept.
func Coverage(ctx context.Context, models []catalog.Model, recs Records, sources []Source) (kept, named map[[2]string]bool, err error) {
	kept, named = map[[2]string]bool{}, map[[2]string]bool{}
	for _, m := range models {
		if m.Kind != catalog.Speech {
			continue
		}
		rows, err := recs.List(ctx, m.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			kept[[2]string{m.ID, r.Voice}] = true
		}
		voices := VoicesOf(m)
		for _, src := range sources {
			urls, err := src.URLs(ctx, m.ID, voices)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", src.Name(), err)
			}
			for v := range urls {
				if len(voices) == 0 || takesTextVoice(m) || slices.Contains(voices, v) {
					named[[2]string{m.ID, v}] = true
				}
			}
		}
	}
	return kept, named, nil
}

// WritePlan prints a plan for the owner: the lines that will be read, every
// voice with the model, the language, the format and its estimate, what is
// left out and why, and the total against the budget.
func WritePlan(w io.Writer, p Plan, budgetUSD float64) {
	langs := map[string]bool{}
	models := map[string]int{}
	perModel := map[string]float64{}
	for _, it := range p.Items {
		langs[it.Language] = true
		models[it.Model]++
		perModel[it.Model] += it.USD
	}
	fmt.Fprintf(w, "Voice samples to synthesize on OpenRouter: %d voices on %d models\n\n", len(p.Items), len(models))
	fmt.Fprintln(w, "Lines read (one per language):")
	for _, l := range sortedLangs(langs) {
		fmt.Fprintf(w, "  %s  %s\n", l, Lines[l])
	}
	fmt.Fprintln(w, "\nPer model:")
	for _, m := range sortedModels(models) {
		fmt.Fprintf(w, "  %-40s %3d voices  $%.4f\n", m, models[m], perModel[m])
	}
	fmt.Fprintln(w, "\nEvery voice (model, voice, language, format, most the run can cost):")
	for _, it := range p.Items {
		note := ""
		if it.Note != "" {
			note = "  (" + it.Note + ")"
		}
		fmt.Fprintf(w, "  %-36s %-34s %-3s %-4s $%.6f%s\n", it.Model, it.Voice, it.Language, it.Format, it.USD, note)
	}
	if len(p.Skipped) > 0 {
		fmt.Fprintln(w, "\nLeft out:")
		for _, s := range p.Skipped {
			fmt.Fprintf(w, "  %-40s %3d voices: %s\n", s.Model, s.Voices, s.Why)
		}
	}
	fmt.Fprintf(w, "\nTotal: %d voices, $%.4f at the most (budget $%.2f)", len(p.Items), p.USD, budgetUSD)
	if p.Unpriced > 0 {
		fmt.Fprintf(w, "; %d have no price and are not in the sum", p.Unpriced)
	}
	fmt.Fprintln(w)
	if len(p.Items) > 0 {
		if p.USD > budgetUSD {
			fmt.Fprintf(w, "The total is over the budget: to make all of them, run with --budget %.2f, the first figure above the total.\n", SuggestedBudget(p.USD))
		} else {
			fmt.Fprintf(w, "The budget covers the total; --budget %.2f is the first figure above it.\n", SuggestedBudget(p.USD))
		}
	}
}

// SuggestedBudget is the first whole cent above the total, so a run made with
// it stops for no voice of the plan, which a budget equal to the total could
// for the rounding of the sum.
func SuggestedBudget(totalUSD float64) float64 {
	return (math.Ceil(totalUSD*100) + 1) / 100
}

func sortedLangs(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedModels(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
