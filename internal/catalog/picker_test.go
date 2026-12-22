// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/i18n"
)

// The picker's families of the real catalog: the order inside a row, the
// outdated variants and what took their place, the variant a row opens on.
func TestThePickerArrangesTheCatalog(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	family := func(id string) Family {
		t.Helper()
		f := modelByID(t, snap, id).Traits.Family
		if f == nil {
			t.Fatalf("%s has no family", id)
		}
		return *f
	}
	row := func(fam string) []string {
		var ids []string
		for _, m := range snap.Models {
			if f := m.Traits.Family; f != nil && f.ID == fam && shown(m) {
				ids = append(ids, m.ID)
			}
		}
		slices.SortFunc(ids, func(a, b string) int { return family(a).Rank - family(b).Rank })
		return ids
	}

	if got, want := row("flux"), []string{
		"black-forest-labs/flux-3-1-image", "black-forest-labs/flux-3-image", "black-forest-labs/flux-3-image-klein", "black-forest-labs/flux.2-max",
		"black-forest-labs/flux.2-pro", "black-forest-labs/flux.2-flex", "black-forest-labs/flux.2-klein-4b",
	}; !slices.Equal(got, want) {
		t.Errorf("FLUX row = %v", got)
	}
	// V4.1 Flash V2, an update of Flash (4.1.1), comes after the stronger V4.1.
	if got := row("recraft"); !slices.Equal(got[:3], []string{"recraft/recraft-v4.1-pro", "recraft/recraft-v4.1", "recraft/recraft-v4.1-flash-v2"}) {
		t.Errorf("Recraft row = %v", got)
	}
	for id, by := range map[string]string{
		// The same tier of a newer generation.
		"black-forest-labs/flux-3-image": "black-forest-labs/flux-3-1-image",
		"google/gemini-3.1-flash-image":  "google/gemini-nano-banana-3",
		"google/gemini-nano-banana-2.1":  "google/gemini-nano-banana-3",
		"recraft/recraft-v4-pro-vector":  "recraft/recraft-v4.1-pro-vector",
		"recraft/recraft-v4.1-flash":     "recraft/recraft-v4.1-flash-v2",
		"microsoft/mai-image-2.6":        "microsoft/mai-image-2.7",
		"microsoft/mai-image-2.6-flash":  "microsoft/mai-image-2.7-flash",
		// 2.5 gave way to 2.6 (owner, 1 December 2026): no keep.
		"openai/gpt-image-2.5-sunburst": "openai/gpt-image-2.6-sunburst",
		"openai/gpt-image-2.5-flare":    "openai/gpt-image-2.6-flare",
		// A plain variant gives way to the newest of any tier, and a
		// deprecated one to the successor its maker names (GPT Image 2:
		// both).
		"openai/gpt-image-2": "openai/gpt-image-2.6-sunburst",
		"recraft/recraft-v3": "recraft/recraft-v4.1",
		// FLUX Video Edit (owner, 13 December 2026); Upscale stays a tool of the row.
		"black-forest-labs/flux-video-edit": "black-forest-labs/flux-3-1-video",
		"recraft/recraft-v2":                "recraft/recraft-v4.1",
		"minimax/hailuo-2.3":                "minimax/hailuo-3",
		// FLUX is newest_only: 3.1 outdates every tier of 3 and 2 (owner, 14
		// December 2026).
		"black-forest-labs/flux-3-image-klein": "black-forest-labs/flux-3-1-image",
		"black-forest-labs/flux.2-max":         "black-forest-labs/flux-3-1-image",
		"black-forest-labs/flux.2-pro":         "black-forest-labs/flux-3-1-image",
		"black-forest-labs/flux.2-flex":        "black-forest-labs/flux-3-1-image",
		"black-forest-labs/flux.2-klein-4b":    "black-forest-labs/flux-3-1-image",
		// Seedream is newest_only: 5.5 outdates Pro, Flash and Lite of 5.0
		// (owner, 14 December 2026).
		"bytedance-seed/seedream-5-0-pro":   "bytedance-seed/seedream-5-5",
		"bytedance-seed/seedream-5-0-flash": "bytedance-seed/seedream-5-5",
		"bytedance-seed/seedream-5-0-lite":  "bytedance-seed/seedream-5-5",
		"bytedance-seed/seedream-4.5":       "bytedance-seed/seedream-5-5",
		// Qwen Image 2.1 and Wan 2.7 Image, in Qwen Image's row (owner, 14
		// December 2026).
		"qwen/qwen-image-2.1-pro":   "qwen/qwen-image-3-pro",
		"qwen/qwen-image-2.1-turbo": "qwen/qwen-image-3-pro",
		"alibaba/wan-2.7-image":     "qwen/qwen-image-3",
		"alibaba/wan-2.7-image-pro": "qwen/qwen-image-3-pro",
		// Nano Banana is newest_only: 3 outdates Pro and 2 Lite, of other
		// tiers (owner, 10 December 2026).
		"google/gemini-3-pro-image":          "google/gemini-nano-banana-3",
		"google/gemini-3.1-flash-lite-image": "google/gemini-nano-banana-3",
		"x-ai/grok-imagine-video":            "x-ai/grok-imagine-video-1.5",
		// Seedance 2.6 outdates the plain ones, and 2.6 Flash the fast ones
		// (owner, 22 December 2026).
		"bytedance/seedance-2.5":       "bytedance/seedance-2.6",
		"bytedance/seedance-2.0":       "bytedance/seedance-2.6",
		"bytedance/seedance-2.5-flash": "bytedance/seedance-2.6-flash",
		"bytedance/seedance-2.0-fast":  "bytedance/seedance-2.6-flash",
		"bytedance/seedance-2.0-mini":  "bytedance/seedance-2.6-flash",
		"tbc/mischief-1":               "tbc/mischief-2",
		"kling/kling-o3-4k":            "kling/kling-4.5",
		// Aurora 1.0 (owner, 14 December 2026).
		"creatify/aurora": "creatify/aurora-2",
	} {
		if got := family(id).OutdatedBy; got != by {
			t.Errorf("%s outdated by %q, want %s", id, got, by)
		}
	}
	// Omni 1.1 is hidden from 20 November, 13 days before Google shuts it
	// down; before that it gave way to the successor Google names.
	early := Build(fixtureUpstream(t), embeddedFiles(t), time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC))
	if f := modelByID(t, early, "google/gemini-omni-1.1-flash").Traits.Family; f == nil || f.OutdatedBy != "google/gemini-omni-1.2-flash" {
		t.Errorf("omni 1.1 family = %+v; 1.2 takes its place", f)
	}
	// A newer generation of another tier leaves a variant current: V4.1 does
	// not outdate V4 Styles, a way to draw of its own. A variant the overlay
	// keeps stays current too.
	for _, id := range []string{
		"recraft/recraft-v4-styles",
	} {
		if by := family(id).OutdatedBy; by != "" {
			t.Errorf("%s is outdated by %s", id, by)
		}
	}
	for fam, want := range map[string]string{
		"flux": "black-forest-labs/flux-3-1-image", "recraft": "recraft/recraft-v4.1", "mai": "microsoft/mai-image-2.7",
		"wan": "alibaba/wan-3.0", "seedance": "bytedance/seedance-2.6", "krea-3": "krea/krea-3", "kling": "kling/kling-4.5",
		"grok-image": "x-ai/grok-imagine-image-2.0",
		// The row opens on 2.6 (owner, 6 November).
		"gpt-image": "openai/gpt-image-2.6-sunburst",
	} {
		var defaults []string
		for _, id := range row(fam) {
			if family(id).Default {
				defaults = append(defaults, id)
			}
		}
		if !slices.Equal(defaults, []string{want}) {
			t.Errorf("%s opens on %v, want %s", fam, defaults, want)
		}
	}
	if f := family("recraft/recraft-v4.1-pro-vector"); f.Name != "Recraft" || f.Tool != "vector" || f.Of != "recraft/recraft-v4.1-pro" || f.Format != "vector" || f.Label != "V4.1 Pro Vector" {
		t.Errorf("Recraft V4.1 Pro Vector = %+v", f)
	}

	wan, prime := modelByID(t, snap, "alibaba/wan-3.0"), modelByID(t, snap, "alibaba/wan-3.0-prime")
	if wan.Traits.Fast != prime.ID || prime.Traits.FastOf != wan.ID || prime.Traits.Family != nil {
		t.Errorf("Wan 3.0 fast = %q, Prime fast of %q", wan.Traits.Fast, prime.Traits.FastOf)
	}

	for id, maker := range map[string]string{
		"x-ai/grok-imagine-image-2.0":     "SpaceXSI",
		"x-ai/grok-imagine-video-1.5":     "SpaceXSI",
		"bytedance-seed/seedream-5-0-pro": "ByteDance", "bytedance/seedance-2.5": "ByteDance",
	} {
		if got := modelByID(t, snap, id).Maker; got != maker {
			t.Errorf("%s is made by %q, want %s", id, got, maker)
		}
	}
	if got := modelByID(t, snap, "minimax/hailuo-3-max").Name; got != "Hailuo H3 Max" {
		t.Errorf("Hailuo H3 Max is named %q", got)
	}

	picks := map[string][]string{}
	for _, m := range snap.Models {
		for sit, place := range m.Traits.Recommend {
			for len(picks[sit]) < place {
				picks[sit] = append(picks[sit], "")
			}
			picks[sit][place-1] = m.ID
		}
	}
	want := map[string][]string{
		ForImage:      {"microsoft/mai-image-2.7-flash", "google/gemini-nano-banana-3", "openai/gpt-image-2.6-flare"},
		ForManyPhotos: {"black-forest-labs/flux-3-1-image", "google/gemini-nano-banana-3", "openai/gpt-image-2.6-flare"},
		ForVideo:      {"black-forest-labs/flux-3-1-video", "meta/muse-video-2", "alibaba/happywan"},
		ForVideoEdit:  {"black-forest-labs/flux-video-edit", "runway/aleph-2", "bytedance/seedance-2.6"},
		ForSpeech:     {"fish-audio/s3-pro", "google/gemini-3.8-flash-tts", "elevenlabs/eleven-v4"},
	}
	if !reflect.DeepEqual(picks, want) {
		t.Errorf("suggestions = %v", picks)
	}
}

