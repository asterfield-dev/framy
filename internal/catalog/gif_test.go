// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
)

// The sheet is ⌈√F⌉ frames to a row, empty cells of the last row included,
// and it fits while it is a picture OpenAI draws.
func TestGIFSheet(t *testing.T) {
	for _, tc := range []struct {
		w, h, frames, sw, sh int
		fits                 bool
	}{
		{512, 512, 12, 2048, 1536, true},
		{720, 720, 16, 2880, 2880, true},
		{960, 960, 9, 2880, 2880, true},
		{1024, 1024, 9, 3072, 3072, false},
		{1024, 1024, 6, 3072, 2048, true},
		{1024, 1024, 7, 3072, 3072, false},
		{1280, 720, 9, 3840, 2160, true},
		{1280, 720, 16, 5120, 2880, false},
		{960, 960, 16, 3840, 3840, false},
		{1536, 1024, 2, 3072, 1024, true},
		{1536, 1024, 5, 4608, 2048, false},
		{432, 768, 16, 1728, 3072, true},
		// Each of the four limits alone: the side (5.0 MP, 2.99:1), the
		// least pixels, and 3:1.
		{1936, 1296, 2, 3872, 1296, false},
		{1920, 1280, 2, 3840, 1280, true},
		{512, 512, 2, 1024, 512, false},
		{512, 512, 3, 1024, 1024, true},
		{16, 16, 9, 48, 48, false},
		{768, 432, 2, 1536, 432, false},
		{1280, 720, 2, 2560, 720, false},
		{1536, 1024, 2, 3072, 1024, true},
	} {
		sw, sh := GIFSheet(tc.w, tc.h, tc.frames)
		if sw != tc.sw || sh != tc.sh || GIFFits(tc.w, tc.h, tc.frames) != tc.fits {
			t.Errorf("%d frames of %dx%d: sheet %dx%d, fits %v; want %dx%d, %v",
				tc.frames, tc.w, tc.h, sw, sh, GIFFits(tc.w, tc.h, tc.frames), tc.sw, tc.sh, tc.fits)
		}
	}
}

// GPT Image 2.6 offers a GIF only the frame sizes whose sheet fits its
// frames; a size steps down as frames are added and back to a picture's when
// the format is a picture again; the API is told what does not fit.
func TestAGIFTakesTheSizesItsSheetFits(t *testing.T) {
	m := modelByID(t, Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay), "openai/gpt-image-2.6-sunburst")
	of := m.Offers[0]
	if of.Provider != OpenAI || len(of.Params["size"].GIFValues) == 0 {
		t.Fatalf("%s has no GIF sizes: %+v", of.ID, of.Params["size"])
	}
	sizes := func(s map[string]any) string { return fmt.Sprint(SizeChoices(of, s)) }
	if got := sizes(map[string]any{"output_format": "png"}); got != fmt.Sprint(of.Params["size"].Values) {
		t.Errorf("a still takes %s", got)
	}
	if got := sizes(map[string]any{"output_format": "gif"}); got != "[512x512 720x720 960x960 768x512 1152x768 512x768 768x1152 768x432 1280x720 432x768 720x1280]" {
		t.Errorf("a GIF of 9 frames takes %s", got)
	}
	if got := sizes(map[string]any{"output_format": "gif", "frame_count": 16}); got != "[512x512 720x720 768x512 512x768 768x432 432x768]" {
		t.Errorf("a GIF of 16 frames takes %s", got)
	}
	if got := sizes(map[string]any{"output_format": "gif", "frame_count": 2}); !strings.Contains(got, "1536x1024") {
		t.Errorf("a GIF of 2 frames takes %s", got)
	}

	for _, tc := range []struct {
		name string
		set  map[string]any
		want string
	}{
		{"a still's size on a GIF", map[string]any{"output_format": "gif", "size": "2048x2048"}, "960x960"},
		{"more frames", map[string]any{"output_format": "gif", "frame_count": 16, "size": "960x960"}, "720x720"},
		{"a frame size that fits", map[string]any{"output_format": "gif", "frame_count": 16, "size": "512x512"}, "512x512"},
		{"a wide still on a GIF", map[string]any{"output_format": "gif", "size": "2048x1152"}, "1280x720"},
		{"a wide frame, more frames", map[string]any{"output_format": "gif", "frame_count": 16, "size": "1280x720"}, "768x432"},
		{"a shape a GIF lacks", map[string]any{"output_format": "gif", "frame_count": 16, "size": "3840x2160"}, "768x432"},
		{"back to a picture", map[string]any{"output_format": "png", "size": "720x720"}, "1024x1024"},
		{"a wide frame back to a picture", map[string]any{"output_format": "png", "size": "768x432"}, "2048x1152"},
	} {
		s := tc.set
		FitGIF(of, s)
		if s["size"] != tc.want {
			t.Errorf("%s: size %v, want %s", tc.name, s["size"], tc.want)
		}
	}

	if err := CheckGIF(of, map[string]any{"output_format": "gif", "size": "1024x1024"}); err == nil || !strings.Contains(err.Error(), "3072x3072") {
		t.Errorf("9 frames of 1024x1024: %v", err)
	}
	if err := CheckGIF(of, map[string]any{"output_format": "gif", "size": "1024x1024", "frame_count": 4}); err != nil {
		t.Errorf("4 frames of 1024x1024: %v", err)
	}
	if err := CheckGIF(of, map[string]any{"output_format": "png", "size": "3840x2160"}); err != nil {
		t.Errorf("a still: %v", err)
	}
}

func TestGIFValuesAreFrameSizesOfAGIFModel(t *testing.T) {
	head := "provider: openai\nmodels:\n  - id: m\n    kind: image\n    name: M\n    pricing: [{billable: output_image, unit: image, cost_usd: 0.01}]\n    supported_parameters:\n"
	for name, tc := range map[string]struct{ params, want string }{
		"no GIF":     {"      size: {type: enum, values: [1024x1024], gif_values: [512x512]}\n", "makes no GIF"},
		"not a size": {"      output_format: {type: enum, values: [png, gif]}\n      quality: {type: enum, values: [low], gif_values: [low]}\n", "enum size only"},
		"not 16s":    {"      output_format: {type: enum, values: [png, gif]}\n      size: {type: enum, values: [1024x1024], gif_values: [500x500]}\n", "multiples of 16"},
		"not a WxH":  {"      output_format: {type: enum, values: [png, gif]}\n      size: {type: enum, values: [1024x1024], gif_values: [small]}\n", "multiples of 16"},
	} {
		_, err := LoadFiles(fstest.MapFS{"openai.yaml": {Data: []byte(head + tc.params)}})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}
