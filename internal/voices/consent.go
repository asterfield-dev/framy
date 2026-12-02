// SPDX-License-Identifier: Apache-2.0

// Package voices keeps the voices people make or bring for voice runs
// (docs/design.md, Voice): a voice made at AI Studio from a clip of the
// person and a recording of Google's consent phrase, on their own Gemini
// key, and a custom voice of SpaceXSI made in its console, whose id they
// paste. framy keeps the provider's id of each, its name and its day, and the
// person's word that the voice is theirs or that they may use it.
//
// A voice cloned from a clip sent with the run (OpenRouter's
// input_references) is not kept: the clip is one of the run's files, and the
// job keeps the person's word (internal/jobs, job_voice).
package voices

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// ConsentVersion names the wording a person confirms before a voice that is
// not a model's own is used or kept: the voice is theirs, or they have the
// permission of the person whose voice it is. The site shows the wording in
// the person's language (web.voice.consent in internal/i18n), the agent API
// in English (ConsentText). A request carries the version it showed, and the
// job or the voice keeps it, so what a person agreed to can be read later.
// A new wording is a new version: TestConsentVersionFollowsTheWording holds
// the two together.
const ConsentVersion = "voice-consent-2026-12-02"

// ConsentText is the wording of ConsentVersion in English.
const ConsentText = "This voice is mine, or I have the permission of the person whose voice it is to use it here."

// Confirmed reports whether a request's word is the one framy asks for now:
// a page or an agent that showed an older wording is asked again.
func Confirmed(version string) bool {
	return strings.TrimSpace(version) == ConsentVersion
}

// textSum is the SHA-256 of the English wording, in hex.
func textSum() string {
	sum := sha256.Sum256([]byte(ConsentText))
	return hex.EncodeToString(sum[:])
}