// Only shown models count: a hidden one neither outdates another nor takes
// a place, and a suggestion that is gone leaves no hole in the places.
func TestThePickerCountsShownModelsOnly(t *testing.T) {
	model := func(id string, gen, tier string, hidden string) Model {
		return Model{ID: id, Kind: Image, Hidden: hidden, Offers: []Offer{{ID: "openrouter:" + id}},
			Traits: Traits{Family: &Family{ID: "x", Gen: gen, Tier: tier, Label: gen}}}
	}
	models := []Model{
		model("a/x-1", "1", PlainTier, ""),
		model("a/x-2", "2", PlainTier, "withdrawn"),
		model("a/x-3-pro", "3", "pro", ""),
	}
	o := Overlay{
		Families:  map[string]FamilyInfo{"x": {Name: "X", Default: "a/x-1"}},
		Tiers:     []string{PlainTier, "pro"},
		Recommend: map[string][]string{ForImage: {"a/x-2", "a/x-3-pro"}},
	}
	var warnings []string
	arrange(models, o, nil, func(format string, args ...any) { warnings = append(warnings, format) })
	if by := models[0].Traits.Family.OutdatedBy; by != "a/x-3-pro" {
		t.Errorf("x 1 outdated by %q", by)
	}
	if models[0].Traits.Family.Default || !models[2].Traits.Family.Default {
		t.Errorf("the row opens on an outdated variant")
	}
	if got := models[2].Traits.Recommend; !maps.Equal(got, map[string]int{ForImage: 1}) {
		t.Errorf("places = %v", got)
	}
	if len(warnings) != 2 || !strings.Contains(warnings[0], "opens on") || !strings.Contains(warnings[1], "hidden") {
		t.Errorf("warnings = %q", warnings)
	}
}

