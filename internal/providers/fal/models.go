// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"cmp"
	"math"
	"strconv"
	"strings"
)

// specs is how each fal.ai offer takes a run, under the offer's provider
// model id (catalog/fal.yaml). An offer with no spec is refused before
// anything is sent.
//
// As of 7 December 2026 every endpoint id, field name and value below was
// read from the endpoint's OpenAPI schema on fal.ai, and every UnitPrice
// from GET https://api.fal.ai/v1/models/pricing?endpoint_id=<id>: 66 offers
// on 115 endpoints. Krea 3, Qwen-Audio 3.1 TTS and Seed Audio 1.5 Video
// Dubbing were read on 8 December 2026, their prices and units from their
// model pages; Nano Banana 3, Seedream 5.0 Pro (US), MiniMax H3 Image,
// Recraft Remove Background, Magi 2, FLUX 3.1 Video and VEED Reframe on 10
// December 2026, the same way; Kling 4.5 Preview, Nano Banana 3's layers,
// cutouts and maps, Recast Pro, Unlimited SVG, LTX 2.5 Compositing and Seed
// Audio 1.5's tracks and video translation on 14 December 2026; Muse Image,
// Muse Image 2 and Muse Video 2 on 17 December 2026; Seedance 2.6 on 18
// December 2026; Seedance 2.6 Flash, mischief 2, Happy Wan Prime's 4K, MAI-Voice
// 2.1 and the prices the model pages show on 22 December 2026. A price is only the fallback of a run's cost; the pricing
// API's answer at the time of the run wins.
var specs = map[string]offerSpec{
	// ---- Pictures ----

	"blackforestlabs/flux-3.1": flux31Image(),
	"blackforestlabs/flux-3":   fluxImage("blackforestlabs/flux-3", 0.048, map[string]any{"768": "768sq"}),
	"google/nano-banana-2.1": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "google/nano-banana-2.1", UnitPrice: 1.0},
			I2I: {Endpoint: "google/nano-banana-2.1/edit", UnitPrice: 1.0},
		},
		ImageField: "image_urls",
		VideoField: "video_url",
		Rename:     map[string]string{"google_search": "enable_web_search", "n": "num_images"},
	},
	"google/nano-banana-3": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "google/nano-banana-3", UnitPrice: 1.0},
			I2I: {Endpoint: "google/nano-banana-3/edit", UnitPrice: 1.0},
		},
		ImageField: "image_urls",
		VideoField: "video_url",
		Rename:     map[string]string{"google_search": "enable_web_search", "image_search": "enable_image_search", "n": "num_images"},
	},
	"google/nano-banana-3/upsample": {
		Modes:       map[mode]modeSpec{I2I: {Endpoint: "google/nano-banana-3/upsample", UnitPrice: 1.0}},
		PromptField: "-",
		ImageField:  "image_urls",
	},
	"google/nano-banana-3/svg-layering": {
		Modes: map[mode]modeSpec{T2I: {Endpoint: "google/nano-banana-3/svg-layering", UnitPrice: 1.0}},
	},
	// The answer is the layers alone, the repainted background first.
	"google/nano-banana-3/layer-decomposition": {
		Modes:          map[mode]modeSpec{I2I: {Endpoint: "google/nano-banana-3/layer-decomposition", UnitPrice: 1.0}},
		PromptOptional: true,
		ImageField:     "image_url",
		Rename:         map[string]string{"max_layers": "num_layers"},
	},
	"google/nano-banana-3/segment": {
		Modes:          map[mode]modeSpec{I2I: {Endpoint: "google/nano-banana-3/segment", UnitPrice: 1.0}},
		PromptOptional: true,
		ImageField:     "image_url",
		// fal needs to be told what to cut out.
		Fixed: map[string]any{"prompt": "Extract the main subject of the image."},
	},
	"google/nano-banana-3/dense-perception": {
		Modes:          map[mode]modeSpec{I2I: {Endpoint: "google/nano-banana-3/dense-perception", UnitPrice: 1.0}},
		PromptOptional: true,
		ImageField:     "image_url",
		Rename:         map[string]string{"map_kind": "task"},
		Values: map[string]map[string]any{"map_kind": {
			"depth": "metric_depth", "normals": "surface_normals", "objects": "instance_segmentation",
		}},
		Fixed:  map[string]any{"task": "metric_depth"},
		Adjust: perceptionTarget,
	},
	"meta/muse-image":               muse("meta/muse-image/text-to-image", "meta/muse-image/edit"),
	"meta/muse-image-2":             muse("meta/muse-image-2", "meta/muse-image-2/edit"),
	"krea/v3/text-to-image":         krea(T2I, "krea/v3/text-to-image"),
	"krea/v3/edit":                  krea(I2I, "krea/v3/edit"),
	"openai/gpt-image-2.6/flare":    gptImage("openai/gpt-image-2.6/flare"),
	"openai/gpt-image-2.6/sunburst": gptImage("openai/gpt-image-2.6/sunburst"),
	"bytedance/seedream/v5.5": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "bytedance/seedream/v5.5/text-to-image", UnitPrice: 0.03},
			I2I: {Endpoint: "bytedance/seedream/v5.5/edit", UnitPrice: 0.03},
		},
		ImageField: "image_urls",
		Rename:     map[string]string{"aspect_ratio": "-", "resolution": "-", "n": "num_images"},
		Fixed:      map[string]any{"watermark": false},
		Adjust:     seedreamSize,
	},
	"bytedance/seedream/v5/pro/us": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "bytedance/seedream/v5/pro/us/text-to-image", UnitPrice: 0.0675},
			I2I: {Endpoint: "bytedance/seedream/v5/pro/us/edit", UnitPrice: 0.0675},
		},
		ImageField: "image_urls",
		Rename:     map[string]string{"aspect_ratio": "-", "resolution": "-", "n": "num_images"},
		Fixed:      map[string]any{"watermark": false},
		Adjust:     seedreamProSize,
	},
	"minimax/h3-image":              h3Image("minimax/h3-image"),
	"minimax/h3-image/highspeed":    h3Image("minimax/h3-image/highspeed"),
	"microsoft/mai-image-2.7":       maiImage("microsoft/mai-image-2.7"),
	"microsoft/mai-image-2.7/flash": maiImage("microsoft/mai-image-2.7/flash"),
	"xai/grok-imagine-image/v2.0": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "xai/grok-imagine-image/v2.0/text-to-image", UnitPrice: 0.01},
			I2I: {Endpoint: "xai/grok-imagine-image/v2.0/edit", UnitPrice: 0.01},
		},
		ImageField: "image_urls",
		ResLower:   true,
		Rename:     map[string]string{"n": "num_images"},
	},
	"fal-ai/recraft/v4.1": {
		Modes:     map[mode]modeSpec{T2I: {Endpoint: "fal-ai/recraft/v4.1/text-to-image", UnitPrice: 0.035}},
		ImageSize: imageSizes,
	},
	"fal-ai/recraft/v4.1/pro": {
		Modes:     map[mode]modeSpec{T2I: {Endpoint: "fal-ai/recraft/v4.1/pro/text-to-image", UnitPrice: 0.21}},
		ImageSize: imageSizes,
	},
	"fal-ai/recraft/v4.1/vector": {
		Modes:     map[mode]modeSpec{T2I: {Endpoint: "fal-ai/recraft/v4.1/text-to-vector", UnitPrice: 0.08}},
		ImageSize: imageSizes,
	},
	"fal-ai/recraft/v4.1/pro/vector": {
		Modes:     map[mode]modeSpec{T2I: {Endpoint: "fal-ai/recraft/v4.1/pro/text-to-vector", UnitPrice: 0.3}},
		ImageSize: imageSizes,
	},
	"recraft/v4.1/flash/v2": {
		Modes:     map[mode]modeSpec{T2I: {Endpoint: "recraft/v4.1/flash/v2/text-to-image", UnitPrice: 0.007}},
		ImageSize: imageSizes,
	},
	"ideogram/v4.6": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "ideogram/v4.6", UnitPrice: 0.001, Omit: []string{"edit_precision"}},
			I2I: {Endpoint: "ideogram/v4.6/edit", UnitPrice: 0.001},
		},
		ImageField:      "image_url",
		MoreImagesField: "reference_image_urls",
		ImageSize:       withAuto(imageSizes),
		// Ideogram's lowest quality is very_low; framy's effort ladder
		// calls it minimal.
		Values: map[string]map[string]any{"quality": {"minimal": "very_low"}},
		Rename: map[string]string{"n": "num_images"},
		Adjust: ideogramEdit,
	},
	"ideogram/vector": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "ideogram/vector/text-to-vector", UnitPrice: 0.01},
			I2I: {Endpoint: "ideogram/vector/text-to-vector", UnitPrice: 0.01},
			// One picture and no words vectorizes the picture as it is.
			Vectorize: {
				Endpoint: "ideogram/vector/image-to-vector", UnitPrice: 0.01, Prompt: "-", Image: "image_url",
				Omit: []string{"quality", "aspect_ratio", "n", "seed"}, Fixed: map[string]any{"mode": "default"},
			},
		},
		ImageField: "image_urls",
		Rename:     map[string]string{"n": "num_images"},
		Adjust:     oneVector,
	},
	"kling/v4/image": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "kling/v4/text-to-image", UnitPrice: 0.063},
			I2I: {Endpoint: "kling/v4/image-to-image", UnitPrice: 0.063},
		},
		ImageField: "image_urls",
		Rename:     map[string]string{"n": "num_images"},
		// A series is priced apart; single pictures keep n exact.
		Fixed: map[string]any{"result_type": "single"},
	},
	"bria/fibo-2": {
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: "bria/fibo-2/generate", UnitPrice: 0.04},
			I2I: {Endpoint: "bria/fibo-2/edit", UnitPrice: 0.04, Prompt: "instruction", Omit: []string{"resolution", "art_style"}},
		},
		ImageField: "image_urls",
		Rename:     map[string]string{"art_style": "style"},
		Values: map[string]map[string]any{"art_style": {
			"kodak_film": "Kodak Film", "hard_flash": "Hard Flash", "hazy_dreamy": "Hazy Dreamy", "rough_realism": "Rough Realism",
		}},
	},
	"bria/rmbg-3": {
		Modes:          map[mode]modeSpec{I2I: {Endpoint: "bria/rmbg-3", UnitPrice: 0.018}},
		PromptOptional: true,
		ImageField:     "image_url",
	},
	"bria/upscale/image/exact": {
		Modes:       map[mode]modeSpec{I2I: {Endpoint: "bria/upscale/image/exact", UnitPrice: 0.08}},
		PromptField: "-",
		ImageField:  "image_url",
	},
	"kandinsky/image-sr/v2": {
		Modes:       map[mode]modeSpec{I2I: {Endpoint: "kandinsky/image-sr/v2", UnitPrice: 0.001}},
		PromptField: "-",
		ImageField:  "image_url",
		Rename:      map[string]string{"image_creativity": "creativity"},
	},
	"recraft/remove-background": {
		Modes:       map[mode]modeSpec{I2I: {Endpoint: "recraft/remove-background", UnitPrice: 0.01}},
		PromptField: "-",
		ImageField:  "image_url",
	},
	"recraft/vectorize/pro": {
		Modes:       map[mode]modeSpec{I2I: {Endpoint: "recraft/vectorize/pro", UnitPrice: 0.04}},
		PromptField: "-",
		ImageField:  "image_url",
	},
	"baidu/unlimited-svg": {
		Modes:       map[mode]modeSpec{I2I: {Endpoint: "baidu/unlimited-svg", UnitPrice: 0.1}},
		PromptField: "-",
		ImageField:  "image_url",
	},
	"topaz/upscale/image/precision": {
		Modes:       map[mode]modeSpec{I2I: {Endpoint: "topaz/upscale/image/precision", UnitPrice: 0.01}},
		PromptField: "-",
		ImageField:  "image_url",
		Rename:      map[string]string{"enhance_model": "model"},
		Values: map[string]map[string]any{
			"enhance_model": {
				"standard_v2": "Standard V2", "high_fidelity_v3": "High Fidelity V3", "high_fidelity_v2": "High Fidelity V2",
				"low_resolution_v2": "Low Resolution V2", "cgi": "CGI", "text_refine": "Text Refine", "faces": "Faces",
			},
			"subject_detection": {"all": "All", "foreground": "Foreground", "background": "Background"},
		},
	},
	"bytedance/seedream/v5.5/layerize": {
		Modes:          map[mode]modeSpec{I2I: {Endpoint: "bytedance/seedream/v5.5/layerize", UnitPrice: 0.03}},
		PromptOptional: true,
		ImageField:     "image_url",
		Rename:         map[string]string{"resolution": "image_size", "max_layers": "max_images"},
		Values: map[string]map[string]any{"resolution": {
			"auto": "auto", "1K": "auto_1K", "1.5K": "auto_1.5K", "2K": "auto_2K",
		}},
		Fixed:         map[string]any{"watermark": false},
		IncludeLayers: true,
	},

	// ---- Videos ----

	"alibaba/happy-wan":              wan("alibaba/happy-wan", 0.025),
	"alibaba/happy-wan-prime":        wan("alibaba/happy-wan/prime", 0.025),
	"alibaba/happy-wan-edit":         wanClip(V2V, "alibaba/happy-wan/edit-video"),
	"alibaba/happy-wan-edit-prime":   wanClip(V2V, "alibaba/happy-wan/prime/edit-video"),
	"alibaba/happy-wan-extend":       wanClip(Extend, "alibaba/happy-wan/extend-video"),
	"alibaba/happy-wan-extend-prime": wanClip(Extend, "alibaba/happy-wan/prime/extend-video"),
	"alibaba/wan-3.0":                wan("alibaba/wan-3.0", 0.05),
	"alibaba/wan-3.0-prime":          wan("alibaba/wan-3.0-prime", 0.05),
	"kling/v4": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "kling/v4/text-to-video", UnitPrice: 0.157, AutoAspect: "-", Omit: []string{"keep_audio"}},
			I2V:   {Endpoint: "kling/v4/image-to-video", UnitPrice: 0.157, Omit: []string{"aspect_ratio", "keep_audio"}},
			Ref2V: {Endpoint: "kling/v4/reference-to-video", UnitPrice: 0.157},
		},
		StartFrameField: "start_image_url",
		EndFrameField:   "end_image_url",
		RefImageField:   "image_urls",
		RefVideoField:   "video_urls",
		ResLower:        true,
	},
	"kling/v4/flash": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "kling/v4/flash/text-to-video", UnitPrice: 0.094, AutoAspect: "-", Omit: []string{"keep_audio"}},
			I2V:   {Endpoint: "kling/v4/flash/image-to-video", UnitPrice: 0.094, Omit: []string{"aspect_ratio", "keep_audio"}},
			Ref2V: {Endpoint: "kling/v4/flash/reference-to-video", UnitPrice: 0.094},
		},
		StartFrameField: "start_image_url",
		RefImageField:   "image_urls",
		RefVideoField:   "video_urls",
		ResLower:        true,
	},
	// Frames and words only: no references, no clips. An image-to-video run
	// takes its shape from the frame.
	"kling/v4.5-preview": {
		Modes: map[mode]modeSpec{
			T2V: {Endpoint: "kling/v4.5-preview/text-to-video", UnitPrice: 0.066},
			I2V: {Endpoint: "kling/v4.5-preview/image-to-video", UnitPrice: 0.066, Omit: []string{"aspect_ratio"}},
		},
		PromptOptional:  true,
		StartFrameField: "start_image_url",
		EndFrameField:   "end_image_url",
		ResLower:        true,
	},
	"fal-ai/kling-video/o3/4k": {
		Modes: map[mode]modeSpec{
			T2V: {Endpoint: "fal-ai/kling-video/o3/4k/text-to-video", UnitPrice: 0.42},
			I2V: {Endpoint: "fal-ai/kling-video/o3/4k/image-to-video", UnitPrice: 0.42, Omit: []string{"aspect_ratio"}},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		DurationUnit:    "string",
	},
	"kling/v4/video-to-video/edit": {
		Modes:         map[mode]modeSpec{V2V: {Endpoint: "kling/v4/video-to-video/edit", UnitPrice: 0.157}},
		VideoField:    "video_url",
		RefImageField: "image_urls",
		ResLower:      true,
	},
	"kling/v4/flash/video-to-video": {
		Modes:         map[mode]modeSpec{V2V: {Endpoint: "kling/v4/flash/video-to-video", UnitPrice: 0.094}},
		VideoField:    "video_url",
		RefImageField: "image_urls",
		ResLower:      true,
	},
	"lightricks/ltx-2.5/pro":  ltx("pro", nil, nil),
	"lightricks/ltx-2.5/fast": ltx("fast", map[string]any{"2K": "1440p", "4K": "2160p"}, ltxFastLength),
	"lightricks/ltx-2.5/shot-edit": {
		Modes:         map[mode]modeSpec{V2V: {Endpoint: "lightricks/ltx-2.5/shot-edit", UnitPrice: 0.12}},
		VideoField:    "video_url",
		RefImageField: "-",
		Adjust:        shotKeyframes,
	},
	"lightricks/ltx-2.5/upscale": {
		Modes:       map[mode]modeSpec{V2V: {Endpoint: "lightricks/ltx-2.5/upscale", UnitPrice: 0.08}},
		PromptField: "-",
		VideoField:  "video_url",
		ResLower:    true,
	},
	"lightricks/ltx-2.5/reframe": {
		Modes:       map[mode]modeSpec{V2V: {Endpoint: "lightricks/ltx-2.5/reframe", UnitPrice: 0.1}},
		PromptField: "-",
		VideoField:  "video_url",
	},
	"lightricks/ltx-2.5/compositing": {
		Modes:       map[mode]modeSpec{V2V: {Endpoint: "lightricks/ltx-2.5/compositing", UnitPrice: 0.2}},
		PromptField: "-",
		VideoField:  "video_url",
	},
	// The layout is the clip, the look one picture; the prompt says what
	// the render shows.
	"lightricks/ltx-2.5/layout-to-render": {
		Modes:         map[mode]modeSpec{V2V: {Endpoint: "lightricks/ltx-2.5/layout-to-render", UnitPrice: 0.15}},
		VideoField:    "video_url",
		RefImageField: "reference_image_url",
		Adjust:        needs("reference_image_url", "a picture of the look"),
	},
	// bounce: the result is as long as the sound, a shorter clip played
	// forward and back with no jump, which is what the estimate prices.
	"descript/lipsync/v2.5": {
		Modes:         map[mode]modeSpec{V2V: {Endpoint: "descript/lipsync/v2.5", UnitPrice: 0.08}},
		PromptField:   "-",
		VideoField:    "video_url",
		RefAudioField: "audio_url",
		Fixed:         map[string]any{"sync_mode": "bounce"},
		Adjust:        needs("audio_url", "a sound for the lips to follow"),
	},
	"fal-ai/recast-pro": {
		Modes:          map[mode]modeSpec{V2V: {Endpoint: "fal-ai/recast-pro", UnitPrice: 0.12}},
		PromptOptional: true,
		VideoField:     "video_url",
		RefImageField:  "reference_image_urls",
		ResLower:       true,
		Rename:         map[string]string{"keep_outfit": "keep_original_outfit"},
	},
	// The clip in another language, with its own picture; the sound alone,
	// which comes beside it, framy does not keep.
	"bytedance/seed-audio-1.5/video-translation": {
		Modes:       map[mode]modeSpec{V2V: {Endpoint: "bytedance/seed-audio-1.5/video-translation", UnitPrice: 0.9}},
		PromptField: "-",
		VideoField:  "video_url",
		Rename:      map[string]string{"language": "target_language"},
	},
	"blackforestlabs/flux-3-max/video": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "blackforestlabs/flux-3-max/text-to-video", UnitPrice: 0.05525},
			I2V:   {Endpoint: "blackforestlabs/flux-3-max/image-to-video", UnitPrice: 0.05525},
			Ref2V: {Endpoint: "blackforestlabs/flux-3-max/keyframes-to-video", UnitPrice: 0.05525},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		RefImageField:   "-",
		Adjust:          fluxKeyframes,
	},
	"pixverse/v6/max": {
		Modes: map[mode]modeSpec{
			T2V: {Endpoint: "pixverse/v6/max/text-to-video", UnitPrice: 0.009},
			I2V: {Endpoint: "pixverse/v6/max/image-to-video", UnitPrice: 0.009, Omit: []string{"aspect_ratio"}},
		},
		StartFrameField: "image_url",
		Rename: map[string]string{
			"generate_audio": "generate_audio_switch", "multi_clip": "generate_multi_clip_switch",
			"art_style": "style",
		},
	},
	"pixverse/v7": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "pixverse/v7/text-to-video", UnitPrice: 0.07104, AutoAspect: "-"},
			I2V:   {Endpoint: "pixverse/v7/image-to-video", UnitPrice: 0.07104, Omit: []string{"aspect_ratio"}},
			Ref2V: {Endpoint: "pixverse/v7/reference-to-video", UnitPrice: 0.07104},
		},
		StartFrameField: "image_url",
		RefImageField:   "-",
		RefVideoField:   "-",
		RefAudioField:   "-",
		ResLower:        true,
		Rename:          map[string]string{"generate_audio": "generate_audio_switch"},
		Adjust:          pixverseReferences,
	},
	"fal-ai/vidu/q4": {
		Modes: map[mode]modeSpec{
			// Vidu's text-to-video is its reference endpoint with no
			// references.
			T2V:   {Endpoint: "fal-ai/vidu/q4/reference-to-video", UnitPrice: 0.0035},
			I2V:   {Endpoint: "fal-ai/vidu/q4/image-to-video", UnitPrice: 0.0035, Omit: []string{"aspect_ratio", "generate_audio"}},
			Ref2V: {Endpoint: "fal-ai/vidu/q4/reference-to-video", UnitPrice: 0.0035},
		},
		StartFrameField: "image_url",
		RefImageField:   "reference_image_urls",
		RefAudioField:   "reference_audio_urls",
		Rename:          map[string]string{"generate_audio": "audio"},
	},
	"fal-ai/kandinsky6-pro": {
		Modes: map[mode]modeSpec{
			T2V: {Endpoint: "fal-ai/kandinsky6-pro/text-to-video", UnitPrice: 1.35, AutoAspect: "16:9"},
			I2V: {Endpoint: "fal-ai/kandinsky6-pro/image-to-video", UnitPrice: 1.4},
		},
		StartFrameField: "image_url",
	},
	"bytedance/omnihuman/v2": {
		Modes:          map[mode]modeSpec{LipSync: {Endpoint: "bytedance/omnihuman/v2", UnitPrice: 0.105}},
		PromptOptional: true,
		RefImageField:  "image_url",
		AudioField:     "audio_url",
	},
	"minimax/h3-max":       hailuo("minimax/h3-max", 0.05, 0.05),
	"minimax/h3-max-turbo": hailuo("minimax/h3-max-turbo", 0.025, 0.05),
	"minimax/h3-max/camera-controls": {
		Modes:           map[mode]modeSpec{I2V: {Endpoint: "minimax/h3-max/camera-controls", UnitPrice: 0.05}},
		PromptOptional:  true,
		StartFrameField: "image_url",
		ResUpper:        true,
		Rename:          map[string]string{"camera_motion": "free_camera_preset"},
		// fal requires prompt_expansion_mode; balanced is its default.
		Fixed: map[string]any{"prompt_expansion_mode": "balanced"},
	},
	"minimax/h3-max/relight": {
		Modes:         map[mode]modeSpec{V2V: {Endpoint: "minimax/h3-max/relight", UnitPrice: 0.05}},
		PromptField:   "-",
		VideoField:    "video_url",
		RefImageField: "reference_image_url",
		ResUpper:      true,
		Values:        map[string]map[string]any{"aspect_ratio": {"auto": "adaptive"}},
	},
	"minimax/h3-max/extend-video": {
		Modes:         map[mode]modeSpec{Extend: {Endpoint: "minimax/h3-max/extend-video", UnitPrice: 0.05}},
		VideoField:    "video_url",
		RefAudioField: "reference_audio_urls",
		ResUpper:      true,
		Rename:        map[string]string{"extend_output": "output"},
	},
	"kandinsky/video-sr/v2": {
		Modes:       map[mode]modeSpec{V2V: {Endpoint: "kandinsky/video-sr/v2", UnitPrice: 0.0003}},
		PromptField: "-",
		VideoField:  "video_url",
	},
	"topaz/upscale/video/precision": {
		Modes:       map[mode]modeSpec{V2V: {Endpoint: "topaz/upscale/video/precision", UnitPrice: 0.01}},
		PromptField: "-",
		VideoField:  "video_url",
		Rename:      map[string]string{"enhance_model": "model", "fps": "target_fps", "codec": "H264_output"},
		Values: map[string]map[string]any{
			"codec": {"h264": true, "h265": false},
			"enhance_model": {
				"proteus": "Proteus", "proteus_natural": "Proteus Natural", "iris": "Iris", "iris_low_quality": "Iris Low Quality",
				"dione_dv": "Dione DV", "dione_tv": "Dione TV", "dione_robust": "Dione Robust", "dione_dehalo": "Dione Dehalo",
				"dione_robust_dehalo": "Dione Robust Dehalo", "artemis_high_quality": "Artemis High Quality",
				"artemis_medium_quality": "Artemis Medium Quality", "artemis_low_quality": "Artemis Low Quality",
				"artemis_strong_halo": "Artemis Strong Halo", "artemis_medium_halo": "Artemis Medium Halo",
				"artemis_aliasing_moire": "Artemis Aliasing & Moire", "gaia_hq": "Gaia HQ", "gaia_cg": "Gaia CG",
				"gaia_2": "Gaia 2", "rhea": "Rhea", "theia_fine_tune_detail": "Theia Fine Tune Detail",
				"theia_fine_tune_fidelity": "Theia Fine Tune Fidelity",
			},
		},
		Adjust: topazVideoAdjust,
	},
	"topaz/bit-depth/video": {
		Modes:       map[mode]modeSpec{V2V: {Endpoint: "topaz/bit-depth/video", UnitPrice: 0.01}},
		PromptField: "-",
		VideoField:  "video_url",
	},
	"bytedance/seedance-2.6":              seedance("bytedance/seedance-2.6", 0.0234),
	"bytedance/seedance-2.6/edit":         seedanceClip("bytedance/seedance-2.6", 0.0234, V2V, "editing"),
	"bytedance/seedance-2.6/extend":       seedanceClip("bytedance/seedance-2.6", 0.0234, Extend, "extension"),
	"bytedance/seedance-2.6/flash":        seedance("bytedance/seedance-2.6/flash", 0.0094),
	"bytedance/seedance-2.6/flash/edit":   seedanceClip("bytedance/seedance-2.6/flash", 0.0094, V2V, "editing"),
	"bytedance/seedance-2.6/flash/extend": seedanceClip("bytedance/seedance-2.6/flash", 0.0094, Extend, "extension"),
	"bytedance/seedance-2.5/us":           seedance("bytedance/seedance-2.5/us", 0.0214),
	"bytedance/seedance-2.5/flash":        seedance("bytedance/seedance-2.5/flash", 0.014),
	"tbc/mischief/mischief-2": {
		// One endpoint for words alone and for frames. With no words fal
		// films its example prompt, so a run always sends them.
		Modes: map[mode]modeSpec{
			T2V: {Endpoint: "tbc/mischief/mischief-2/image-to-video", UnitPrice: 0.02},
			I2V: {Endpoint: "tbc/mischief/mischief-2/image-to-video", UnitPrice: 0.02},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		// 768p is its one size, and it has no field for it.
		Rename: map[string]string{"generate_audio": "audio", "resolution": "-"},
	},
	"fal-ai/veo3.1":      veo("fal-ai/veo3.1", 0.4, true),
	"fal-ai/veo3.1/fast": veo("fal-ai/veo3.1/fast", 0.15, true),
	"fal-ai/veo3.1/lite": veo("fal-ai/veo3.1/lite", 0.05, false),
	"xai/grok-imagine-video/v1.5": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "xai/grok-imagine-video/v1.5/text-to-video", UnitPrice: 0.01},
			I2V:   {Endpoint: "xai/grok-imagine-video/v1.5/image-to-video", UnitPrice: 0.01, Omit: []string{"aspect_ratio"}},
			Ref2V: {Endpoint: "xai/grok-imagine-video/v1.5/reference-to-video", UnitPrice: 0.01},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		RefImageField:   "reference_image_urls",
		Adjust:          grokReferences,
	},
	"xai/grok-imagine-video/v1.5/lite": {
		Modes: map[mode]modeSpec{
			T2V: {Endpoint: "xai/grok-imagine-video/v1.5/lite/text-to-video", UnitPrice: 0.01},
			I2V: {Endpoint: "xai/grok-imagine-video/v1.5/lite/image-to-video", UnitPrice: 0.01, Omit: []string{"aspect_ratio"}},
		},
		StartFrameField: "image_url",
	},
	"google/gemini-omni-flash/v1.2": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "google/gemini-omni-flash/v1.2/text-to-video", UnitPrice: 0.0273},
			I2V:   {Endpoint: "google/gemini-omni-flash/v1.2/image-to-video", UnitPrice: 0.0273},
			Ref2V: {Endpoint: "google/gemini-omni-flash/v1.2/reference-to-video", UnitPrice: 0.0273},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		RefImageField:   "image_urls",
		RefVideoField:   "reference_video_urls",
		ResLower:        true,
	},
	"heygen/heygen-video": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "heygen/heygen-video/text-to-video", UnitPrice: 0.02, AutoAspect: "16:9"},
			I2V:   {Endpoint: "heygen/heygen-video/image-to-video", UnitPrice: 0.02, Omit: []string{"aspect_ratio"}},
			Ref2V: {Endpoint: "heygen/heygen-video/reference-to-video", UnitPrice: 0.02, AutoAspect: "adaptive"},
		},
		StartFrameField: "image_url",
		RefImageField:   "reference_image_urls",
		RefVideoField:   "reference_video_urls",
		RefAudioField:   "reference_audio_urls",
		ResLower:        true,
	},
	"sand-ai/magi-2": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "sand-ai/magi-2/text-to-video", UnitPrice: 0.1},
			I2V:   {Endpoint: "sand-ai/magi-2/image-to-video", UnitPrice: 0.1},
			Ref2V: {Endpoint: "sand-ai/magi-2/reference-to-video", UnitPrice: 0.1},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		RefImageField:   "reference_image_urls",
		RefVideoField:   "reference_video_urls",
		RefAudioField:   "reference_audio_urls",
	},
	// Text to video and reference to video have no ratio of their own;
	// image to video follows the start frame.
	"meta/muse-video-2": {
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: "meta/muse-video-2/text-to-video", UnitPrice: 0.08, AutoAspect: "16:9"},
			I2V:   {Endpoint: "meta/muse-video-2/image-to-video", UnitPrice: 0.08, AutoAspect: "-"},
			Ref2V: {Endpoint: "meta/muse-video-2/reference-to-video", UnitPrice: 0.08, AutoAspect: "16:9"},
		},
		StartFrameField: "image_url",
		RefImageField:   "reference_image_urls",
		RefAudioField:   "reference_audio_urls",
	},
	// The clip to edit is the first of video_urls.
	"meta/muse-video-2/video-to-video": {
		Modes:         map[mode]modeSpec{V2V: {Endpoint: "meta/muse-video-2/video-to-video", UnitPrice: 0.08, AutoAspect: "-"}},
		VideoField:    "video_urls",
		RefImageField: "reference_image_urls",
		RefAudioField: "reference_audio_urls",
	},
	"meta/muse-video-2/continue-video": {
		Modes:         map[mode]modeSpec{Extend: {Endpoint: "meta/muse-video-2/continue-video", UnitPrice: 0.08, AutoAspect: "-"}},
		VideoField:    "video_url",
		RefImageField: "reference_image_urls",
		RefAudioField: "reference_audio_urls",
	},
	"blackforestlabs/flux-3.1/video": flux31Video(),
	"veed/reframe": {
		Modes:       map[mode]modeSpec{V2V: {Endpoint: "veed/reframe", UnitPrice: 0.5}},
		PromptField: "-",
		VideoField:  "video_url",
	},

	// ---- Speech ----

	"bytedance/seed-tts/v3": {
		Modes:       map[mode]modeSpec{TTS: {Endpoint: "bytedance/seed-tts/v3", UnitPrice: 0.02}},
		PromptField: "text",
		Rename:      map[string]string{"response_format": "output_format", "instructions": "voice_instruction"},
		// fal writes Norwegian Bokmal as no and Odia as ory.
		Values: map[string]map[string]any{"language": {"nb": "no", "or": "ory"}},
	},
	"bytedance/seed-audio-1.5/text-to-audio": {
		Modes:         map[mode]modeSpec{TTS: {Endpoint: "bytedance/seed-audio-1.5/text-to-audio", UnitPrice: 0.15}},
		RefImageField: "image_url",
		RefAudioField: "audio_urls",
		Rename:        map[string]string{"response_format": "output_format"},
		Values:        map[string]map[string]any{"response_format": {"opus": "ogg_opus"}},
	},
	// The words are performed in time with the clip; the answer is a sound.
	// fal's unit is a minute of the clip.
	"bytedance/seed-audio-1.5/video-dubbing": {
		Modes:         map[mode]modeSpec{TTS: {Endpoint: "bytedance/seed-audio-1.5/video-dubbing", UnitPrice: 0.6}},
		VideoField:    "video_url",
		RefAudioField: "audio_urls",
		Rename:        map[string]string{"response_format": "output_format"},
		Values:        map[string]map[string]any{"response_format": {"opus": "ogg_opus"}},
	},
	// fal's unit is a minute of the sound for each track that comes back.
	"bytedance/seed-audio-1.5/stem-separation": {
		Modes:         map[mode]modeSpec{TTS: {Endpoint: "bytedance/seed-audio-1.5/stem-separation", UnitPrice: 0.05}},
		PromptField:   "-",
		RefAudioField: "audio_url",
		Rename:        map[string]string{"response_format": "output_format"},
		Values:        map[string]map[string]any{"response_format": {"opus": "ogg_opus"}},
	},
	"elevenlabs/tts/eleven-v4":                     elevenTTS("elevenlabs/tts/eleven-v4", 0.08),
	"elevenlabs/tts/eleven-v4-turbo":               elevenTTS("elevenlabs/tts/eleven-v4-turbo", 0.04),
	"google/gemini-3.8-flash-tts":                  geminiVoice("google/gemini-3.8-flash-tts", 0.045),
	"google/gemini-3.8-flash-lite-tts":             geminiVoice("google/gemini-3.8-flash-lite-tts", 0.03),
	"microsoft/mai-voice-2.1/text-to-speech":       maiVoice("microsoft/mai-voice-2.1/text-to-speech", 0.022),
	"microsoft/mai-voice-2.1/flash/text-to-speech": maiVoice("microsoft/mai-voice-2.1/flash/text-to-speech", 0.015),
	"heygen/heygen-voice":                          heygenVoice("heygen/heygen-voice", 0.03),
	"heygen/heygen-voice/turbo":                    heygenVoice("heygen/heygen-voice/turbo", 0.004),
	"alibaba/qwen-audio-3.1-tts/plus":              qwenVoice("alibaba/qwen-audio-3.1-tts/plus", 0.03),
	// Flash bills tokens, so its unit is a dollar.
	"alibaba/qwen-audio-3.1-tts/flash": qwenVoice("alibaba/qwen-audio-3.1-tts/flash", 1.0),
}

