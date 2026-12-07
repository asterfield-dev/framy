// SPDX-License-Identifier: Apache-2.0

// Package catalog embeds the hand-written part of the model catalog: the
// offers of the direct providers in openai.yaml, gemini.yaml, xai.yaml,
// alibaba.yaml, elevenlabs.yaml and fal.yaml, the vocabulary of fields in
// fields.yaml, and overlay.yaml with what no API says. internal/catalog
// reads them.
package catalog

import "embed"

//go:embed *.yaml
var FS embed.FS