// A deprecated variant gives way to its successor in the family, whatever
// the generations say; a kept one stays current; and a family whose every
// variant is deprecated still opens on one.
func TestThePickerFollowsDeprecations(t *testing.T) {
	model := func(id, fam, gen, tier string) Model {
		return Model{ID: id, Kind: Video, Featured: true, Offers: []Offer{{ID: "openrouter:" + id}},
			Traits: Traits{Family: &Family{ID: fam, Gen: gen, Tier: tier, Label: gen}}}
	}
	models := []Model{
		model("a/x-1-pro", "x", "1", "pro"),
		model("a/x-2-mini", "x", "2", "mini"),
		model("a/x-2", "x", "2", PlainTier),
		model("a/x-3", "x", "3", PlainTier),
		model("a/y-1", "y", "1", PlainTier),
		model("a/y-1-fast", "y", "1", "fast"),
	}
	models[0].Traits.Deprecated = &Deprecation{Successor: "a/x-2-mini"}
	models[2].Traits.Family.Keep = "makes 4K"
	models[4].Traits.Deprecated = &Deprecation{Successor: "a/x-3"}
	models[5].Traits.Deprecated = &Deprecation{Successor: "a/x-3", ShutsDown: "2027-01-01"}
	o := Overlay{
		Families:  map[string]FamilyInfo{"x": {Name: "X"}, "y": {Name: "Y"}},
		Tiers:     []string{"mini", "fast", PlainTier, "pro"},
		Recommend: map[string][]string{ForVideo: {"a/y-1", "a/y-1-fast"}},
	}
	var warnings []string
	arrange(models, o, nil, func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) })
	for i, want := range []string{"a/x-2-mini", "", "", "", "", ""} {
		if got := models[i].Traits.Family.OutdatedBy; got != want {
			t.Errorf("%s outdated by %q, want %q", models[i].ID, got, want)
		}
	}
	if !models[3].Traits.Family.Default {
		t.Errorf("x opens elsewhere than its newest current variant")
	}
	if !models[4].Traits.Family.Default {
		t.Errorf("y, all deprecated, opens on nothing")
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "shuts down on 2027-01-01") {
		t.Errorf("warnings = %q", warnings)
	}
}