// imageSizes are fal's image_size presets by aspect ratio.
var imageSizes = map[string]any{
	"1:1": "square_hd", "4:3": "landscape_4_3", "3:4": "portrait_4_3", "16:9": "landscape_16_9",
	"9:16": "portrait_16_9", "3:2": "landscape_3_2", "2:3": "portrait_3_2",
}

func withAuto(sizes map[string]any) map[string]any {
	out := map[string]any{"auto": "auto"}
	for k, v := range sizes {
		out[k] = v
	}
	return out
}

// perceptionTarget puts the words of a map of objects where fal reads what
// to look for; the other maps take them as a hint.
func perceptionTarget(r *request) error {
	if r.setting("map_kind") != "objects" {
		return nil
	}
	if words, ok := r.body["prompt"]; ok {
		r.body["target"] = words
		delete(r.body, "prompt")
	}
	return nil
}

func flux31Image() offerSpec {
	s := fluxImage("blackforestlabs/flux-3.1", 0.03, nil)
	s.Rename = map[string]string{"quality": "-"}
	s.ExtraPrices = map[string]float64{
		"blackforestlabs/flux-3.1/fast/text-to-image": 0.015,
		"blackforestlabs/flux-3.1/fast/edit-image":    0.015,
	}
	s.Adjust = func(r *request) error {
		if q := r.setting("quality"); q == "" || q == "low" {
			if r.mode == I2I {
				r.endpoint = "blackforestlabs/flux-3.1/fast/edit-image"
			} else {
				r.endpoint = "blackforestlabs/flux-3.1/fast/text-to-image"
			}
		}
		return nil
	}
	return s
}

