// SPDX-License-Identifier: Apache-2.0
package price

import (
	"math"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
)

func TestAuditPricingFixes(t *testing.T) {
	snap := fixtureCatalog(t)
	find := func(modelID, offerID string) (catalog.Model, catalog.Offer) {
		t.Helper()
		for _, m := range snap.Models {
			if m.ID != modelID {
				continue
			}
			for _, of := range m.Offers {
				if of.ID == offerID {
					return m, of
				}
			}
		}
		t.Fatalf("missing %s / %s", modelID, offerID)
		return catalog.Model{}, catalog.Offer{}
	}
	approx := func(name string, got, want, tol float64) {
		t.Helper()
		if math.Abs(got-want) > tol {
			t.Errorf("%s: got $%.6f, want $%.6f (±%.6f)", name, got, want, tol)
		}
	}

	t.Run("Kling 4.0 HDR bool variant", func(t *testing.T) {
		m, of := find("kling/kling-4.0", "fal:kling/v4")
		e := Of(m, of, Request{Settings: map[string]any{"duration": 5, "resolution": "1080p", "hdr": true}})
		approx("kling 4.0 1080p HDR 5s", e.USD, 5*0.282, 1e-6)
		if e.Kind != Exact {
			t.Errorf("kind = %s, want exact", e.Kind)
		}
	})

	t.Run("Kling 4.0 Video Edit combined SKU", func(t *testing.T) {
		m, of := find("kling/kling-4.0-video-edit", "fal:kling/v4/video-to-video/edit")
		e := Of(m, of, Request{
			Settings: map[string]any{"resolution": "1080p", "hdr": true},
			Video:    &Video{Seconds: 10},
		})
		approx("kling 4.0 edit 1080p HDR 10s", e.USD, 10*0.329, 1e-6)
	})

	t.Run("ElevenLabs GPT Image 4K scales with resolution", func(t *testing.T) {
		m, of := find("openai/gpt-image-2.6-sunburst", "elevenlabs:gpt-image-2.6-sunburst")
		e1 := Of(m, of, Request{Settings: map[string]any{"resolution": "1K", "aspect_ratio": "16:9", "quality": "high"}})
		e4 := Of(m, of, Request{Settings: map[string]any{"resolution": "4K", "aspect_ratio": "16:9", "quality": "high"}})
		if e4.USD <= e1.USD*2.0 {
			t.Errorf("4K ($%.4f) should be >2x 1K ($%.4f)", e4.USD, e1.USD)
		}
	})

	t.Run("Kandinsky Video SR 2.0 per megapixel-frame", func(t *testing.T) {
		m, of := find("kandinsky/video-sr-2", "fal:kandinsky/video-sr/v2")
		// 960x540 * 2x = 1920x1080, 5s @ 24fps = 121 frames => ~0.0753
		e := Of(m, of, Request{
			Settings: map[string]any{"upscale_factor": 2},
			Video:    &Video{Seconds: 5, Width: 960, Height: 540},
		})
		approx("kandinsky video sr 1080p 5s", e.USD, 0.07527, 0.002)
		if e.Kind != About {
			t.Errorf("kind = %s, want about", e.Kind)
		}
	})

	t.Run("Kandinsky Image SR 2.0 output megapixels", func(t *testing.T) {
		m, of := find("kandinsky/image-sr-2", "fal:kandinsky/image-sr/v2")
		e := Of(m, of, Request{
			Settings: map[string]any{"upscale_factor": 4},
			Images:   []Image{{Width: 1024, Height: 1024}},
		})
		approx("kandinsky image sr 4K", e.USD, 0.016, 1e-6)
		if e.Kind != About {
			t.Errorf("kind = %s, want about", e.Kind)
		}
	})

	t.Run("Kandinsky 6.0 Pro steps scaling", func(t *testing.T) {
		m, of := find("kandinsky/kandinsky-6-pro", "fal:fal-ai/kandinsky6-pro")
		e8 := Of(m, of, Request{Settings: map[string]any{"num_inference_steps": 8}})
		e50 := Of(m, of, Request{Settings: map[string]any{"num_inference_steps": 50}})
		approx("kandinsky 6 pro 8 steps", e8.USD, 0.24, 0.01)
		approx("kandinsky 6 pro 50 steps", e50.USD, 1.35, 0.01)
	})

	t.Run("Topaz Upscale Video stepped height and ceil to 10c", func(t *testing.T) {
		m, of := find("topaz/upscale-video", "fal:topaz/upscale/video/precision")
		e := Of(m, of, Request{
			Settings: map[string]any{"upscale_factor": 2, "enhance_model": "proteus"},
			Video:    &Video{Seconds: 60, Width: 960, Height: 540, FPS: 30},
		})
		approx("topaz video 1080p 60s", e.USD, 0.80, 1e-6)
		e4k := Of(m, of, Request{
			Settings: map[string]any{"upscale_factor": 2, "enhance_model": "proteus"},
			Video:    &Video{Seconds: 10, Width: 1920, Height: 1080, FPS: 30},
		})
		approx("topaz video 4K 10s", e4k.USD, 0.60, 1e-6)
	})

	t.Run("Topaz Bit Depth costs what fal.ai names", func(t *testing.T) {
		// Its llms.txt, read 18 December 2026, at 30 fps.
		m, of := find("topaz/bit-depth-video", "fal:topaz/bit-depth/video")
		for _, c := range []struct {
			name string
			v    Video
			usd  float64
		}{
			{"1080p 10s", Video{Seconds: 10, Width: 1920, Height: 1080, FPS: 30}, 2.40},
			{"1080p 60s", Video{Seconds: 60, Width: 1080, Height: 1920, FPS: 30}, 13.90},
			{"4K 10s", Video{Seconds: 10, Width: 3840, Height: 2160, FPS: 30}, 5.10},
			{"4K 60s", Video{Seconds: 60, Width: 3840, Height: 2160, FPS: 30}, 30.30},
			{"1080p 10s at 60 fps", Video{Seconds: 10, Width: 1920, Height: 1080, FPS: 60}, 4.70},
		} {
			approx("topaz bit depth "+c.name, Of(m, of, Request{Video: &c.v}).USD, c.usd, 1e-6)
		}
	})

	t.Run("Topaz Upscale Image 24 MP tiers", func(t *testing.T) {
		m, of := find("topaz/upscale-image", "fal:topaz/upscale/image/precision")
		e := Of(m, of, Request{
			Settings: map[string]any{"upscale_factor": 4},
			Images:   []Image{{Width: 2000, Height: 1500}}, // 4x => 48 MP => 2 tiers => $0.16
		})
		approx("topaz image 48MP", e.USD, 0.16, 1e-6)
	})

	t.Run("Seedream 5.5 fal input_image multiplied by n", func(t *testing.T) {
		m, of := find("bytedance-seed/seedream-5-5", "fal:bytedance/seedream/v5.5")
		e := Of(m, of, Request{
			Settings: map[string]any{"resolution": "2K", "n": 4},
			Images:   []Image{{Width: 1024, Height: 1024}},
		})
		approx("seedream fal 4 outputs 1 ref", e.USD, 4*(0.0525+0.012), 1e-6)
	})

	// OpenRouter's line above 2K (14 December 2026) is no price of the sizes it offers.
	t.Run("Seedream 5.5 on OpenRouter by size", func(t *testing.T) {
		m, of := find("bytedance-seed/seedream-5-5", "openrouter:bytedance-seed/seedream-5-5")
		for res, want := range map[string]float64{"1K": 0.02, "1.5K": 0.02, "2K": 0.035} {
			e := Of(m, of, Request{Settings: map[string]any{"resolution": res}})
			approx("seedream 5.5 "+res, e.USD, want, 1e-6)
			if e.Kind != Exact {
				t.Errorf("seedream 5.5 %s is priced %q, want exact", res, e.Kind)
			}
		}
	})

	t.Run("Seedream 5.0 Pro fal bills references after the first, per output", func(t *testing.T) {
		m, of := find("bytedance-seed/seedream-5-0-pro", "fal:bytedance/seedream/v5/pro/us")
		one := Of(m, of, Request{
			Settings: map[string]any{"resolution": "1.5K", "n": 2},
			Images:   []Image{{Width: 1024, Height: 1024}},
		})
		approx("seedream 5.0 pro fal 2 outputs 1 ref", one.USD, 2*0.0675, 1e-6)
		three := Of(m, of, Request{
			Settings: map[string]any{"resolution": "2K", "n": 2},
			Images:   []Image{{Width: 1024, Height: 1024}, {Width: 1024, Height: 1024}, {Width: 1024, Height: 1024}},
		})
		approx("seedream 5.0 pro fal 2 outputs 3 refs", three.USD, 2*(0.135+2*0.0045), 1e-6)
	})

	t.Run("MiniMax H3 Image on fal is priced by tokens", func(t *testing.T) {
		m, of := find("minimax/minimax-h3-image", "fal:minimax/h3-image")
		e := Of(m, of, Request{Settings: map[string]any{"resolution": "4K"}})
		if e.Kind == Unknown || e.USD < 18103*0.0000038-1e-9 {
			t.Errorf("4K: %s $%.6f, want at least the output tokens' $%.6f", e.Kind, e.USD, 18103*0.0000038)
		}
	})

	t.Run("Ideogram 4.6 edit_precision high does not override quality low", func(t *testing.T) {
		m, of := find("ideogram/ideogram-4.6", "fal:ideogram/v4.6")
		eLow := Of(m, of, Request{
			Settings: map[string]any{"quality": "low", "edit_precision": "high"},
			Images:   []Image{{Width: 1024, Height: 1024}},
		})
		approx("ideogram 4.6 edit quality=low", eLow.USD, 0.03, 1e-6)
		eHigh := Of(m, of, Request{
			Settings: map[string]any{"quality": "high", "edit_precision": "regular"},
			Images:   []Image{{Width: 1024, Height: 1024}},
		})
		approx("ideogram 4.6 edit quality=high", eHigh.USD, 0.22, 1e-6)
	})

	t.Run("Ideogram Vector image-to-vector", func(t *testing.T) {
		m, of := find("ideogram/ideogram-vector", "fal:ideogram/vector")
		e := Of(m, of, Request{
			Settings: map[string]any{"quality": "high"},
			Images:   []Image{{Width: 1024, Height: 1024}},
		})
		approx("ideogram vector image-to-vector", e.USD, 0.10, 1e-6)
	})

	t.Run("MiniMax Hailuo H3 Max Turbo audio reference uses ref rate", func(t *testing.T) {
		m, of := find("minimax/hailuo-3-max-turbo", "fal:minimax/h3-max-turbo")
		eText := Of(m, of, Request{Settings: map[string]any{"duration": 5, "resolution": "768p"}})
		eAudio := Of(m, of, Request{Settings: map[string]any{"duration": 5, "resolution": "768p"}, Sounds: 1})
		if eAudio.USD <= eText.USD*1.5 {
			t.Errorf("audio ref ($%.4f) should use ref rate (>1.5x text $%.4f)", eAudio.USD, eText.USD)
		}
	})

	t.Run("MAI-Image 2.7 Flash 2K uses 4096 output tokens", func(t *testing.T) {
		m, of := find("microsoft/mai-image-2.7-flash", "fal:microsoft/mai-image-2.7/flash")
		e1 := Of(m, of, Request{Settings: map[string]any{"resolution": "1K"}})
		e2 := Of(m, of, Request{Settings: map[string]any{"resolution": "2K"}})
		approx("mai 2.7 flash 2K / 1K ratio", e2.USD/e1.USD, 4.0, 0.05)
	})

	t.Run("FreeVariant.TakesVoice restricts HeyGen Turbo free voices", func(t *testing.T) {
		now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		of := catalog.Offer{
			ID: "openrouter:heygen/heygen-voice-1-turbo", Kind: catalog.Speech,
			Routes: []catalog.Route{{
				Provider: "heygen",
				Prices:   []catalog.Price{{Billable: catalog.InputText, Unit: catalog.UnitCharacter, CostUSD: 0.000004}},
				Free:     &catalog.FreeVariant{Model: "heygen/heygen-voice-1-turbo:free", Voices: []string{"nadine", "vincent"}},
			}},
		}
		if _, ok := FreeRoute(of, Request{Now: now, Settings: map[string]any{"voice": "nadine"}}); !ok {
			t.Errorf("expected nadine to use free route")
		}
		if _, ok := FreeRoute(of, Request{Now: now, Settings: map[string]any{"voice": "jonah"}}); ok {
			t.Errorf("expected jonah to skip free route")
		}
	})

	t.Run("OpenRouter HappyWan input_video_seconds SKUs", func(t *testing.T) {
		m := catalog.Model{
			ID: "alibaba/happywan-prime", Kind: catalog.Video,
			Traits: catalog.Traits{References: &catalog.References{Video: 10}},
		}
		of := catalog.Offer{
			ID: "openrouter:alibaba/happywan-prime", Kind: catalog.Video, Provider: catalog.OpenRouter,
			Params: map[string]catalog.Param{
				"duration":   {Type: catalog.Enum, Default: 5, Values: []any{2, 5, 10}},
				"resolution": {Type: catalog.Enum, Default: "720p", Values: []any{"480p", "720p", "1080p"}},
			},
			Routes: []catalog.Route{{
				Provider: "alibaba",
				SKUs: map[string]string{
					"duration_seconds_480p":     "0.068",
					"duration_seconds_720p":     "0.14",
					"duration_seconds_1080p":    "0.28",
					"input_video_seconds_480p":  "0.0408",
					"input_video_seconds_720p":  "0.084",
					"input_video_seconds_1080p": "0.168",
				},
			}},
		}
		if notes := Check(catalog.Snapshot{Models: []catalog.Model{{ID: m.ID, Kind: m.Kind, Offers: []catalog.Offer{of}}}}); len(notes) > 0 {
			t.Errorf("unexpected Check warnings: %v", notes)
		}
		eText := Of(m, of, Request{Settings: map[string]any{"duration": 5, "resolution": "720p"}})
		approx("happywan prime 5s 720p text", eText.USD, 5*0.14, 1e-6)
		if eText.Kind != Exact {
			t.Errorf("text kind = %s, want exact", eText.Kind)
		}
		eClip := Of(m, of, Request{
			Settings: map[string]any{"duration": 5, "resolution": "720p"},
			Video:    &Video{Seconds: 10},
		})
		approx("happywan prime 5s 720p + 10s clip", eClip.USD, 5*0.14+10*0.084, 1e-6)
		if eClip.Kind != About {
			t.Errorf("clip kind = %s, want about", eClip.Kind)
		}
	})

	t.Run("FLUX 3.1 Video prices quality and bills no reference", func(t *testing.T) {
		// The listed rates: fal.ai's cut ends on 6 January 2027.
		listed := time.Date(2027, 1, 6, 0, 0, 0, 0, time.UTC)
		m, of := find("black-forest-labs/flux-3-1-video", "fal:blackforestlabs/flux-3.1/video")
		low := Of(m, of, Request{Now: listed, Settings: map[string]any{"duration": 5, "resolution": "720p", "quality": "low"}})
		approx("flux 3.1 video low 720p 5s", low.USD, 5*0.10, 1e-9)
		def := Of(m, of, Request{Now: listed, Settings: map[string]any{"duration": 5}})
		approx("flux 3.1 video defaults", def.USD, 5*0.10, 1e-9)
		high := Of(m, of, Request{Now: listed, Settings: map[string]any{"duration": 10, "resolution": "4K", "quality": "high"}})
		approx("flux 3.1 video high 4K 10s", high.USD, 10*0.41, 1e-9)
		if low.Kind != Exact || high.Kind != Exact {
			t.Errorf("kinds = %s and %s, want exact", low.Kind, high.Kind)
		}
		ref := Of(m, of, Request{
			Now:      listed,
			Settings: map[string]any{"duration": 5, "resolution": "1080p", "quality": "high"},
			Images:   []Image{{Width: 1024, Height: 1024}}, Video: &Video{Seconds: 12}, Sounds: 1, AudioSecs: []float64{9},
		})
		approx("flux 3.1 video high 1080p 5s with references", ref.USD, 5*0.23, 1e-9)
		if ref.MaxUSD != ref.USD {
			t.Errorf("references open the price to $%.4f", ref.MaxUSD)
		}
	})

	t.Run("Magi 2 bills the seconds made, not its reference clips", func(t *testing.T) {
		m, of := find("sand-ai/magi-2", "fal:sand-ai/magi-2")
		e := Of(m, of, Request{Settings: map[string]any{"duration": 8}, Video: &Video{Seconds: 6}})
		approx("magi 2 8s with a 6s clip", e.USD, 8*0.10, 1e-9)
	})

	t.Run("VEED Reframe is as long as its source", func(t *testing.T) {
		m, of := find("veed/veed-reframe", "fal:veed/reframe")
		e := Of(m, of, Request{Video: &Video{Seconds: 30}})
		approx("veed reframe 30s", e.USD, 30*0.00834, 1e-9)
	})

	t.Run("Muse Video 2 bills the seconds it makes and reads", func(t *testing.T) {
		dec := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
		jan := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		m, or := find("meta/muse-video-2", "openrouter:meta/muse-video-2")
		e := Of(m, or, Request{Settings: map[string]any{"duration": 10}, Now: dec})
		approx("muse video 2 10s on OpenRouter", e.USD, 10*0.08, 1e-9)
		if e.Kind != Exact || e.Discount != 0 {
			t.Errorf("OpenRouter: kind %s, discount %v; want exact and none", e.Kind, e.Discount)
		}
		ref := Of(m, or, Request{Settings: map[string]any{"duration": 10}, Video: &Video{Seconds: 6}, Now: dec})
		approx("muse video 2 10s with a 6s reference clip on OpenRouter", ref.USD, (10+6)*0.08, 1e-9)

		_, fal := find("meta/muse-video-2", "fal:meta/muse-video-2")
		half := Of(m, fal, Request{Settings: map[string]any{"duration": 10}, Now: dec})
		approx("muse video 2 10s on fal.ai in December", half.USD, 10*0.04, 1e-9)
		approx("muse video 2 10s on fal.ai, listed", half.ListUSD, 10*0.08, 1e-9)
		if half.Discount != 0.5 {
			t.Errorf("fal.ai in December: discount %v, want 0.5", half.Discount)
		}
		full := Of(m, fal, Request{Settings: map[string]any{"duration": 10}, Now: jan})
		approx("muse video 2 10s on fal.ai from 1 January", full.USD, 10*0.08, 1e-9)

		em, edit := find("meta/muse-video-2-edit", "fal:meta/muse-video-2/video-to-video")
		ed := Of(em, edit, Request{Settings: map[string]any{"duration": 5}, Video: &Video{Seconds: 8}, Now: jan})
		approx("muse video 2 edit of an 8s clip into 5s", ed.USD, (8+5)*0.08, 1e-9)
		xm, ext := find("meta/muse-video-2-extend", "fal:meta/muse-video-2/continue-video")
		ex := Of(xm, ext, Request{Settings: map[string]any{"duration": 6}, Video: &Video{Seconds: 12}, Now: dec})
		approx("muse video 2 extend of a 12s clip by 6s in December", ex.USD, (12+6)*0.04, 1e-9)
		long := Of(xm, ext, Request{Settings: map[string]any{"duration": 6}, Video: &Video{Seconds: 75}, Now: jan})
		approx("muse video 2 extend of a 75s clip reads its last 30s", long.USD, (30+6)*0.08, 1e-9)
	})

	t.Run("Muse Image on fal.ai is a cent an image", func(t *testing.T) {
		m, fal := find("meta/muse-image", "fal:meta/muse-image")
		approx("muse image on fal.ai", Of(m, fal, Request{Settings: map[string]any{"n": 2}}).USD, 2*0.01, 1e-9)
	})

	t.Run("Seedance 2.6 bills the tokens it makes and reads", func(t *testing.T) {
		wide := func(res string, d int) map[string]any {
			return map[string]any{"resolution": res, "aspect_ratio": "16:9", "duration": d}
		}
		m, or := find("bytedance/seedance-2.6", "openrouter:bytedance/seedance-2.6")
		// BytePlus's examples of 5 s, $1.264, $3.110 and $5.054, and the one
		// frame more that bills have.
		for res, want := range map[string]float64{"720p": 121 * 900 * 1.17e-5, "1080p": 121 * 2025 * 1.28e-5, "4K": 121 * 8100 * 5.2e-6} {
			e := Of(m, or, Request{Settings: wide(res, 5)})
			approx("seedance 2.6 5s at "+res, e.USD, want, 1e-9)
			if e.Kind != Exact {
				t.Errorf("at %s: %s, want exact", res, e.Kind)
			}
		}
		// A 2 s clip is billed as 4 s: $1.361 in BytePlus's example.
		short := Of(m, or, Request{Settings: wide("720p", 5), Video: &Video{Seconds: 2, Width: 1280, Height: 720}})
		approx("seedance 2.6 5s with a 2s clip", short.USD, (121+96)*900*7e-6, 1e-9)
		// The floor past 5 s made is not known.
		if e := Of(m, or, Request{Settings: wide("720p", 20), Video: &Video{Seconds: 2, Width: 1280, Height: 720}}); e.Kind != About {
			t.Errorf("20s with a 2s clip: %s, want about", e.Kind)
		}

		_, fal := find("bytedance/seedance-2.6", "fal:bytedance/seedance-2.6")
		approx("seedance 2.6 5s on fal.ai", Of(m, fal, Request{Settings: wide("720p", 5)}).USD, 121*900*2.34e-5, 1e-9)
		clip := &Video{Seconds: 10, Width: 1280, Height: 720}
		em, edit := find("bytedance/seedance-2.6-edit", "fal:bytedance/seedance-2.6/edit")
		ed := Of(em, edit, Request{Settings: map[string]any{"resolution": "1080p"}, Video: clip})
		approx("seedance 2.6 edit of a 10s clip", ed.USD, (241+240)*2025*1.54e-5, 1e-9)
		xm, ext := find("bytedance/seedance-2.6-extend", "fal:bytedance/seedance-2.6/extend")
		ex := Of(xm, ext, Request{Settings: map[string]any{"resolution": "720p", "duration": 6}, Video: clip})
		approx("seedance 2.6 extend of a 10s clip by 6s", ex.USD, (145+240)*900*1.4e-5, 1e-9)
		// Only the last 30.2 s of a long clip are read.
		long := Of(xm, ext, Request{Settings: map[string]any{"resolution": "720p", "duration": 6}, Video: &Video{Seconds: 50, Width: 1280, Height: 720}})
		approx("seedance 2.6 extend of a 50s clip", long.USD, math.Floor((145+24*30.2)*900)*1.4e-5, 1e-9)
		if ed.Kind != About || ex.Kind != About {
			t.Errorf("edit %s, extend %s; want about", ed.Kind, ex.Kind)
		}
	})

	t.Run("Muse Image 2 is a cent an image", func(t *testing.T) {
		m, or := find("meta/muse-image-2", "openrouter:meta/muse-image-2")
		approx("muse image 2 on OpenRouter", Of(m, or, Request{Settings: map[string]any{"n": 3}}).USD, 3*0.01, 1e-9)
		_, fal := find("meta/muse-image-2", "fal:meta/muse-image-2")
		approx("muse image 2 on fal.ai", Of(m, fal, Request{Settings: map[string]any{"n": 3}}).USD, 3*0.01, 1e-9)
	})

	// fal.ai's model pages, read 22 December 2026. At is before every
	// discount below ends.
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	t.Run("fal.ai's prices of 22 December 2026", func(t *testing.T) {
		set := func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		}
		picture := Image{Width: 1024, Height: 1024}
		for _, c := range []struct {
			name, model, offer string
			req                Request
			usd                float64
		}{
			{"Kling 4.5 draft", "kling/kling-4.5", "fal:kling/v4.5-preview", Request{Settings: set("duration", 5, "resolution", "480p")}, 0.33},
			{"Kling 4.5 at 1080p", "kling/kling-4.5", "fal:kling/v4.5-preview", Request{Settings: set("duration", 5, "resolution", "1080p")}, 1.23},
			{"HeyGen at 768p", "heygen/heygen-video-1", "fal:heygen/heygen-video", Request{Settings: set("duration", 10, "resolution", "768p")}, 0.35},
			{"HeyGen at 2K", "heygen/heygen-video-1", "fal:heygen/heygen-video", Request{Settings: set("duration", 10, "resolution", "2K")}, 0.75},
			{"HeyGen with a start frame", "heygen/heygen-video-1", "fal:heygen/heygen-video", Request{Settings: set("duration", 10, "resolution", "1080p"), Frames: 1}, 0.75},
			{"HeyGen with a reference clip, the page's example", "heygen/heygen-video-1", "fal:heygen/heygen-video", Request{Settings: set("duration", 10, "resolution", "1080p"), Video: &Video{Seconds: 8, Width: 1280, Height: 720}}, 1.44},
			{"HeyGen with three reference pictures", "heygen/heygen-video-1", "fal:heygen/heygen-video", Request{Settings: set("duration", 10, "resolution", "480p"), Images: []Image{picture, picture, picture}}, 0.27},
			{"Krea 3 at 1K", "krea/krea-3", "fal:krea/v3/text-to-image", Request{Settings: set("resolution", "1K")}, 0.03},
			{"Krea 3 at 2K, thinking high", "krea/krea-3", "fal:krea/v3/text-to-image", Request{Settings: set("resolution", "2K", "thinking_mode", "high")}, 0.08},
			{"K3 Edit at 1K", "krea/k3-edit", "fal:krea/v3/edit", Request{Settings: set("resolution", "1K"), Images: []Image{picture, picture}}, 0.07},
			{"K3 Edit at 2K, thinking high", "krea/k3-edit", "fal:krea/v3/edit", Request{Settings: set("resolution", "2K", "thinking_mode", "high"), Images: []Image{picture}}, 0.15},
			{"HappyWan at half price", "alibaba/happywan", "fal:alibaba/happy-wan", Request{Settings: set("duration", 5, "resolution", "1080p")}, 0.50},
			{"Recast Pro at half price", "fal/recast-pro", "fal:fal-ai/recast-pro", Request{Settings: set("resolution", "720p"), Images: []Image{picture}, Video: &Video{Seconds: 10, Width: 1280, Height: 720}}, 1.20},
			{"Seedance 2.6 Flash at 720p", "bytedance/seedance-2.6-flash", "fal:bytedance/seedance-2.6/flash", Request{Settings: set("duration", 5, "resolution", "720p", "aspect_ratio", "16:9")}, 121 * 900 * 9.4e-6},
			{"Seedance 2.6 Flash at 1080p", "bytedance/seedance-2.6-flash", "fal:bytedance/seedance-2.6/flash", Request{Settings: set("duration", 5, "resolution", "1080p", "aspect_ratio", "16:9")}, 121 * 2025 * 8.4e-6},
			{"Seedance 2.6 Flash with a clip", "bytedance/seedance-2.6-flash", "fal:bytedance/seedance-2.6/flash", Request{Settings: set("duration", 5, "resolution", "720p", "aspect_ratio", "16:9"), Video: &Video{Seconds: 5, Width: 1280, Height: 720}}, (121 + 120) * 900 * 5.6e-6},
			{"Seedance 2.6 Flash Edit", "bytedance/seedance-2.6-flash-edit", "fal:bytedance/seedance-2.6/flash/edit", Request{Settings: set("resolution", "1080p"), Video: &Video{Seconds: 10, Width: 1280, Height: 720}}, (241 + 240) * 2025 * 5e-6},
			{"HappyWan Prime at 4K, half price", "alibaba/happywan-prime", "fal:alibaba/happy-wan-prime", Request{Settings: set("duration", 5, "resolution", "4K")}, 1.275},
			{"HappyWan Prime at 4K with HDR, half price", "alibaba/happywan-prime", "fal:alibaba/happy-wan-prime", Request{Settings: set("duration", 5, "resolution", "4K", "hdr", true)}, 1.475},
			{"mischief 2", "tbc/mischief-2", "fal:tbc/mischief/mischief-2", Request{Settings: set("duration", 5)}, 0.10},
			{"mischief 2 on OpenRouter", "tbc/mischief-2", "openrouter:tbc/mischief-2", Request{Settings: set("duration", 10)}, 0.20},
			{"MAI-Voice 2.1 on fal.ai", "microsoft/mai-voice-2.1", "fal:microsoft/mai-voice-2.1/text-to-speech", Request{Prompt: "Hello there"}, 11 * 0.000022},
			{"MAI-Voice 2.1 Flash on fal.ai", "microsoft/mai-voice-2.1-flash", "fal:microsoft/mai-voice-2.1/flash/text-to-speech", Request{Prompt: "Hello there"}, 11 * 0.000015},
			{"Inworld TTS-2", "inworld/inworld-tts-2", "openrouter:inworld/inworld-tts-2", Request{Prompt: "Hello there"}, 11 * 0.00002},
			{"Inworld TTS-2 Flash", "inworld/inworld-tts-2-flash", "openrouter:inworld/inworld-tts-2-flash", Request{Prompt: "Hello there"}, 11 * 0.000015},
			{"Voxtral TTS 3.1", "mistralai/voxtral-mini-tts-3-1", "openrouter:mistralai/voxtral-mini-tts-3-1", Request{Prompt: "Hello there"}, 11 * 0.000013},
			{"FLUX 3.1 Video with a quarter off", "black-forest-labs/flux-3-1-video", "fal:blackforestlabs/flux-3.1/video", Request{Settings: set("duration", 5, "resolution", "720p", "quality", "high")}, 0.45},
		} {
			c.req.Now = at
			m, of := find(c.model, c.offer)
			approx(c.name, Of(m, of, c.req).USD, c.usd, 1e-9)
		}
	})
}