// In a newest_only family every variant gives way to the newest generation,
// whatever its tier, as a plain one does elsewhere; a kept one stays.
func TestThePickerKeepsOnlyTheNewestOfANewestOnlyFamily(t *testing.T) {
	model := func(id, fam, gen, tier string) Model {
		return Model{ID: id, Kind: Image, Offers: []Offer{{ID: "openrouter:" + id}},
			Traits: Traits{Family: &Family{ID: fam, Gen: gen, Tier: tier, Label: gen}}}
	}
	models := []Model{
		model("a/x-1-pro", "x", "1", "pro"),
		model("a/x-2-lite", "x", "2", "lite"),
		model("a/x-2-mini", "x", "2", "mini"),
		model("a/x-3", "x", "3", "flash"),
		model("a/y-1-pro", "y", "1", "pro"),
		model("a/y-2", "y", "2", "flash"),
	}
	models[2].Traits.Family.Keep = "the cheapest"
	o := Overlay{
		Families: map[string]FamilyInfo{"x": {Name: "X", NewestOnly: true}, "y": {Name: "Y"}},
		Tiers:    []string{"mini", "lite", "flash", "pro"},
	}
	arrange(models, o, nil, func(string, ...any) {})
	for i, want := range []string{"a/x-3", "a/x-3", "", "", "", ""} {
		if got := models[i].Traits.Family.OutdatedBy; got != want {
			t.Errorf("%s outdated by %q, want %q", models[i].ID, got, want)
		}
	}
}

// A maker's tool sits in its model's row after the models, and only a newer
// tool of the same name outdates it.
func TestThePickerPutsAToolInItsModelsRow(t *testing.T) {
	model := func(id, gen, tool string) Model {
		return Model{ID: id, Kind: Video, Offers: []Offer{{ID: "openrouter:" + id}},
			Traits: Traits{Family: &Family{ID: "x", Gen: gen, Tier: PlainTier, Label: gen, Tool: tool}}}
	}
	models := []Model{
		model("a/x-edit-1", "1", "edit"),
		model("a/x-upscale-1", "1", "upscale"),
		model("a/x-3", "3", ""),
		model("a/x-2", "2", ""),
		model("a/x-edit-2", "2", "edit"),
	}
	o := Overlay{Families: map[string]FamilyInfo{"x": {Name: "X", NewestOnly: true}}, Tiers: []string{PlainTier}}
	arrange(models, o, nil, func(string, ...any) {})
	for i, want := range []struct {
		by   string
		rank int
	}{{"a/x-edit-2", 3}, {"", 4}, {"", 0}, {"a/x-3", 1}, {"", 2}} {
		f := models[i].Traits.Family
		if f.OutdatedBy != want.by || f.Rank != want.rank {
			t.Errorf("%s outdated by %q at %d, want %q at %d", models[i].ID, f.OutdatedBy, f.Rank, want.by, want.rank)
		}
	}
	if !models[2].Traits.Family.Default {
		t.Error("the row does not open on its newest model")
	}
}

// A note is keyed by its model's id, so a typo would lose it without a word.
func TestEveryNoteNamesAModel(t *testing.T) {
	models := embeddedFiles(t).Overlay.Models
	for _, k := range i18n.Keys() {
		if id, ok := strings.CutPrefix(k, "note."); ok {
			if _, known := models[id]; !known {
				t.Errorf("%s names no model of the overlay", k)
			}
		}
	}
}