// flux31Video is FLUX 3.1 Video: quality low goes to BFL's fast mode, a
// set of endpoints of its own at a lower price, as OpenRouter's quality
// does. fal writes 2K and 4K as 1440p and 2160p.
func flux31Video() offerSpec {
	const app = "blackforestlabs/flux-3.1/"
	fast := map[mode]string{
		T2V:   app + "fast/text-to-video",
		I2V:   app + "fast/image-to-video",
		Ref2V: app + "fast/reference-to-video",
	}
	return offerSpec{
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: app + "text-to-video", UnitPrice: 0.12},
			I2V:   {Endpoint: app + "image-to-video", UnitPrice: 0.12},
			Ref2V: {Endpoint: app + "reference-to-video", UnitPrice: 0.13},
		},
		StartFrameField: "image_url",
		RefImageField:   "image_urls",
		RefVideoField:   "video_urls",
		RefAudioField:   "audio_urls",
		Rename:          map[string]string{"quality": "-"},
		Values:          map[string]map[string]any{"resolution": {"2K": "1440p", "4K": "2160p"}},
		ExtraPrices: map[string]float64{
			fast[T2V]: 0.1, fast[I2V]: 0.1, fast[Ref2V]: 0.11,
		},
		Adjust: func(r *request) error {
			if q := r.setting("quality"); q == "" || q == "low" {
				r.endpoint = fast[r.mode]
			}
			return nil
		},
	}
}

