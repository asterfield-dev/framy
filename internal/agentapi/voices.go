// SPDX-License-Identifier: Apache-2.0
package agentapi

// The routes of the voice samples (docs/design.md, Voice, Samples). They are
// the site's, read no person and are outside PathPrefix, so a client sends no
// token to them (docs/agents.md, What a token reaches).
const (
	// PathVoiceSamples answers VoiceSamples for ?model=<id>.
	PathVoiceSamples = "/api/voice-samples"
	// PathVoiceSampleAudio answers 302 to a short-lived link of the sample
	// of ?model=<id>&voice=<id>, or 404 not_found.
	PathVoiceSampleAudio = "/api/voice-samples/audio"
)

// VoiceSamples is the answer of GET /api/voice-samples: the voices of a model
// framy keeps a recording of.
type VoiceSamples struct {
	Model   string        `json:"model"`
	Samples []VoiceSample `json:"samples"`
	// Voices are what framy knows of the model's voices, with a recording or
	// without. Absent from a server older than 13 December 2026.
	Voices []KnownVoice `json:"voices"`
}

// KnownVoice is a voice in its maker's words, put in framy's.
type KnownVoice struct {
	Voice       string `json:"voice"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Language    string `json:"language,omitempty"`
	VoiceFacts
}

// VoiceFacts are what a voice is like, where its maker says it: nothing here
// is a guess of framy's.
type VoiceFacts struct {
	Gender string   `json:"gender,omitempty"` // female, male or neutral
	Age    string   `json:"age,omitempty"`    // young, adult or old
	Tones  []string `json:"tones,omitempty"`  // calm, warm, deep, ...
	Uses   []string `json:"uses,omitempty"`   // narration, teaching, conversation, social, ads, character, news, support
}

// VoiceSample is one recording. Name, Description and Language are absent
// where the server says none.
type VoiceSample struct {
	Voice       string `json:"voice"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Origin      string `json:"origin"` // synced or synthesized
	URL         string `json:"url"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	// Group is official for a voice of the maker's own and community for
	// one a person uploaded to the maker's library (Fish's).
	Group string `json:"group,omitempty"`
	// Language is the language the voice speaks, where its id says so.
	Language string `json:"language,omitempty"`
}

// ModelVoices is the data of framy voices <model>.
type ModelVoices struct {
	Model   string `json:"model"`
	ShortID string `json:"short_id,omitempty"`
	// Voices are the values of the model's voice field, in its order, then
	// any voice that has a sample and is not among them (a model that takes a
	// voice's id as text has only those).
	Voices []ModelVoice `json:"voices"`
	// AnyID says the model also takes a voice's id that is not listed here.
	AnyID bool `json:"any_id,omitempty"`
	// Speaking is what the model's card says of its languages and of the
	// text one run takes.
	Speaking *CardSpeaking `json:"speaking,omitempty"`
	// SamplesError says why the samples could not be read; the voices are
	// then those of the card alone.
	SamplesError string `json:"samples_error,omitempty"`
}

// ModelVoice is one voice of a model. Name, Description, Language and Group
// are absent where the server says none.
type ModelVoice struct {
	Voice       string `json:"voice"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Language    string `json:"language,omitempty"`
	Group       string `json:"group,omitempty"`
	VoiceFacts
	// Sample says framy has a recording: framy voices <model> --sample
	// <voice> fetches it.
	Sample bool `json:"sample"`
}

// SampleResult is the data of framy voices <model> --sample <voice>.
type SampleResult struct {
	Model string `json:"model"`
	Voice string `json:"voice"`
	// Path is the file the sample was written to.
	Path        string `json:"path"`
	ContentType string `json:"content_type"`
	Bytes       int64  `json:"bytes"`
}