// A tool of a model the picker does not show loses its model, and stands in
// the row.
func TestAToolOfAHiddenModelStandsInTheRow(t *testing.T) {
	model := func(id, tool, of, hide string) Model {
		return Model{ID: id, Kind: Image, Hidden: hide, Offers: []Offer{{ID: "openrouter:" + id}},
			Traits: Traits{Family: &Family{ID: "x", Gen: "1", Tier: PlainTier, Label: id, Tool: tool, Of: of}}}
	}
	models := []Model{model("a/x", "", "", ""), model("a/y", "", "", "gone"), model("a/up", "upscale", "a/x", ""), model("a/svg", "svg", "a/y", "")}
	warned := 0
	arrange(models, Overlay{Families: map[string]FamilyInfo{"x": {Name: "X"}}, Tiers: []string{PlainTier}}, nil, func(string, ...any) { warned++ })
	if up, svg := models[2].Traits.Family.Of, models[3].Traits.Family.Of; up != "a/x" || svg != "" || warned != 1 {
		t.Errorf("of = %q and %q with %d warnings, want a/x, none and one warning", up, svg, warned)
	}
}

// A note is read beside a variant in its family's row: in the picker's list of
// the current variants and under the composer's card. A tool's is also read
// under its model's switch, and in the picker's row of a tool on its own. So
// every tool and every current variant of a row has one, and an outdated
// variant, which shows what replaced it, a model alone in its row and a hidden
// one have none: that would be a line in 16 languages nobody reads. Of the
// voices only the tools have notes: a voice model says its languages and voices.
func TestEveryVariantInARowHasANote(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	inRow := func(m Model) bool {
		return m.Traits.Family != nil && shown(m) && m.Traits.FastOf == "" && (m.Kind != Speech || m.Traits.Family.Tool != "")
	}
	// A tool says what it does wherever it stands: in its model's row, as its
	// model's switch, or on its own. A model says what sets it apart from the
	// other current ones of its row.
	size := map[string]int{}
	for _, m := range snap.Models {
		if inRow(m) && m.Traits.Family.Tool == "" && m.Traits.Family.OutdatedBy == "" {
			size[m.Traits.Family.ID]++
		}
	}
	for _, m := range snap.Models {
		// An image model's own edit of a photo runs by itself, with no switch to explain.
		if f := m.Traits.Family; f != nil && f.Tool == "edit" && f.Of != "" && m.Kind == Image {
			if i18n.Has("note." + m.ID) {
				t.Errorf("note.%s is never shown", m.ID)
			}
			continue
		}
		read := shown(m) && m.Traits.Tool != "" ||
			inRow(m) && m.Traits.Family.OutdatedBy == "" && (size[m.Traits.Family.ID] > 1 || m.Traits.Family.Tool != "")
		switch has := i18n.Has("note." + m.ID); {
		case read && !has:
			t.Errorf("%s has no note, and its row %s shows one beside it", m.ID, m.Traits.Family.ID)
		case !read && has:
			t.Errorf("note.%s is never shown", m.ID)
		}
	}
}

func TestVersionsCompareByPart(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{{"2.10", "2.9", 1}, {"3", "2.5", 1}, {"2", "2.0", 0}, {"1.5", "2", -1}} {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compare(%s, %s) = %d", tc.a, tc.b, got)
		}
	}
}

// A voice opens on the first suggested voice that speaks the person's
// language (docs/design.md, Voice): each of the interface's languages has
// one, and only Belarusian, which S3 Pro does not speak, skips S3 Pro.
func TestEveryLanguageHasASuggestedVoice(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	var suggested []Model
	for _, m := range snap.Models {
		if m.Traits.Recommend[ForSpeech] > 0 {
			if m.Kind != Speech || !shown(m) {
				t.Errorf("%s is suggested for a voice: a %s model, hidden %q", m.ID, m.Kind, m.Hidden)
			}
			suggested = append(suggested, m)
		}
	}
	slices.SortFunc(suggested, func(a, b Model) int {
		return cmp.Compare(a.Traits.Recommend[ForSpeech], b.Traits.Recommend[ForSpeech])
	})
	if len(suggested) != 3 {
		t.Fatalf("%d voices suggested", len(suggested))
	}
	for _, m := range suggested {
		if _, known := Speaks(m, "en"); !known {
			t.Errorf("%s is suggested and its languages are not listed: no language can open on it", m.ID)
		}
	}
	for _, lang := range i18n.Codes() {
		first := slices.IndexFunc(suggested, func(m Model) bool { yes, _ := Speaks(m, lang); return yes })
		switch {
		case first < 0:
			t.Errorf("no suggested voice speaks %s", lang)
		case lang == "be" && suggested[first].ID != "google/gemini-3.8-flash-tts":
			t.Errorf("Belarusian opens on %s", suggested[first].ID)
		case lang != "be" && first != 0:
			t.Errorf("%s opens on %s, not on the first suggestion", lang, suggested[first].ID)
		}
	}
}