func fluxImage(app string, unit float64, res map[string]any) offerSpec {
	s := offerSpec{
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: app + "/text-to-image", UnitPrice: unit},
			I2I: {Endpoint: app + "/edit-image", UnitPrice: unit},
		},
		ImageField: "image_urls",
		ResLower:   true,
	}
	if res != nil {
		s.Values = map[string]map[string]any{"resolution": res}
	}
	return s
}

func gptImage(app string) offerSpec {
	return offerSpec{
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: app + "/text-to-image", UnitPrice: 1.0},
			I2I: {Endpoint: app + "/edit", UnitPrice: 1.0},
		},
		ImageField: "image_urls",
		Rename:     map[string]string{"size": "-", "complexity": "reasoning_effort", "n": "num_images"},
		Adjust:     gptSize,
	}
}

// muse is Muse Image and Muse Image 2: $0.01 an image, and an aspect ratio
// fal writes in whole numbers, left out for Muse to choose.
func muse(t2i, edit string) offerSpec {
	return offerSpec{
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: t2i, UnitPrice: 0.01, AutoAspect: "-"},
			I2I: {Endpoint: edit, UnitPrice: 0.01, AutoAspect: "-"},
		},
		ImageField: "image_urls",
		Rename:     map[string]string{"n": "num_images"},
		Values:     map[string]map[string]any{"aspect_ratio": {"2.35:1": "47:20", "9:19.5": "18:39", "19.5:9": "39:18"}},
	}
}

