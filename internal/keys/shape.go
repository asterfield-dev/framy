// SPDX-License-Identifier: Apache-2.0
package keys

import (
	"regexp"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// keyLike finds a token shaped like a provider key: OpenAI's sk-proj-…,
// OpenRouter's sk-or-v1-…, Alibaba's sk-sp-…, ElevenLabs' sk_…, any other
// sk-…, Gemini's AIza… and SpaceXSI's xai-…. A key does not start in the
// middle of a word, so "task-…" is not one. SpaceXSI's key is xai- and about
// 80 letters and digits, with no dash or underscore, so a model id such as
// xai-grok-imagine-video-1.5 or a tag such as xai-2026-12-02-release-notes,
// which break at the first dash, are not taken for one. fal.ai's key is an id
// and a secret of hex digits joined by a colon: a UUID before it in the
// classic form, fal_… in the newer one.
var keyLike = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(sk-[A-Za-z0-9_-]{16,}|sk_[0-9a-fA-F]{32,}|AIza[A-Za-z0-9_-]{30,}|xai-[A-Za-z0-9]{40,}|` + falKey + `)`)

// falKey is fal.ai's key: fal_<id>:<secret>, or <UUID>:<secret>. A UUID
// alone, or one with a short or non-hex part after a colon, is not one.
const falKey = `fal_[A-Za-z0-9_-]{16,}:[0-9a-fA-F]{24,}|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}:[0-9a-fA-F]{32,}`

// falLike tells fal.ai's key from the others among keyLike's matches.
var falLike = regexp.MustCompile(`^(?:` + falKey + `)$`)

// LooksLikeKey reports whether any of the texts holds something shaped like a
// provider key. The bot deletes such a message at once. A real key is random,
// so a long run of lowercase words and dashes, such as "sk-learn-pipeline-
// example", is not taken for one: the part after the prefix needs a digit or
// a capital.
func LooksLikeKey(texts ...string) bool {
	_, ok := KeyIn(texts...)
	return ok
}

// KeyIn finds the first thing in texts shaped like a provider key, as
// LooksLikeKey does, and names the provider whose settings it belongs in:
// OpenRouter for sk-or-…, Alibaba Token Plan for sk-sp-…, ElevenLabs for
// sk_…, Gemini for AIza…, SpaceXSI for xai-…, fal.ai for fal_…:… and
// <UUID>:…, OpenAI for any other sk-…. A
// key of a provider framy takes no key of, Anthropic's sk-ant-…, has none,
// and the settings open at the top.
func KeyIn(texts ...string) (provider string, ok bool) {
	for _, text := range texts {
		for _, m := range keyLike.FindAllStringSubmatch(text, -1) {
			if falLike.MatchString(m[1]) {
				// A random secret of 24 hex digits or more holds a digit
				// all but always; "deadbeef…" words do not.
				_, secret, _ := strings.Cut(m[1], ":")
				if !strings.ContainsAny(secret, "0123456789") {
					continue
				}
				return catalog.Fal, true
			}
			if body, el := strings.CutPrefix(m[1], "sk_"); el {
				if strings.IndexFunc(body, func(r rune) bool { return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' }) < 0 {
					continue
				}
				return catalog.ElevenLabs, true
			}
			body, sk := strings.CutPrefix(m[1], "sk-")
			xai := false
			if !sk {
				body, xai = strings.CutPrefix(m[1], "xai-")
			}
			if !sk && !xai {
				body = strings.TrimPrefix(m[1], "AIza")
			}
			if strings.IndexFunc(body, func(r rune) bool { return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' }) < 0 {
				continue
			}
			switch {
			case xai:
				return catalog.XAI, true
			case !sk:
				return catalog.Gemini, true
			case strings.HasPrefix(body, "or-"):
				return catalog.OpenRouter, true
			case strings.HasPrefix(body, "sp-"):
				return catalog.Alibaba, true
			case strings.HasPrefix(body, "ant-"):
				return "", true
			}
			return catalog.OpenAI, true
		}
	}
	return "", false
}
