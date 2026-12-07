// SPDX-License-Identifier: Apache-2.0
package keys

import (
	"strings"
	"testing"
)

func TestLooksLikeKey(t *testing.T) {
	openAI := "sk-proj-" + strings.Repeat("aB3xY9", 12)
	openAIOld := "sk-" + strings.Repeat("Zq81nT3v", 6)
	openRouter := "sk-or-v1-" + strings.Repeat("0123456789abcdef", 4)
	gemini := "AIza" + strings.Repeat("Xy7_-Qw", 5)
	xai := "xai-" + strings.Repeat("Kq7vT2mW", 10)
	// 80 letters and digits, as a real key is, made up for this test.
	xai80 := "xai-" + "Hj3nQ8vLw2ZpT6yRb9XcK4dFg7MsA1eUo5iN0hVxJ3kBq8WtY2uP6zCrE9lD4fGm7aS1nHbT5vKj0oXw2QeR8yLi"
	alibaba := "sk-sp-" + strings.Repeat("a1B2c3D4e5", 6)
	eleven := "sk_" + strings.Repeat("0a1b2c3d4e5f", 4)
	// Made-up fal.ai keys of both forms: a UUID and a hex secret, and fal_….
	falUUID := "3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40:" + strings.Repeat("0f1e2d3c4b5a6978", 2)
	falNew := "fal_sk_" + strings.Repeat("a1b2c3d4", 3) + ":" + strings.Repeat("9e8d7c6b", 4)
	for name, text := range map[string]string{
		"an ElevenLabs key":         eleven,
		"a fal.ai key":              falUUID,
		"a fal.ai key, upper case":  strings.ToUpper(falUUID),
		"a fal.ai key env line":     "FAL_KEY=" + falUUID,
		"a fal.ai key in prose":     "my key is " + falUUID + ", thanks",
		"a fal.ai key in quotes":    `"` + falUUID + `"`,
		"a new fal.ai key":          falNew,
		"a new fal.ai key env line": "FAL_KEY=" + falNew,
		"an ElevenLabs env line":    "ELEVENLABS_API_KEY=" + eleven,
		"an Alibaba Token Plan key": alibaba,
		"a SpaceXSI key":            xai,
		"a SpaceXSI key in prose":   "here: " + xai + ", thanks",
		"a SpaceXSI key of 80":      xai80,
		"a SpaceXSI key env line":   "XAI_API_KEY=" + xai80,
		"an OpenAI project key":     openAI,
		"an old OpenAI key":         openAIOld,
		"an OpenRouter key":         openRouter,
		"a Gemini key":              gemini,
		"in a sentence":             "my key is " + openAI + " ok",
		"after a colon":             "key:" + gemini,
		"in quotes":                 `"` + openRouter + `"`,
		"in a code fence":           "```\n" + openAI + "\n```",
		"a service account key":     "sk-svcacct-" + strings.Repeat("Ab1_", 10),
		"with a trailing period":    openRouter + ".",
		"after a newline":           "hello\n" + gemini,
		"as an env line":            "OPENAI_API_KEY=" + openAI,
	} {
		if !LooksLikeKey(text) {
			t.Errorf("%s: not taken for a key", name)
		}
	}
	if !LooksLikeKey("nothing here", "caption: "+gemini) {
		t.Error("the second text was not read")
	}
	for name, text := range map[string]string{
		"nothing":              "",
		"prose":                "a red fox in the snow, soft light",
		"a short sk-":          "sk-1234",
		"a short AIza":         "AIza1234567",
		"a word ending in sk-": "task-" + strings.Repeat("a1", 12),
		"a path":               "/var/task-" + strings.Repeat("Ab1", 10),
		"lowercase prose":      "use sk-learn-pipeline-example for it",
		"a hyphenated phrase":  "a-sk-" + strings.Repeat("ab", 12),
		"AIza in the middle":   "xAIza" + strings.Repeat("a1", 20),
		"lowercase xai- prose": "the xai-image-generation-guide page",
		"xai- in the middle":   "grok-xai-" + strings.Repeat("Ab1", 10),
		"an xai model id":      "xai-grok-imagine-video-1.5",
		"an xai model in text": "the model xai-grok-2-vision-1212",
		"an xai release tag":   "tag xai-2026-12-02-release-notes",
		"an xai guide title":   "xai-Imagine-API-guide",
		"a Cyrillic sentence":  "нарисуй лису на снегу, мягкий свет",
		"a long URL":           "https://example.com/" + strings.Repeat("abc-", 20),
		"a UUID":               "job 3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40 failed",
		"a UUID and a port":    "3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40:8080",
		"a UUID and a time":    "3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40:12:30:45",
		"a UUID, short hex":    "3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40:" + strings.Repeat("ab12", 7),
		"a UUID and a word":    "3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40:" + strings.Repeat("deadbeef", 4),
		"a UUID inside a word": "x3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40:" + strings.Repeat("0f1e2d3c", 4),
		"a timestamp":          "2026-12-07T10:15:30Z",
		"a fal model id":       "fal-ai/flux-pro/v1.1-ultra",
		"fal_ prose":           "the fal_queue_status_endpoint_name page",
		"fal_ and a short hex": "fal_sk_" + strings.Repeat("a1b2c3d4", 3) + ":" + strings.Repeat("9e8d", 4),
		"fal_ in a word":       "xfal_sk_" + strings.Repeat("a1b2c3d4", 3) + ":" + strings.Repeat("9e8d7c6b", 4),
		"a git range":          "3f2a9c1e7b4d4e8a9c2f5d1e8b7a6c40:0f1e2d3c4b5a69780f1e2d3c4b5a6978",
	} {
		if LooksLikeKey(text) {
			t.Errorf("%s: taken for a key", name)
		}
	}
}