// wan is HappyWan and Wan 3.0, whose endpoints share their fields.
func wan(app string, unit float64) offerSpec {
	return offerSpec{
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: app + "/text-to-video", UnitPrice: unit},
			I2V:   {Endpoint: app + "/image-to-video", UnitPrice: unit},
			Ref2V: {Endpoint: app + "/reference-to-video", UnitPrice: unit},
		},
		StartFrameField: "start_image_url",
		EndFrameField:   "end_image_url",
		RefImageField:   "reference_image_urls",
		RefVideoField:   "reference_video_urls",
		RefAudioField:   "reference_audio_urls",
		Rename:          map[string]string{"generate_audio": "audio"},
		ResLower:        true,
		Values:          map[string]map[string]any{"aspect_ratio": {"auto": "adaptive"}},
	}
}

// wanClip is Happy Wan's edit and extension of a clip. Only the edit takes
// pictures and sounds beside it.
func wanClip(m mode, endpoint string) offerSpec {
	s := offerSpec{
		Modes:      map[mode]modeSpec{m: {Endpoint: endpoint, UnitPrice: 0.025}},
		VideoField: "video_url",
		ResLower:   true,
		Rename:     map[string]string{"generate_audio": "audio"},
	}
	if m == V2V {
		s.RefImageField, s.RefAudioField = "reference_image_urls", "reference_audio_urls"
	}
	return s
}

func ltx(tier string, res map[string]any, adjust func(*request) error) offerSpec {
	s := offerSpec{
		Modes: map[mode]modeSpec{
			T2V: {Endpoint: "lightricks/ltx-2.5/text-to-video/" + tier, UnitPrice: 0.01, AutoAspect: "16:9"},
			I2V: {Endpoint: "lightricks/ltx-2.5/image-to-video/" + tier, UnitPrice: 0.01},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		Adjust:          adjust,
	}
	if res != nil {
		s.Values = map[string]map[string]any{"resolution": res}
	}
	return s
}

func hailuo(app string, unit, refUnit float64) offerSpec {
	return offerSpec{
		Modes: map[mode]modeSpec{
			T2V:   {Endpoint: app + "/text-to-video", UnitPrice: unit, AutoAspect: "16:9"},
			I2V:   {Endpoint: app + "/image-to-video", UnitPrice: unit, Omit: []string{"aspect_ratio"}},
			Ref2V: {Endpoint: app + "/reference-to-video", UnitPrice: refUnit, AutoAspect: "adaptive"},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		RefImageField:   "reference_image_urls",
		RefVideoField:   "reference_video_urls",
		RefAudioField:   "reference_audio_urls",
		ResUpper:        true,
		// fal requires prompt_expansion_mode; balanced is its default.
		Fixed: map[string]any{"prompt_expansion_mode": "balanced"},
	}
}

func seedance(app string, unit float64) offerSpec {
	return offerSpec{
		Modes: map[mode]modeSpec{
			T2V: {Endpoint: app + "/text-to-video", UnitPrice: unit},
			// The frame gives the shape.
			I2V: {Endpoint: app + "/image-to-video", UnitPrice: unit, Omit: []string{"aspect_ratio"},
				Fixed: map[string]any{"aspect_ratio": "auto"}},
			Ref2V: {Endpoint: app + "/reference-to-video", UnitPrice: unit, Fixed: map[string]any{"task": "reference"}},
		},
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		RefImageField:   "image_urls",
		RefVideoField:   "video_urls",
		RefAudioField:   "audio_urls",
		ResLower:        true,
		DurationUnit:    "string",
		Values:          map[string]map[string]any{"codec": {"h264": "H264", "h265": "H265"}},
	}
}

// seedanceClip is Seedance 2.6 or 2.6 Flash working on a clip: its reference-to-video
// with the task named, which takes the clip's shape (and, editing, its
// length) whatever the request says.
func seedanceClip(app string, unit float64, m mode, task string) offerSpec {
	s := seedance(app, unit)
	ref := s.Modes[Ref2V]
	ref.Fixed = map[string]any{"task": task}
	s.Modes = map[mode]modeSpec{m: ref}
	s.StartFrameField, s.EndFrameField, s.RefVideoField = "", "", ""
	s.VideoField = "video_urls"
	return s
}

func maiImage(app string) offerSpec {
	return offerSpec{
		Modes: map[mode]modeSpec{
			// The text-to-image endpoint has no auto size; the edit one
			// takes the source's shape when the size is left out.
			T2I: {Endpoint: app + "/text-to-image", UnitPrice: 1.0, AutoAspect: "square_hd"},
			I2I: {Endpoint: app + "/edit", UnitPrice: 1.0, AutoAspect: "-"},
		},
		ImageField: "image_urls",
		ImageSize:  imageSizes,
	}
}

func elevenTTS(endpoint string, unit float64) offerSpec {
	return offerSpec{
		Modes:       map[mode]modeSpec{TTS: {Endpoint: endpoint, UnitPrice: unit}},
		PromptField: "text",
		Rename:      map[string]string{"language": "language_code", "response_format": "output_format"},
		Values: map[string]map[string]any{
			"language":        {"nb": "no"},
			"response_format": {"mp3": "mp3_44100_128", "opus": "opus_48000_128"},
		},
	}
}

func veo(app string, unit float64, hasRef bool) offerSpec {
	modes := map[mode]modeSpec{
		T2V: {Endpoint: app, UnitPrice: unit, AutoAspect: "16:9"},
		I2V: {Endpoint: app + "/image-to-video", UnitPrice: unit},
	}
	if hasRef {
		modes[Ref2V] = map[bool]modeSpec{true: {
			Endpoint: app + "/reference-to-video", UnitPrice: unit, AutoAspect: "16:9",
			Omit: []string{"negative_prompt", "seed"},
		}}[true]
	}
	flf := app + "/first-last-frame-to-video"
	s := offerSpec{
		Modes:           modes,
		StartFrameField: "image_url",
		EndFrameField:   "end_image_url",
		ResLower:        true,
		DurationUnit:    "s",
		ExtraPrices:     map[string]float64{flf: unit},
		Adjust: func(r *request) error {
			if r.mode == I2V && r.body["end_image_url"] != nil {
				r.endpoint = flf
				r.body["first_frame_url"] = r.body["image_url"]
				r.body["last_frame_url"] = r.body["end_image_url"]
				delete(r.body, "image_url")
				delete(r.body, "end_image_url")
			}
			if r.mode == Ref2V {
				if d := r.setting("duration"); d != "" && d != "8" {
					return refused("%s makes 8 s videos from reference images, not %s s", r.of.ID, d)
				}
			}
			return nil
		},
	}
	if hasRef {
		s.RefImageField = "image_urls"
	}
	return s
}

func geminiVoice(endpoint string, unit float64) offerSpec {
	return offerSpec{
		Modes:  map[mode]modeSpec{TTS: {Endpoint: endpoint, UnitPrice: unit}},
		Rename: map[string]string{"instructions": "style_instructions"},
	}
}

// maiVoice is MAI-Voice: framy's voice ids are OpenRouter's, which end with
// the model (en-US-Harper:MAI-Voice-2.1), and fal's do not.
func maiVoice(endpoint string, unit float64) offerSpec {
	return offerSpec{
		Modes:       map[mode]modeSpec{TTS: {Endpoint: endpoint, UnitPrice: unit}},
		PromptField: "text",
		Rename:      map[string]string{"response_format": "output_format"},
		Values:      map[string]map[string]any{"response_format": {"opus": "ogg_opus"}},
		Adjust: func(r *request) error {
			if v, _, ok := strings.Cut(r.setting("voice"), ":"); ok {
				r.body["voice"] = v
			}
			return nil
		},
	}
}

// heygenVoiceNames maps framy's lowercase HeyGen voice ids (matching OpenRouter
// and the sample store) to the Title Case strings fal.ai's endpoints expect.
var heygenVoiceNames = map[string]any{
	"jonah": "Jonah", "nadine": "Nadine", "tabitha": "Tabitha", "bram": "Bram",
	"gareth": "Gareth", "noelle": "Noelle", "meredith": "Meredith", "sabrina": "Sabrina",
	"lucian": "Lucian", "weston": "Weston", "vincent": "Vincent", "soren": "Soren",
	"elowen": "Elowen", "jocelyn": "Jocelyn", "marielle": "Marielle", "corinne": "Corinne",
	"kieran": "Kieran", "hugh": "Hugh", "ewan": "Ewan", "iona": "Iona",
	"cecily": "Cecily", "simon": "Simon", "felicity": "Felicity", "rory": "Rory",
}

func heygenVoice(endpoint string, unit float64) offerSpec {
	return offerSpec{
		Modes:         map[mode]modeSpec{TTS: {Endpoint: endpoint, UnitPrice: unit}},
		PromptField:   "text",
		RefAudioField: "reference_audio_url",
		// fal writes Filipino as tl and HeyGen voices in Title Case.
		Values: map[string]map[string]any{
			"language": {"fil": "tl"},
			"voice":    heygenVoiceNames,
		},
		Adjust: func(r *request) error {
			if r.body["reference_audio_url"] != nil {
				// The recording is the voice.
				delete(r.body, "voice")
			}
			return nil
		},
	}
}

// krea is Krea 3, from words or from pictures.
func krea(m mode, endpoint string) offerSpec {
	s := offerSpec{
		Modes:  map[mode]modeSpec{m: {Endpoint: endpoint, UnitPrice: 0.03}},
		Rename: map[string]string{"aspect_ratio": "-", "resolution": "-", "thinking_mode": "reasoning_level"},
		// fal writes Krea's fast mode as medium.
		Values: map[string]map[string]any{"thinking_mode": {"fast": "medium"}},
		Adjust: kreaSize,
	}
	if m == I2I {
		s.ImageField = "image_urls"
	}
	return s
}

// kreaSize always writes Krea's image_size: left out, it is about 4
// megapixels, which fal bills as 2K whatever resolution the run was priced at.
// The sides are rounded down to multiples of 16, so the picture is never
// larger than the one priced.
func kreaSize(r *request) error {
	res := cmp.Or(r.setting("resolution"), "1K")
	side, ok := map[string]float64{"1K": 1024, "2K": 2048}[res]
	if !ok {
		return refused("%s has no resolution %s", r.of.ID, res)
	}
	aspect := cmp.Or(r.setting("aspect_ratio"), "1:1")
	w, h, ok := ratio(aspect)
	if !ok {
		return refused("%s cannot read aspect ratio %s", r.of.ID, aspect)
	}
	down16 := func(x float64) int { return int(x/16+1e-9) * 16 }
	r.body["image_size"] = map[string]any{"width": down16(side * math.Sqrt(w/h)), "height": down16(side * math.Sqrt(h/w))}
	return nil
}

// qwenLanguages are fal's names of the languages Qwen-Audio's voices of one
// language speak; a voice of any other is "Other".
var qwenLanguages = map[string]string{
	"ar": "Arabic", "de": "German", "es": "Spanish", "fr": "French", "id": "Indonesian", "it": "Italian",
	"ja": "Japanese", "ko": "Korean", "ms": "Malay", "pt": "Portuguese", "ru": "Russian", "th": "Thai",
	"tl": "Filipino", "vi": "Vietnamese",
}

func qwenVoice(endpoint string, unit float64) offerSpec {
	return offerSpec{
		Modes:       map[mode]modeSpec{TTS: {Endpoint: endpoint, UnitPrice: unit}},
		PromptField: "text",
		Rename:      map[string]string{"instructions": "instruction"},
		Adjust: func(r *request) error {
			// A voice of one language ends with its code (veter_ru,
			// brisa_es_mx). Left out, fal reads the text as Mandarin or
			// English, which the other voices speak.
			name, ok := strings.CutPrefix(r.setting("voice"), "qwen-audio-3.1-tts-flash-")
			if !ok {
				return nil
			}
			_, code, ok := strings.Cut(name, "_")
			if !ok {
				return nil
			}
			code, _, _ = strings.Cut(code, "_")
			r.body["language"] = cmp.Or(qwenLanguages[code], "Other")
			return nil
		},
	}
}

// seedreamSize writes Seedream's image_size: auto_<res> for the model's
// own shape, else the width and height of the aspect ratio at the
// resolution's area, in multiples of 16 within the 0.92 to 8.3 megapixels
// the endpoint takes.
func seedreamSize(r *request) error {
	res := r.setting("resolution")
	if res == "" {
		res = "2K"
	}
	aspect := r.setting("aspect_ratio")
	if aspect == "" || aspect == "auto" {
		r.body["image_size"] = "auto_" + res
		return nil
	}
	side, ok := map[string]float64{"1K": 1024, "1.5K": 1536, "2K": 2048}[res]
	if !ok {
		return refused("%s has no resolution %s", r.of.ID, res)
	}
	w, h, ok := ratio(aspect)
	if !ok {
		return refused("%s cannot read aspect ratio %s", r.of.ID, aspect)
	}
	area := min(max(side*side, 921600), 8294400)
	width := math.Sqrt(area * w / h)
	height := width * h / w
	r.body["image_size"] = map[string]any{"width": round16(width), "height": round16(height)}
	return nil
}

// seedreamProSize writes Seedream 5.0 Pro's image_size: auto_<res> for the
// model's own shape, else the aspect ratio at the resolution's area with
// its sides rounded down to multiples of 16. fal.ai bills a picture by its
// area, $0.0675 up to 1536x1536 and $0.135 up to 2048x2048, so rounding up
// could cross into the dearer tier.
func seedreamProSize(r *request) error {
	res := cmp.Or(r.setting("resolution"), "2K")
	side, ok := map[string]float64{"1K": 1024, "1.5K": 1536, "2K": 2048}[res]
	if !ok {
		return refused("%s has no resolution %s", r.of.ID, res)
	}
	aspect := r.setting("aspect_ratio")
	if aspect == "" || aspect == "auto" {
		r.body["image_size"] = "auto_" + res
		return nil
	}
	return sizeDown16(r, side, aspect)
}

// h3Image is MiniMax H3 Image and its Highspeed twin. fal.ai bills both on
// MiniMax's tokens in units of a dollar, as it does Nano Banana's (its
// pricing API names no unit for them; the model pages give the token
// rates, 10 December 2026).
// h3Image's UnitPrice of $1 is that of fal.ai's other models billed in
// tokens (Nano Banana, GPT Image): its pages give H3 Image's token rates but
// no unit price (10 December 2026), and the pricing API, which needs a key,
// was not asked. The API's answer wins at run time.
func h3Image(app string) offerSpec {
	return offerSpec{
		Modes: map[mode]modeSpec{
			T2I: {Endpoint: app + "/text-to-image", UnitPrice: 1.0},
			I2I: {Endpoint: app + "/edit", UnitPrice: 1.0},
		},
		ImageField: "image_urls",
		Rename:     map[string]string{"aspect_ratio": "-", "resolution": "-", "n": "num_images"},
		Adjust: func(r *request) error {
			res := cmp.Or(r.setting("resolution"), "2K")
			side, ok := map[string]float64{"1K": 1024, "2K": 2048, "4K": 4096}[res]
			if !ok {
				return refused("%s has no resolution %s", r.of.ID, res)
			}
			return sizeDown16(r, side, cmp.Or(r.setting("aspect_ratio"), "1:1"))
		},
	}
}

// sizeDown16 writes image_size as the aspect ratio at side x side pixels,
// each side rounded down to a multiple of 16.
func sizeDown16(r *request, side float64, aspect string) error {
	w, h, ok := ratio(aspect)
	if !ok {
		return refused("%s cannot read aspect ratio %s", r.of.ID, aspect)
	}
	down16 := func(x float64) int { return int(x/16+1e-9) * 16 }
	r.body["image_size"] = map[string]any{"width": down16(side * math.Sqrt(w/h)), "height": down16(side * math.Sqrt(h/w))}
	return nil
}

// ratio reads "16:9".
func ratio(s string) (float64, float64, bool) {
	a, b, ok := strings.Cut(s, ":")
	if !ok {
		return 0, 0, false
	}
	w, err1 := strconv.ParseFloat(a, 64)
	h, err2 := strconv.ParseFloat(b, 64)
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func round16(x float64) int64 { return int64(math.Round(x/16)) * 16 }

// gptSize writes size "1536x1024" as fal's image_size, and leaves out the
// background and compression a GIF has no use for.
func gptSize(r *request) error {
	if size := r.setting("size"); size != "" {
		w, h, ok := strings.Cut(size, "x")
		width, err1 := strconv.Atoi(w)
		height, err2 := strconv.Atoi(h)
		if !ok || err1 != nil || err2 != nil {
			return refused("%s cannot read size %s", r.of.ID, size)
		}
		r.body["image_size"] = map[string]any{"width": width, "height": height}
	}
	if r.setting("output_format") == "gif" {
		delete(r.body, "background")
		delete(r.body, "output_compression")
	}
	return nil
}

// ideogramEdit: a high precision edit keeps the source's pixels, so its
// size and background, and the endpoint takes neither. "auto" background is
// omitted so Ideogram chooses.
func ideogramEdit(r *request) error {
	if r.setting("background") == "auto" {
		delete(r.body, "background")
	}
	if r.mode == I2I && r.setting("edit_precision") == "high" {
		delete(r.body, "image_size")
		delete(r.body, "background")
	}
	return nil
}

// topazVideoAdjust: Proteus Natural and Gaia 2 only run at 2x upscale.
func topazVideoAdjust(r *request) error {
	m := r.setting("enhance_model")
	if m != "proteus_natural" && m != "gaia_2" {
		return nil
	}
	if f, ok := floatNumber(r.settings["upscale_factor"]); ok && f != 2 {
		return refused("%s with %s only supports 2x upscale, not %gx", r.of.ID, m, f)
	}
	return nil
}

// oneVector: vectorizing a picture makes one vector, so a run that asks
// for more is refused rather than paid for fewer.
func oneVector(r *request) error {
	if r.mode == Vectorize && r.setting("n") != "" && r.setting("n") != "1" {
		return refused("%s vectorizes one picture into one vector; add a prompt for more", r.of.ID)
	}
	return nil
}

// ltxFastLength: LTX 2.5 Fast makes more than 10 s only at 1080p and below
// and at 24 or 25 fps.
func ltxFastLength(r *request) error {
	d, _ := strconv.ParseFloat(r.setting("duration"), 64)
	if d <= 10 {
		return nil
	}
	if res := r.setting("resolution"); res == "2K" || res == "4K" {
		return refused("%s makes at most 10 s at %s", r.of.ID, res)
	}
	if fps := r.setting("fps"); fps == "48" || fps == "50" {
		return refused("%s makes at most 10 s at %s fps", r.of.ID, fps)
	}
	return nil
}

// shotKeyframes writes the edited stills of LTX Shot Edit as keyframes,
// half a second apart from the clip's start: framy does not know the
// clip's length here, and each still has to fall on a frame of its own.
func shotKeyframes(r *request) error {
	if len(r.refImages) == 0 {
		return refused("%s needs at least one edited keyframe still", r.of.ID)
	}
	var frames []map[string]any
	for i, link := range r.refImages {
		frames = append(frames, map[string]any{"time": math.Round(float64(i)*50) / 100, "image_url": link})
	}
	r.body["keyframes"] = frames
	return nil
}

// fluxKeyframes writes the reference pictures of FLUX 3 Max Video as
// keyframes spread over the clip's frames at 24 fps: the first on frame 0,
// the last on the last frame.
func fluxKeyframes(r *request) error {
	if r.mode != Ref2V {
		return nil
	}
	secs, err := strconv.ParseFloat(r.setting("duration"), 64)
	if err != nil || secs <= 0 {
		secs = 5
		if p, ok := r.of.Params["duration"]; ok && p.Default != nil {
			if d, ok := floatNumber(p.Default); ok && d > 0 {
				secs = d
			}
		}
	}
	total := int(secs * 24)
	k := len(r.refImages)
	if k > total {
		return refused("%s takes at most %d keyframes in %v s", r.of.ID, total, secs)
	}
	var frames []map[string]any
	for i, link := range r.refImages {
		idx := 0
		if k > 1 {
			idx = int(math.Round(float64(i) * float64(total-1) / float64(k-1)))
		}
		frames = append(frames, map[string]any{"frame_index": idx, "image_url": link})
	}
	r.body["keyframes"] = frames
	return nil
}

// pixverseReferences writes the references of a PixVerse V7 run as its
// lists of named objects: Image1, Video1 and Audio1 onward, in the order
// they were attached, the names a prompt calls them by (@Image1), as Seed
// Audio's text names its clips. The model needs at least one picture or
// clip among them (References.AudioNeedsVisual).
func pixverseReferences(r *request) error {
	if r.mode != Ref2V {
		return nil
	}
	if len(r.refImages)+len(r.refVideos) == 0 {
		return refused("%s needs a picture or a clip among the references, not sounds alone", r.of.ID)
	}
	for _, l := range []struct {
		field, name, key string
		links            []string
	}{
		{"image_references", "Image", "image_url", r.refImages},
		{"video_references", "Video", "video_url", r.refVideos},
		{"audio_references", "Audio", "audio_url", r.refAudios},
	} {
		if len(l.links) == 0 {
			continue
		}
		refs := make([]map[string]any, len(l.links))
		for i, link := range l.links {
			refs[i] = map[string]any{l.key: link, "ref_name": l.name + strconv.Itoa(i+1)}
		}
		r.body[l.field] = refs
	}
	return nil
}

// needs refuses a run without the file a field has to carry.
func needs(field, what string) func(r *request) error {
	return func(r *request) error {
		if r.body[field] == nil {
			return refused("%s needs %s", r.of.ID, what)
		}
		return nil
	}
}

// grokReferences: Grok Imagine Video makes a video from references at
// 480p and 720p only.
func grokReferences(r *request) error {
	if r.mode == Ref2V && r.setting("resolution") == "1080p" {
		return refused("%s makes a video from references at 480p or 720p, not 1080p", r.of.ID)
	}
	return nil
}