// A key in a chat or a prompt is answered with the way to the settings at
// its provider, read from its shape.
func TestKeyInNamesItsProvider(t *testing.T) {
	for text, want := range map[string]string{
		"sk-proj-" + strings.Repeat("aB3xY9", 12):                                               "openai",
		"sk-" + strings.Repeat("Zq81nT3v", 6):                                                   "openai",
		"sk-svcacct-" + strings.Repeat("Ab1_", 10):                                              "openai",
		"/img sk-or-v1-" + strings.Repeat("0123456789abcdef", 4):                                "openrouter",
		"key:AIza" + strings.Repeat("Xy7_-Qw", 5):                                               "gemini",
		"XAI_API_KEY=xai-" + strings.Repeat("Kq7vT2mW", 10):                                     "xai",
		"DASHSCOPE_API_KEY=sk-sp-" + strings.Repeat("a1B2c3", 6):                                "alibaba",
		"ELEVENLABS_API_KEY=sk_" + strings.Repeat("0a1b2c3d4e5f", 4):                            "elevenlabs",
		"FAL_KEY=3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40:" + strings.Repeat("0f1e2d3c4b5a6978", 2): "fal",
		"FAL_KEY=fal_sk_" + strings.Repeat("a1b2c3d4", 3) + ":" + strings.Repeat("9e8d7c6b", 4): "fal",
		// A word without a digit after the colon is passed by for the next.
		"3f2a9c1e-7b4d-4e8a-9c2f-5d1e8b7a6c40:" + strings.Repeat("deadbeef", 4) + " sk-or-v1-" + strings.Repeat("0123456789abcdef", 4): "openrouter",
		"sk-ant-api03-" + strings.Repeat("Ab1_", 10): "",
		// The first key found names it.
		"use sk-learn-pipeline-example, then AIza" + strings.Repeat("Xy7_-Qw", 5): "gemini",
	} {
		if got, ok := KeyIn("a fox", text); !ok || got != want {
			t.Errorf("%q: %q, %v; want %q", text, got, ok, want)
		}
	}
	if p, ok := KeyIn("a red fox", ""); ok || p != "" {
		t.Errorf("prose: %q, %v", p, ok)
	}
}
