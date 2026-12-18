// SPDX-License-Identifier: Apache-2.0

// Package agentapi is the wire contract between framy's agent API and the
// framy CLI (docs/agents.md). The server and the CLI both build on these
// types, so a change here is a change to docs/agents.md in the same work,
// and a released CLI reads what an older or newer server of the same API
// version writes: fields are added, never renamed or retyped, and a client
// ignores a field it does not know. Amounts and counts that mean something
// at zero carry no omitempty.
//
// The package holds types, names and the table of exit codes only. It
// imports nothing of the server, so the CLI can import it without the
// server's dependencies.
package agentapi

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"time"
)

// Version is the agent API's version, the v1 of PathPrefix. A change that
// an existing CLI would misread is a new version, served beside the old one
// for as long as Meta.MinCLI allows CLIs that speak it.
const Version = 1

// PathPrefix is where the agent API's routes live.
const PathPrefix = "/api/agent/v1/"

// CLIRoutes is everything a cli session's token may reach, as patterns of
// net/http.ServeMux; a pattern ending in "/" covers what is under it. Any
// other route answers a cli token 403 ErrNotForAgents. The account, keys,
// sharing, signing out everywhere, the sessions and approving a device stay
// with the site's and the Mini App's sessions, so a token read out of an
// agent's files cannot reach them (docs/agents.md, What a token reaches).
var CLIRoutes = []string{
	PathPrefix,
	"POST /api/uploads",
	"POST /api/videos/uploads",
	"POST /api/videos",
	"GET /api/videos/{task}",
	"POST /api/files/{id}/last-frame",
	"POST /auth/logout",
}

// TokenPrefix starts every cli token. A bearer is a cli session when it
// starts with it and is TokenLen long: a site or Mini App token is 43
// characters of base64url, and about one in 262,144 of them starts with
// "fy_" too.
const (
	TokenPrefix = "fy_"
	TokenLen    = len(TokenPrefix) + 43
)

// UserCodeAlphabet is the letters of a device's user code: consonants only,
// so a code spells no word and has no look-alikes (RFC 8628, 6.1). A code
// is 8 of them, shown as two groups of four: "KXWP-RTMB".
const UserCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

// MaxLabel is the most characters of a device's label, and of its client,
// that are kept, after control and format characters and line and
// paragraph separators (Unicode Cc, Cf, Zl, Zp) are removed.
const MaxLabel = 64

// Fields of the vocabulary (docs/agents.md, Fields). One name means one
// thing on every model; catalog/fields.yaml says what, and the server maps
// each to an offer's own parameters.
const (
	FieldAspect      = "aspect"
	FieldRes         = "res"
	FieldDuration    = "duration"
	FieldEffort      = "effort"
	FieldPlanning    = "planning"
	FieldInputDetail = "input_detail"
	FieldCount       = "count"
	FieldFormat      = "format"
	FieldCompression = "compression"
	FieldBackground  = "background"
	FieldGIFFrames   = "gif_frames"
	FieldGIFFrameMS  = "gif_frame_ms"
	FieldSound       = "sound"
	FieldSeed        = "seed"
	FieldAvoid       = "avoid"
	FieldSearch      = "search"
	FieldImageSearch = "image_search"
	FieldUpscale     = "upscale"
	FieldCreativity  = "creativity"
	FieldFast        = "fast"
	// Fields of a voice run. The text it reads is the run's prompt.
	FieldVoice         = "voice"
	FieldSecondVoice   = "second_voice"
	FieldLanguage      = "language"
	FieldSpeed         = "speed"
	FieldDirection     = "direction"
	FieldStability     = "stability"
	FieldSimilarity    = "similarity"
	FieldStyle         = "style"
	FieldSpeakerBoost  = "speaker_boost"
	FieldTextNorm      = "text_norm"
	FieldAudioFilter   = "audio_filter"
	FieldAudioSpace    = "audio_space"
	FieldAudioBG       = "audio_bg"
	FieldAudioDistance = "audio_distance"
	FieldAudioReverb   = "audio_reverb"
	FieldAudioPan      = "audio_pan"
	FieldRemoveNoise   = "remove_noise"
	// Voice Changer v2's controls.
	FieldVoiceMode       = "voice_mode"
	FieldAccent          = "accent"
	FieldAccentStrength  = "accent_strength"
	FieldMelodyStrength  = "melody_strength"
	FieldCadenceStrength = "cadence_strength"
	FieldSourceLanguage  = "source_language"
	FieldCloneStrength   = "clone_strength"
	FieldKeyterms        = "keyterms"
	FieldVisualGuidance  = "visual_guidance"
	FieldAudioGuidance   = "audio_guidance"
	// Fields of the models fal.ai carries.
	FieldHDR              = "hdr"
	FieldFPS              = "fps"
	FieldCameraMotion     = "camera_motion"
	FieldEnableThinking   = "enable_thinking"
	FieldAutoFix          = "auto_fix"
	FieldCodec            = "codec"
	FieldBitrateMode      = "bitrate_mode"
	FieldKeepAudio        = "keep_audio"
	FieldEditPrecision    = "edit_precision"
	FieldEffectStrength   = "effect_strength"
	FieldSystemPrompt     = "system_prompt"
	FieldArtStyle         = "art_style"
	FieldMultiClip        = "multi_clip"
	FieldExtendOutput     = "extend_output"
	FieldSteps            = "steps"
	FieldImageCreativity  = "image_creativity"
	FieldShapeStacking    = "shape_stacking"
	FieldPreserveAlpha    = "preserve_alpha"
	FieldInputSharpness   = "input_sharpness"
	FieldMaxLayers        = "max_layers"
	FieldMapKind          = "map_kind"
	FieldKeepOutfit       = "keep_outfit"
	FieldEnhanceModel     = "enhance_model"
	FieldFaceEnhancement  = "face_enhancement"
	FieldSubjectDetection = "subject_detection"
	FieldPitch            = "pitch"
	FieldVolume           = "volume"
	FieldExpressiveness   = "expressiveness"
)

// Roles of the inputs of a run, each a flag of the CLI that takes a file.
// Going on from a video is not a role: RunRequest.Continue names a run.
const (
	RoleRef    = "ref"
	RoleStart  = "start"
	RoleEnd    = "end"
	RoleSource = "source"
)

// Auto is the value of aspect, effort, duration and background that leaves
// the choice to the model or the input.
const Auto = "auto"

// EffortLadder is the order of effort; a model takes a part of it, and some
// take Auto as well.
var EffortLadder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// MaxSeed is the largest seed; seeds are 0 to MaxSeed.
const MaxSeed = 2147483647

// The most results one run may ask for, as the site's frames allow.
const (
	MaxCountImages = 6
	MaxCountVideos = 4
)

// MaxRunIDs is the most runs one GET runs?ids= or GET events?ids= takes;
// more is bad_request.
const MaxRunIDs = 50

// Payers of a run (docs/agents.md, Paying).
const (
	PayAuto = "auto"
	// PayFreeGone named the free allowance framy had until 10 December
	// 2026. framy pays for no run any more: a request that names it is
	// refused with free_gone.
	PayFreeGone   = "free"
	PayOpenRouter = "openrouter"
	PayOpenAI     = "openai"
	PayGemini     = "gemini"
	// PayXAI is SpaceXSI (formerly xAI). Its API still lives at api.x.ai, so
	// the contract, the catalog and the logs call it xai; people see
	// "SpaceXSI" (catalog.ProviderName).
	PayXAI = "xai"
	// PayAlibaba is Alibaba Cloud Model Studio's Token Plan.
	PayAlibaba = "alibaba"
	// PayElevenLabs is ElevenLabs (TTS, voice tools, and Pro+ Flows image
	// and video).
	PayElevenLabs = "elevenlabs"
	// PayFal is fal.ai, which runs other makers' models.
	PayFal = "fal"
)

// Kinds of a run and of a model.
const (
	KindImage = "image"
	KindVideo = "video"
	// KindSpeech is a voice read from a text. It takes no files.
	KindSpeech = "speech"
)

// Kinds of an estimate, as the site's quote has them.
const (
	EstimateExact   = "exact"
	EstimateAbout   = "about"
	EstimateUpTo    = "up_to"
	EstimateFrom    = "from"
	EstimateUnknown = "unknown"
)

// Where a resolved field's value came from, and where a card's default
// comes from.
const (
	SetByYou     = "you"
	SetByDefault = "default"
	// SetByInput: from the files, as aspect from the start frame or Veo's
	// 8 s from a reference.
	SetByInput = "input"
	// SetByDerived: framy chose it to go with another field the agent set,
	// as aspect 16:9 for --res 4K, which does not come at the default 1:1.
	// Only a resolved field has it, never a card's default.
	SetByDerived  = "derived"
	SetByProvider = "provider" // not sent: the provider decides
)

// Error codes of the agent API, of device sign-in and of the CLI, beside the
// codes the site's API answers (internal/api, internal/auth) and the job
// error classes (internal/jobs). Every code the agent API, the device flow
// or the CLI answers is declared here, so ExitCode maps it and a test sees
// it. The four device codes follow RFC 8628.
const (
	ErrUnsupportedField = "unsupported_field"      // the model has no such field; Field, SupportedBy
	ErrBadValue         = "bad_value"              // the model does not take the value; Field, Allowed or Min and Max
	ErrUnknownModel     = "unknown_model"          // no shown model has this id or short id
	ErrNoPayer          = "no_payer"               // no source the person has can pay for this run; Sources
	ErrOverCap          = "over_cap"               // the CLI: the run could cost more than its --max-usd; Plan
	ErrPayerChanged     = "payer_changed"          // the run would now be paid by another source, offer or key; Plan
	ErrNotForAgents     = "not_for_agents"         // a cli token on a route outside CLIRoutes
	ErrCLITooOld        = "cli_too_old"            // Meta.MinCLI is newer than the client
	ErrInspectFirst     = "inspect_first"          // CLI only: the model's current card was not shown on this machine; Card
	ErrRateLimited      = "rate_limited"           // CLI only: a plain-text 429 of the limiter, after Retry-After
	ErrNetwork          = "network"                // CLI only: no answer, a reset, or a timeout of the connection
	ErrUsage            = "usage"                  // CLI only: a flag or an argument is wrong
	ErrWaitTimeout      = "wait_timeout"           // CLI only: the wait ended and runs go on; CLIError.Runs
	ErrCancelled        = "cancelled"              // a job was cancelled, by the person or the agent
	ErrExpired          = "expired"                // a job ended because the provider did not finish in time
	ErrNoResults        = "no_results"             // a run ended without a file: Run.Error, and POST sheets of it
	ErrKeyReused        = "idempotency_key_reused" // POST runs: the Idempotency-Key started a run of another request

	// The CLI's own, for what it meets before the server or without an
	// answer of framy's.
	ErrServerTooOld      = "server_too_old"     // CLI only: a 404 or 405 that is not framy's JSON; the server predates the route
	ErrBadResponse       = "bad_response"       // CLI only: a 2xx the CLI cannot read
	ErrHTTP              = "http_error"         // CLI only: a status that carries no code of framy's and no rule of its own
	ErrCredentialsUnsafe = "credentials_unsafe" // CLI only: the token file is readable by others; the person makes it 0600
	ErrConfigUnreadable  = "config_unreadable"  // CLI only: config.json or the folder of the CLI's files cannot be read
	ErrLocal             = "local_error"        // CLI only: the CLI failed on this machine, as a file it could not write

	// The server's CLI (CLIRelease). The site answers it on
	// CLILatestPath when the image carries no builds of the CLI, as a
	// laptop's go run does not.
	ErrNoCLIBuild       = "no_cli_build"      // the server carries no build of the CLI, or none for this system
	ErrDevBuild         = "dev_build"         // CLI only: framy update on a development build, or from a server that runs one
	ErrChecksumMismatch = "checksum_mismatch" // CLI only: a download differs from the server's checksum or the GitHub Release's, or the Release has none for it

	ErrAuthorizationPending = "authorization_pending"
	ErrSlowDown             = "slow_down"
	ErrAccessDenied         = "access_denied"
	ErrExpiredToken         = "expired_token"
)

// Codes of the site's API, of its sign-in and of the job classes that the
// CLI names itself: it gives the first four to an answer that is not
// framy's JSON or to a stopped command, and its hints are keyed on the
// rest. Every code the CLI writes is a constant of this package; a test in
// internal/cli refuses a literal.
const (
	ErrSignIn             = "sign_in"             // nobody signed in, or a token the server or the CLI refuses
	ErrBadRequest         = "bad_request"         // a request the server cannot read as it is; Field. The CLI gives it to a local file of a type the server refuses
	ErrInterrupted        = "interrupted"         // the command was stopped (the job class of a stopped job)
	ErrUnavailable        = "unavailable"         // framy or a provider is down; a 5xx in front of framy
	ErrTooLarge           = "too_large"           // a body over the limit; a 413 in front of framy
	ErrInitDataExpired    = "init_data_expired"   // the Mini App's sign-in is too old
	ErrInitDataInvalid    = "init_data_invalid"   // the Mini App's sign-in does not check out
	ErrFreeGone           = "free_gone"           // pay free: framy has no free allowance since 10 December 2026; every run goes on the person's key
	ErrNoConnection       = "no_connection"       // no key of that provider is connected
	ErrConnectionInvalid  = "connection_invalid"  // the connected key is marked invalid
	ErrKeyUnreadable      = "key_unreadable"      // the key cannot be decrypted
	ErrKeyRejected        = "key_rejected"        // the provider refused the key
	ErrKeyForbidden       = "key_forbidden"       // the key may not use the model
	ErrPaidPlanRequired   = "paid_plan_required"  // the key's plan does not open the model
	ErrKeyRegion          = "key_region"          // the provider refuses the key's region
	ErrUnknownOffer       = "unknown_offer"       // no offer of the model has that provider
	ErrUnknownSetting     = "unknown_setting"     // the offer has no such setting
	ErrPriceChanged       = "price_changed"       // the run would now cost more than shown; Plan
	ErrNotFound           = "not_found"           // no run or file of the person's has the id
	ErrJobRunning         = "job_running"         // cancel: the run's jobs that are left are running
	ErrTooManyStreams     = "too_many_streams"    // the person holds every event stream they may; Retry-After
	ErrShuttingDown       = "shutting_down"       // framy is restarting; Retry-After
	ErrBusy               = "busy"                // framy works on as many clips as it can, or a sheet is still drawn; Retry-After
	ErrJobActive          = "job_active"          // POST sheets: the run has a job still going
	ErrStorageUnavailable = "storage_unavailable" // the bucket refused or failed a file; the CLI gives it to a failed download or PUT
	ErrWrongInputs        = "wrong_inputs"        // the inputs do not fit the model; Field names the role
	ErrFreeDaily          = "free_daily"          // a job of a free voice: the day's free requests on the OpenRouter key are spent; Instead
)

// Keys of CLIError.Extra for the CLI's own codes (docs/agents.md, Output).
const (
	// authorization_pending of framy login: the code for the person, and
	// Resumed, which says the code is one an earlier framy login gave
	// (false: give the person the link; true: they have it, run framy
	// login again).
	ExtraUserCode                = "user_code"
	ExtraVerificationURI         = "verification_uri"
	ExtraVerificationURIComplete = "verification_uri_complete"
	ExtraExpiresAt               = "expires_at"
	ExtraBrowser                 = "browser" // the CLI opened the link in a browser on this machine
	ExtraResumed                 = "resumed"
	// ExtraRetryAfter is the seconds of a Retry-After the CLI did not wait
	// out, because it did not fit the command's time.
	ExtraRetryAfter = "retry_after"
	// ExtraChecks is framy doctor's every check, []Check.
	ExtraChecks = "checks"
	// ExtraRemoved is the token file logout deleted the token from, when
	// the server could not end the session.
	ExtraRemoved = "removed"
	// ExtraPath is the file of credentials_unsafe.
	ExtraPath = "path"
	// cli_too_old: this CLI's version, the oldest the server serves
	// (meta.min_cli: what to update to at least) and the server's version.
	ExtraCLI    = "cli"
	ExtraMinCLI = "min_cli"
	ExtraServer = "server"
	// ExtraKeys is the settings framy config takes, with the usage error
	// for a setting it does not know.
	ExtraKeys = "keys"
	// ExtraUpdate is the Update of a framy update that replaced the binary
	// and then failed at framy skill install.
	ExtraUpdate = "update"
	// ExtraLatest is the version the server runs, of dev_build when the
	// server's is a development build.
	ExtraLatest = "latest"
	// ExtraSource is what a checksum_mismatch of framy update compared the
	// download with: ChecksumServer or ChecksumGitHub.
	ExtraSource = "source"

	// ExtraLine is the line of the file of --prompts an error is about.
	ExtraLine = "line"
)

// What extra.source of checksum_mismatch says.
const (
	// ChecksumServer: the download is not what the server's latest.json
	// says, a download that went wrong on the way.
	ChecksumServer = "server"
	// ChecksumGitHub: the server's build is not the GitHub Release's, or
	// the Release has no checksum for it.
	ChecksumGitHub = "github"
)

// Check is one check of framy doctor: in its data, and in extra.checks
// when one failed. A failed check has the code its failure would have, and
// doctor exits with the first one's.
type Check struct {
	Name   string `json:"name"`
	Result string `json:"result"` // CheckOK, CheckWarn, CheckFail, CheckSkip
	Detail string `json:"detail"`
	Code   string `json:"code,omitempty"`
	Hint   string `json:"hint,omitempty"`
}

// Results of a Check.
const (
	CheckOK   = "ok"
	CheckWarn = "warn"
	CheckFail = "fail"
	CheckSkip = "skip"
)

// IdempotencyKeyLife is how long the CLI keeps the Idempotency-Key of a
// request that starts something when its outcome is unknown: no answer, a
// reset, a timeout, an interrupted command, a 5xx, or a 2xx whose body
// could not be read. Any read 2xx or 4xx forgets it. The key is kept by the
// request's content, so the same command run again within it, after exit 6
// say, sends the same key, and the server answers with the run the first
// one started instead of starting another.
const IdempotencyKeyLife = 10 * time.Minute

// Exit codes of the CLI (docs/agents.md, Output).
const (
	ExitOK          = 0 // done
	ExitFailed      = 1 // framy or the provider failed; trying again may cost money
	ExitUsage       = 2 // the command was wrong: a flag, an argument, an id that does not exist
	ExitPerson      = 3 // the person must act: sign in, update the CLI, or use the site
	ExitMoney       = 4 // paying: no slot, no connection, a key that cannot pay, the price or payer changed
	ExitRefused     = 5 // refused: a field, a value, an input, moderation, the provider's refusal
	ExitUnavailable = 6 // framy or the provider is busy or down; try again later
	ExitWaitTimeout = 7 // the wait ended and runs go on; wait again
	ExitInspect     = 8 // inspect_first: read the card that came with it, then run again
)

// exitCodes maps every code an agent can meet to its exit code. A test
// fails when the site's API, the job classes or this package gain a code
// that is not here.
var exitCodes = map[string]int{
	// The agent API, the CLI and device sign-in.
	ErrUnsupportedField:     ExitRefused,
	ErrBadValue:             ExitRefused,
	ErrUnknownModel:         ExitUsage,
	ErrNoPayer:              ExitMoney,
	ErrPayerChanged:         ExitMoney,
	ErrNotForAgents:         ExitPerson,
	ErrCLITooOld:            ExitPerson,
	ErrInspectFirst:         ExitInspect,
	ErrRateLimited:          ExitUnavailable,
	ErrNetwork:              ExitUnavailable,
	ErrUsage:                ExitUsage,
	ErrWaitTimeout:          ExitWaitTimeout,
	ErrServerTooOld:         ExitFailed,
	ErrBadResponse:          ExitFailed,
	ErrHTTP:                 ExitFailed,
	ErrCredentialsUnsafe:    ExitPerson,
	ErrConfigUnreadable:     ExitPerson,
	ErrLocal:                ExitFailed,
	ErrNoCLIBuild:           ExitFailed,
	ErrDevBuild:             ExitPerson,
	ErrChecksumMismatch:     ExitFailed,
	ErrCancelled:            ExitFailed,
	ErrExpired:              ExitFailed,
	ErrNoResults:            ExitRefused,
	ErrKeyReused:            ExitUsage,
	ErrAuthorizationPending: ExitPerson,
	ErrSlowDown:             ExitUnavailable,
	ErrAccessDenied:         ExitPerson,
	ErrExpiredToken:         ExitPerson,

	// The site's API (internal/api).
	"bad_cut":              ExitRefused,
	"bad_key":              ExitRefused,
	ErrBadRequest:          ExitUsage,
	ErrBusy:                ExitUnavailable,
	"cannot_continue":      ExitRefused,
	"check_unavailable":    ExitUnavailable,
	ErrConnectionInvalid:   ExitMoney,
	"frame_too_large":      ExitRefused,
	ErrFreeGone:            ExitMoney,
	"internal":             ExitFailed,
	ErrJobActive:           ExitRefused,
	"job_draft":            ExitRefused,
	ErrJobRunning:          ExitRefused,
	"jobs_active":          ExitRefused,
	ErrKeyForbidden:        ExitMoney,
	"key_in_prompt":        ExitRefused,
	"key_in_use":           ExitRefused,
	ErrKeyRegion:           ExitMoney,
	ErrKeyRejected:         ExitMoney,
	ErrKeyUnreadable:       ExitMoney,
	"keys_off":             ExitMoney,
	ErrNoConnection:        ExitMoney,
	"no_upload":            ExitRefused,
	"not_a_video":          ExitRefused,
	ErrNotFound:            ExitUsage,
	"not_shareable":        ExitRefused,
	ErrPaidPlanRequired:    ExitMoney,
	"picture_too_large":    ExitRefused,
	ErrPriceChanged:        ExitMoney,
	ErrOverCap:             ExitMoney,
	ErrShuttingDown:        ExitUnavailable,
	ErrSignIn:              ExitPerson,
	ErrStorageUnavailable:  ExitUnavailable,
	"telegram_unavailable": ExitUnavailable,
	ErrTooLarge:            ExitRefused,
	ErrTooManyStreams:      ExitUnavailable,
	ErrUnavailable:         ExitUnavailable,
	"unknown_input":        ExitUsage,
	ErrUnknownOffer:        ExitUsage,
	"unknown_provider":     ExitUsage,
	ErrUnknownSetting:      ExitRefused,
	"unreadable":           ExitRefused,
	"unsupported_type":     ExitRefused,
	"video_too_long":       ExitRefused,
	ErrWrongInputs:         ExitRefused,
	ErrVoiceConsent:        ExitPerson,
	"voice_in_use":         ExitRefused,
	"voice_limit":          ExitRefused,
	"voice_not_found":      ExitUsage,
	"voice_paid_tier":      ExitMoney,
	"voice_refused":        ExitRefused,
	"voice_unknown":        ExitUsage,

	// Sign-in (internal/auth).
	ErrInitDataExpired: ExitPerson,
	ErrInitDataInvalid: ExitPerson,

	// Why a job failed (internal/jobs, Class): Run.Error.Code.
	"money":           ExitMoney,
	"moderation":      ExitRefused,
	"refused":         ExitRefused,
	"faces":           ExitRefused,
	"region":          ExitRefused,
	"sound":           ExitRefused,
	"invalid_request": ExitRefused,
	"key":             ExitMoney,
	"timeout":         ExitFailed,
	ErrInterrupted:    ExitFailed,
	"storage":         ExitFailed,
	"no_adapter":      ExitRefused,
	"provider":        ExitFailed,
	"draft_expired":   ExitFailed,
	ErrFreeDaily:      ExitMoney,
	// rate_limited, unavailable and internal are above.
}

// Known says code is one the CLI maps to an exit code, as a test of the
// skill needs to tell a code from any other word.
func Known(code string) bool {
	_, ok := exitCodes[code]
	return ok
}

// ExitCode is the CLI's exit code for an error code; ExitFailed for a code
// it does not know, which a test keeps from happening.
func ExitCode(code string) int {
	if c, ok := exitCodes[code]; ok {
		return c
	}
	return ExitFailed
}

// Error is the body of every refusal of the server: a status, {"error":
// code, "message": …} and the fields the code names. The site's API adds
// keys of its own (setting, limit, until, provider, max_bytes and more);
// Extra keeps every key Error does not name, so nothing is lost on the way
// to the agent.
type Error struct {
	Code    string `json:"error"`
	Message string `json:"message,omitempty"`
	// Field with bad_value and unsupported_field. Allowed lists the values
	// a bad_value takes, or Min and Max its range. SupportedBy lists model
	// ids that have an unsupported_field.
	Field       string   `json:"field,omitempty"`
	Allowed     []any    `json:"allowed,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	SupportedBy []string `json:"supported_by,omitempty"`
	// Sources with no_payer: the sources that could pay if connected, or
	// if the key there were replaced.
	Sources []string `json:"sources,omitempty"`
	// Keys with no_payer: the person's keys that could pay
	// the run as asked but cannot now, each with its status (invalid: the
	// provider refused the key), so the agent can say which to replace.
	Keys []KeyState `json:"keys,omitempty"`
	// Plan comes with price_changed and payer_changed: the plan as it is
	// now, which the CLI shows and does not run.
	Plan *Plan `json:"plan,omitempty"`
	// Interval comes with slow_down: the new polling interval in seconds.
	Interval int `json:"interval,omitempty"`
	// Instead comes with free_daily: the paid model of the same voices and
	// settings, and the price of the same run on it.
	Instead *Instead `json:"instead,omitempty"`
	// Extra holds the keys of the body that Error does not name.
	Extra map[string]json.RawMessage `json:"-"`
}

// Instead is the model to run a job on in place of one that cannot run
// now: the paid twin of a free voice whose day's free requests are spent.
// Estimate is an estimate of the same text and fields on it, on the same
// key.
type Instead struct {
	Model    string    `json:"model"`
	Estimate *Estimate `json:"estimate,omitempty"`
}

// KeyState is a key of the person's that a run passed over.
type KeyState struct {
	Source string `json:"source"`
	Last4  string `json:"last4"`
	Status string `json:"status"`
}

type errorFields Error

// errorKeys are the JSON names of Error's own fields.
var errorKeys = jsonNames(reflect.TypeFor[errorFields]())

// UnmarshalJSON reads the fields Error names, each by its exact key, and
// keeps the rest in Extra: a key it does not name, a key in another case,
// and a named key whose value has another type, so one odd key never costs
// the code and the message. A body that is not a JSON object is an error;
// the CLI then names the failure by the response's status.
func (e *Error) UnmarshalJSON(b []byte) error {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	good := map[string]json.RawMessage{}
	extra := map[string]json.RawMessage{}
	for k, v := range all {
		if !errorKeys[k] {
			extra[k] = v
			continue
		}
		var probe errorFields
		one, err := json.Marshal(map[string]json.RawMessage{k: v})
		if err == nil {
			err = json.Unmarshal(one, &probe)
		}
		if err != nil {
			extra[k] = v
			continue
		}
		good[k] = v
	}
	var known errorFields
	if len(good) > 0 {
		one, err := json.Marshal(good)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(one, &known); err != nil {
			return err
		}
	}
	known.Extra = nil
	if len(extra) > 0 {
		known.Extra = extra
	}
	*e = Error(known)
	return nil
}

// MarshalJSON writes Error's fields and every key of Extra that is not one
// of their names in any case.
func (e Error) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(errorFields(e))
	if err != nil || len(e.Extra) == 0 {
		return b, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	for k, v := range e.Extra {
		if !isErrorKey(k) {
			all[k] = v
		}
	}
	return json.Marshal(all)
}

func isErrorKey(k string) bool {
	for name := range errorKeys {
		if strings.EqualFold(name, k) {
			return true
		}
	}
	return false
}

// ForCLI is the error as the CLI prints it, with the next command to run.
func (e Error) ForCLI(hint string) CLIError {
	return CLIError{
		Code: e.Code, Message: e.Message, Hint: hint,
		Field: e.Field, Allowed: e.Allowed, Min: e.Min, Max: e.Max,
		SupportedBy: e.SupportedBy, Sources: e.Sources, Plan: e.Plan,
		Instead: e.Instead, Extra: e.Extra,
	}
}

func jsonNames(t reflect.Type) map[string]bool {
	names := map[string]bool{}
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "" && name != "-" {
			names[name] = true
		}
	}
	return names
}

// Envelope is everything the CLI prints as JSON: with --json, or when its
// output is not a terminal (docs/agents.md, Output).
type Envelope struct {
	OK    bool      `json:"ok"`
	Data  any       `json:"data,omitempty"`
	Error *CLIError `json:"error,omitempty"`
}

// CLIError is an error as the CLI prints it. Unlike the server's Error, the
// code is under "code", and Hint is the next command to run, written by the
// CLI.
type CLIError struct {
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	Hint        string   `json:"hint,omitempty"`
	Field       string   `json:"field,omitempty"`
	Allowed     []any    `json:"allowed,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	SupportedBy []string `json:"supported_by,omitempty"`
	Sources     []string `json:"sources,omitempty"`
	Plan        *Plan    `json:"plan,omitempty"`
	// Instead comes with free_daily: the model to run instead, and its price.
	Instead *Instead `json:"instead,omitempty"`
	// Card comes with inspect_first: the whole card the agent must read.
	// It comes with local_error too when the CLI showed the card but could
	// not record that it did (its cache folder cannot be written), so that
	// the agent is not refused again and again.
	Card *Card `json:"card,omitempty"`
	// Runs comes with a wait that timed out: the runs still going.
	Runs []int64 `json:"runs,omitempty"`
	// Extra is what the server's error said beyond the fields above, and
	// the details of the CLI's own codes: doctor's checks, the code of a
	// sign-in that is still waiting, the seconds of a Retry-After the CLI
	// did not wait out.
	Extra map[string]json.RawMessage `json:"extra,omitempty"`
}

// DryRun is the data of a dry run: the plan, and the card when the model's
// current card was not printed on this machine before.
type DryRun struct {
	Plan Plan  `json:"plan"`
	Card *Card `json:"card,omitempty"`
	// Runs is how many runs the command would start, each with a seed of
	// its own, for framy vary: the plan is the price of all of them.
	Runs int `json:"runs,omitempty"`
}

// MaxBatch is how many runs --prompts starts at once.
const MaxBatch = 20

// BatchPlan is the data of a dry run of --prompts: every run it would
// start, and what they cost together.
type BatchPlan struct {
	Runs []BatchRun `json:"runs"`
	// Estimate is the price of all of them.
	Estimate Estimate `json:"estimate"`
	// Cards are those of the models this machine has not shown.
	Cards []*Card `json:"cards,omitempty"`
	// Consent is there when a run needs the person's word (Plan.Consent).
	Consent *ConsentWording `json:"consent,omitempty"`
}

// BatchRun is one run of a BatchPlan.
type BatchRun struct {
	// Line is its line in the file of prompts, from 1.
	Line   int    `json:"line"`
	Prompt string `json:"prompt"`
	Model  string `json:"model"`
	Payer  Payer  `json:"payer"`
	Price  string `json:"price"`
	Count  int    `json:"count"`
}

// RunResult is a finished run as the CLI prints it, with the local paths of
// what it downloaded.
type RunResult struct {
	Run Run `json:"run"`
	// Files are the results in --out, <run>-<n>.<ext>, in the order of
	// Run.Results; each has a sidecar <run>-<n>.framy.json beside it.
	Files []string `json:"files"`
	// Joined is <run>-joined.mp4, for a continuation.
	Joined string `json:"joined,omitempty"`
	// Sheet is the contact sheet's path, absent with --sheet none.
	Sheet string `json:"sheet,omitempty"`
	// SheetCells say which result each cell of the sheet shows, and for a
	// clip the time of its frame.
	SheetCells []SheetCell `json:"sheet_cells,omitempty"`
}

// SidecarFormat is the Format of a sidecar this CLI writes and reads.
const SidecarFormat = 1

// Sidecar is <run>-<n>.framy.json, written beside every result the CLI
// downloads: what framy knows of how the result was made, enough to make
// it again or with another seed from the file alone (framy again, framy
// vary). Run, Result and File say which result it is; Kind, Model, Prompt,
// Fields (the seed among them), Pay, Parents and Continue are the run's
// request in the vocabulary, as the server holds it; Charge is what the
// whole run cost and who paid. Fields is never null, and Parents are
// inputs by file id, never by path.
type Sidecar struct {
	Format int   `json:"format"`
	Run    int64 `json:"run"`
	// Result is the result's number in its run, from 1; File its file.
	Result int   `json:"result"`
	File   int64 `json:"file"`
	// Name, Description and Box are the result's own (File).
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Box         []int          `json:"box,omitempty"`
	Kind        string         `json:"kind,omitempty"`
	Model       string         `json:"model"`
	Prompt      string         `json:"prompt"`
	Seed        *int64         `json:"seed,omitempty"`
	Fields      map[string]any `json:"fields"`
	Pay         string         `json:"pay,omitempty"`
	Charge      *Charge        `json:"charge,omitempty"`
	Parents     []Input        `json:"parents"`
	Continue    *Continue      `json:"continue,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
}

// Events of a line of NDJSON.
const (
	LineRun       = "run"       // a run changed; Run
	LineHeartbeat = "heartbeat" // every 30 s; Running, At
	LineResult    = "result"    // the last line; OK and Data or Error
)

// Line is one line of NDJSON that the CLI prints while it waits (framy
// wait, and a run without --no-wait). The last line is LineResult: OK with
// Data, every run done; or not OK with Error, whose code is wait_timeout
// (Runs still going, or whose files the time cut off, exit 7) or the code
// of the first job that failed. A partial run's result line is not OK and
// has its Error and, as well, Data: the runs with the files that were
// made. A heartbeat's Running are the runs not yet through: going, or
// their files still downloading.
type Line struct {
	Event   string      `json:"event"`
	Run     *Run        `json:"run,omitempty"`
	Running []int64     `json:"running,omitempty"`
	At      *time.Time  `json:"at,omitempty"`
	OK      *bool       `json:"ok,omitempty"`
	Data    []RunResult `json:"data,omitempty"`
	Error   *CLIError   `json:"error,omitempty"`
}

// The CLI a server serves (docs/agents.md, Install and updates). The
// server's image carries a build of the CLI for each of CLITargets, made
// from the same source and with the same version as the server, and their
// SHA256SUMS; the site serves them, and the GitHub Release of a version
// has the same files. A server serves the CLI of its own version only, so a
// CLI and the API it was installed from are one release.
const (
	// CLILatestPath answers a CLIRelease, or 404 ErrNoCLIBuild.
	CLILatestPath = "/cli/latest.json"
	// CLIFilesPath is where the files are: /cli/<version>/<name> and
	// /cli/<version>/SHA256SUMS, for the server's own version only.
	CLIFilesPath = "/cli/"
	// CLISums is the checksums' file, in the format of sha256sum.
	CLISums = "SHA256SUMS"
	// CLIReleases is where GitHub keeps the files of a release, under
	// v<version>/: the installer and framy update compare the server's
	// files with the SHA256SUMS there.
	CLIReleases = "https://github.com/asterfield-dev/framy/releases/download"
	// InstallShPath is the installer for macOS and Linux, run as
	// InstallShCommand; InstallPS1Path the one for Windows, run as
	// InstallPS1Command. Both are text with the site's SITE_URL and version
	// written in, 503 without a SITE_URL they can carry.
	InstallShPath  = "/install.sh"
	InstallPS1Path = "/install.ps1"
)

// InstallShCommand is the line that installs framy from site on macOS and
// Linux: curl -fsSL <site>/install.sh | sh.
func InstallShCommand(site string) string {
	return "curl -fsSL " + strings.TrimRight(site, "/") + InstallShPath + " | sh"
}

// InstallPS1Command is the line that installs framy from site on Windows,
// in Windows PowerShell 5.1 and PowerShell 7. It first adds TLS 1.2 (3072,
// a number older .NET has no name for) to what Windows PowerShell 5.1 may
// use: install.ps1 cannot do that for the irm that fetches it. Every place
// that gives the Windows line gives this one.
func InstallPS1Command(site string) string {
	return "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm " +
		strings.TrimRight(site, "/") + InstallPS1Path + " | iex"
}

// MaxReleaseVersion is the longest version a release may have.
const MaxReleaseVersion = 64

// releaseVersion is semantic versioning without build metadata: what a
// release tag v<version> names.
var releaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

// IsReleaseVersion says v, without its "v", is the version of a release,
// which has a GitHub Release: "0.1.0-alpha.12", never "dev". It is the one
// definition the server, its installers and framy update share; anything
// else is a development build, or from a server, a bad answer.
func IsReleaseVersion(v string) bool {
	return len(v) <= MaxReleaseVersion && releaseVersion.MatchString(v)
}

// CLITarget is a system the CLI is built for, as GOOS and GOARCH name it.
type CLITarget struct {
	OS   string
	Arch string
}

// CLITargets are the systems the image carries the CLI for, in the order
// CLIRelease lists them. The Dockerfile and the CI scripts read them from
// CLITargetsFile, which go generate writes from this list; a test keeps
// the file in step.
//
//go:generate go run gen_cli_targets.go
var CLITargets = []CLITarget{
	{"darwin", "arm64"},
	{"darwin", "amd64"},
	{"linux", "amd64"},
	{"linux", "arm64"},
	{"windows", "amd64"},
}

// CLITargetsFile is the file beside this package that lists CLITargets for
// the Dockerfile and .github/scripts, one "os arch name" a line under a
// comment: what a shell reads without Go.
const CLITargetsFile = "cli-targets.txt"

// CLITargetsText is CLITargetsFile's content.
func CLITargetsText() string {
	var b strings.Builder
	b.WriteString("# agentapi.CLITargets, one \"os arch name\" a line, for the Dockerfile and\n")
	b.WriteString("# .github/scripts. Written by go generate ./internal/agentapi; do not edit.\n")
	for _, t := range CLITargets {
		b.WriteString(t.OS + " " + t.Arch + " " + CLIFileName(t.OS, t.Arch) + "\n")
	}
	return b.String()
}

// CLIFileName is the name of the CLI's build for a system:
// framy-darwin-arm64, framy-windows-amd64.exe.
func CLIFileName(goos, goarch string) string {
	name := "framy-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// CLIRelease is GET CLILatestPath: the version of the CLI the server
// serves, which is its own, and its builds.
type CLIRelease struct {
	// Version is the server's version without its "v" ("0.1.0-alpha.12"),
	// or "dev" for a development build, which has no GitHub Release.
	Version string    `json:"version"`
	Files   []CLIFile `json:"files"`
	// SumsURL is the SHA256SUMS of the files.
	SumsURL string `json:"sums_url"`
}

// CLIFile is the CLI's build for one system.
type CLIFile struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	// Name is CLIFileName(OS, Arch).
	Name string `json:"name"`
	// URL is SITE_URL/cli/<version>/<name>.
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// Update is the data of framy update: what it found on the server, and
// what it did. With --check, or when the server's version is not newer,
// Updated is false and nothing changed.
type Update struct {
	// Server is the server it asked, FRAMY_URL.
	Server string `json:"server"`
	// Current is this CLI's version before the update, Latest the
	// server's.
	Current string `json:"current"`
	Latest  string `json:"latest"`
	// Newer: the server's version is newer than this CLI's.
	Newer   bool `json:"newer"`
	Updated bool `json:"updated"`
	// Path is the binary that was replaced, and SHA256 the new one's.
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	// GitHub is what the check against the GitHub Release found:
	// GitHubMatch, or GitHubUnreachable, which Notes explains.
	GitHub string `json:"github,omitempty"`
	// Skill is the data of the new binary's framy skill install, absent
	// when that version has no such command (Notes says so).
	Skill json.RawMessage `json:"skill,omitempty"`
	// Notes are what the agent should tell the person.
	Notes []string `json:"notes,omitempty"`
}

// What Update.GitHub says.
const (
	GitHubMatch       = "match"
	GitHubUnreachable = "unreachable"
)

// Meta is GET meta.
type Meta struct {
	API int `json:"api"`
	// Server is the server's version, and the version of the CLI it serves.
	// It and MinCLI are written alike, without the tag's v: 0.1.0-alpha.12.
	// The CLI compares them as semantic versions.
	Server string `json:"server"`
	// MinCLI is the oldest CLI version the server still serves.
	MinCLI          string     `json:"min_cli"`
	CatalogSyncedAt *time.Time `json:"catalog_synced_at,omitempty"`
}

// FieldDef is one field of the vocabulary, GET fields.
type FieldDef struct {
	Name string `json:"name"`
	// Flag is the CLI's flag, "--input-detail" for input_detail.
	Flag string `json:"flag"`
	// Kinds are the kinds of model that may have it: image, video or both.
	Kinds []string `json:"kinds"`
	// Type is enum, range, integer, boolean or text.
	Type    string `json:"type"`
	Meaning string `json:"meaning"`
	// Values are the vocabulary's values of an enum, in order; a model
	// takes a part of them.
	Values []any `json:"values,omitempty"`
	// Min and Max bound an integer or a range, as seed's 0 to MaxSeed.
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
	// Unit names what a number counts, "seconds", "ms" or "times".
	Unit string `json:"unit,omitempty"`
}

// RoleDef is one role of the inputs, listed with the fields.
type RoleDef struct {
	Name    string   `json:"name"`
	Flag    string   `json:"flag"`
	Media   []string `json:"media"` // image, video, audio
	Meaning string   `json:"meaning"`
}

// Fields is GET fields.
type Fields struct {
	Fields []FieldDef `json:"fields"`
	Roles  []RoleDef  `json:"roles"`
	// Does are what models do, which --can takes as well.
	Does []Ability `json:"does,omitempty"`
}

// Estimate is a price with how far to trust it, in USD, as the server's
// price.Estimate has it. Amounts never round down. For unknown the amounts
// mean nothing: read Kind before a figure, and sort=price and max_usd put
// an unknown price last and leave it out.
type Estimate struct {
	Kind string `json:"kind"`
	// USD is the likely price; MaxUSD the most it can be, equal to USD when
	// nothing is open. Both are there on every kind; 0 is a price.
	USD    float64 `json:"usd"`
	MaxUSD float64 `json:"max_usd"`
	// Shown is the figure Label states: MaxUSD for up_to, USD otherwise, 0
	// for unknown. It is what a run sends back in Shown.USD.
	Shown float64 `json:"shown"`
	// Label is the figure as the person reads it: "about $0.04".
	Label string `json:"label"`
	// Note says why the price is only a floor, for from; on a card's price
	// of one value, also what else it is priced at, where that is not the
	// default ("at --aspect 16:9; 4K does not come at 1:1").
	Note string `json:"note,omitempty"`
	// Offer is the offer a card's price of one value is priced on, the
	// first of the model's offers that takes the value.
	Offer string `json:"offer,omitempty"`
	// At is what a card's price was taken at beyond the card's defaults:
	// each field whose value is not the card's default, by its name in the
	// vocabulary ({"aspect": "16:9"} for a 4K price where 4K does not come
	// at the default 1:1), and the sample files of a model that cannot run
	// without, by role with a count ({"ref": 1}). Absent when the price is
	// at the defaults with no file. Two prices compare only when their At
	// is the same.
	At map[string]any `json:"at,omitempty"`
	// Discount is the share OpenRouter takes off the listed price, 0.4 for
	// 40%; ListUSD the listed price.
	Discount float64 `json:"discount,omitempty"`
	ListUSD  float64 `json:"list_usd,omitempty"`
}

// ModelInfo is what the model list and the card both say of a model.
type ModelInfo struct {
	ID      string `json:"id"`
	ShortID string `json:"short_id,omitempty"` // absent when two models would share it
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Maker   string `json:"maker"`
	Note    string `json:"note,omitempty"`
	// Price is the estimate at the defaults, from the cheapest source the
	// person can pay with, else from the cheapest offer.
	Price          *Estimate `json:"price,omitempty"`
	TypicalSeconds int       `json:"typical_seconds,omitempty"`
	// Payable says the person can pay for a run now: a connected key that
	// runs it. Absent for nobody signed in.
	Payable *bool `json:"payable,omitempty"`
	// PriceFor is what Price is the price of: "5 s at 720p", "1K, medium
	// effort", "1000 characters". Two prices compare only for the same.
	PriceFor string `json:"price_for,omitempty"`
	// USDPerSecond is a video's price over the seconds it is for, so clips
	// of other lengths compare; absent where the length or the price is not
	// known.
	USDPerSecond float64 `json:"usd_per_second,omitempty"`
	// Does names what the model is for (Abilities): create, upscale, depth.
	// A model without create only works on a file of the person's.
	Does []string `json:"does,omitempty"`
	// Weight is light, medium or heavy: where its price stands among the
	// current models of its kind that create, the cheapest third light, the
	// dearest third heavy; a video by the second. It says what a run costs,
	// and nothing of how good it is. Absent for a tool and where no price is
	// known.
	Weight string `json:"weight,omitempty"`
	// Family is the line of models it is of, and Variant its name there:
	// Nano Banana, 2.1 Pro. Absent for a model that stands alone.
	Family  string `json:"family,omitempty"`
	Variant string `json:"variant,omitempty"`
	// UpTo is the most the model takes or makes.
	UpTo       *Reach `json:"up_to,omitempty"`
	Outdated   string `json:"outdated_by,omitempty"`
	Deprecated bool   `json:"deprecated,omitempty"`
	ShutsDown  string `json:"shuts_down,omitempty"`
	// CardVersion is a hash of the model's inputs, fields, values, defaults,
	// combinations and rules, not of its prices: it changes when what an
	// agent must know changes. The CLI's inspect gate keeps it, and can
	// tell a changed card from the list alone.
	CardVersion string `json:"card_version"`
}

// The weights of a model (ModelInfo.Weight).
const (
	WeightLight  = "light"
	WeightMedium = "medium"
	WeightHeavy  = "heavy"
)

// Reach is the most a model makes or takes, each left out where the model
// has no such limit to name.
type Reach struct {
	// Res is its largest resolution, as the field res says it: 4K, 1080p.
	Res string `json:"res,omitempty"`
	// Seconds is its longest clip, and InputSeconds the longest clip or
	// sound it takes as --source.
	Seconds      float64 `json:"seconds,omitempty"`
	InputSeconds float64 `json:"input_seconds,omitempty"`
	// Refs is how many pictures --ref takes.
	Refs int `json:"refs,omitempty"`
	// Chars is the longest text a voice reads in one run.
	Chars int `json:"chars,omitempty"`
}

// What a model does (ModelInfo.Does), for --can beside the roles and the
// fields.
const (
	DoesCreate      = "create"
	DoesEdit        = "edit"
	DoesAnimate     = "animate"
	DoesStyle       = "style"
	DoesContinue    = "continue"
	DoesExtend      = "extend"
	DoesTransparent = "transparent"
	DoesSVG         = "svg"
	DoesVectorize   = "vectorize"
	DoesGIF         = "gif"
	DoesUpscale     = "upscale"
	DoesBitDepth    = "bit_depth"
	DoesCutout      = "cutout"
	DoesLayers      = "layers"
	DoesDepth       = "depth"
	DoesNormals     = "normals"
	DoesObjects     = "objects"
	DoesReframe     = "reframe"
	DoesRelight     = "relight"
	DoesCamera      = "camera"
	DoesComposite   = "composite"
	DoesRender      = "render"
	DoesRecast      = "recast"
	DoesAvatar      = "avatar"
	DoesLipSync     = "lip_sync"
	DoesDialogue    = "dialogue"
	DoesClone       = "clone"
	DoesVoiceChange = "voice_change"
	DoesIsolate     = "isolate"
	DoesStems       = "stems"
	DoesDub         = "dub"
)

// Ability is one thing models do, with what it means.
type Ability struct {
	Name    string `json:"name"`
	Meaning string `json:"meaning"`
}

// Abilities are what models do, in the order framy lists them. The words
// of a meaning are found by --search too.
var Abilities = []Ability{
	{DoesCreate, "makes a picture, a clip or a voice from words alone"},
	{DoesEdit, "changes a picture (--ref) or a clip (--source) of yours as you describe"},
	{DoesAnimate, "makes a clip from a picture of yours as its first frame (--start)"},
	{DoesStyle, "draws in the style of pictures of yours (--ref)"},
	{DoesContinue, "goes on from a clip it made (--continue)"},
	{DoesExtend, "makes a clip of yours (--source) longer"},
	{DoesTransparent, "gives a picture on a transparent background, with alpha"},
	{DoesSVG, "gives a vector picture, an SVG"},
	{DoesVectorize, "turns a picture of yours into an SVG"},
	{DoesGIF, "draws the frames of an animated GIF"},
	{DoesUpscale, "enlarges a picture or a clip of yours to a higher resolution"},
	{DoesBitDepth, "turns an 8-bit clip of yours into a 10-bit one, without the banding in its gradients"},
	{DoesCutout, "cuts objects out of a picture of yours, or removes its background"},
	{DoesLayers, "splits a picture of yours into layers, the background painted in"},
	{DoesDepth, "a depth map of a picture of yours: how far each pixel is; framy depth reads it in meters"},
	{DoesNormals, "a surface normal map of a picture of yours, for 3D and relighting"},
	{DoesObjects, "a segmentation map of a picture of yours, each object in a colour of its own: a mask"},
	{DoesReframe, "turns a clip of yours to another aspect ratio, such as vertical"},
	{DoesRelight, "changes the light of a clip of yours"},
	{DoesCamera, "animates a photo of yours with a camera move"},
	{DoesComposite, "makes a rough composite clip of yours a seamless shot"},
	{DoesRender, "renders a 3D layout clip of yours, such as a clay render, in the look of a picture of yours"},
	{DoesRecast, "puts another person into a clip of yours"},
	{DoesAvatar, "makes a person in a photo speak a sound of yours, a talking head with lip sync"},
	{DoesLipSync, "makes the lips of the speaker in a clip of yours (--source) follow a sound of yours, which replaces its own"},
	{DoesDialogue, "reads a dialogue in two voices"},
	{DoesClone, "speaks with the voice of a recording of yours (--clone)"},
	{DoesVoiceChange, "says a recording of yours in another voice"},
	{DoesIsolate, "leaves only the voice in a recording of yours: removes noise and music"},
	{DoesStems, "separates a recording of yours into voices, effects and music"},
	{DoesDub, "translates or revoices the speech of a recording or a clip of yours"},
}

// ModelSummary is one line of GET models.
type ModelSummary struct {
	ModelInfo
	// Roles and FieldNames name the roles and fields the model takes; the
	// card has them in full under inputs and fields.
	Roles      []string `json:"roles"`
	FieldNames []string `json:"field_names"`
}

// Models is GET models.
type Models struct {
	Models []ModelSummary `json:"models"`
}

// ModelBrief is one line of framy models and framy pick unless --full asks
// for the ModelSummary: what a choice needs, in as few words as it takes.
type ModelBrief struct {
	// ID is what --model takes: the short id where the model has one.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Price is the price's label with what it is for: "about $0.034 for 1K,
	// medium effort".
	Price        string  `json:"price"`
	USDPerSecond float64 `json:"usd_per_second,omitempty"`
	// Weight, Does and Takes are ModelInfo's weight and does, and the roles.
	Weight string   `json:"weight,omitempty"`
	Does   []string `json:"does"`
	Takes  []string `json:"takes,omitempty"`
	// UpTo is ModelInfo's reach in words: "4K, 14 refs".
	UpTo           string `json:"up_to,omitempty"`
	TypicalSeconds int    `json:"typical_seconds,omitempty"`
	Note           string `json:"note,omitempty"`
	Payable        *bool  `json:"payable,omitempty"`
	Outdated       string `json:"outdated_by,omitempty"`
	Deprecated     bool   `json:"deprecated,omitempty"`
	ShutsDown      string `json:"shuts_down,omitempty"`
}

// ModelsBrief is the data of framy models.
type ModelsBrief struct {
	Models []ModelBrief `json:"models"`
	// Older is how many outdated and deprecated models fit and are left out;
	// --all lists them.
	Older int `json:"older_left_out,omitempty"`
}

// Picks is the data of framy pick: a few of the models that fit the need,
// at most --limit of them. Nothing in it is framy's opinion: the CLI
// chooses from the list's data alone, the same way for every model
// (docs/agents.md, Choosing a model). With --fast the shortest typical time
// comes first; otherwise the picks are spread over the prices of the current
// models the person can pay for now, the cheapest first and the dearest
// last, so each is another trade of price against what it does.
type Picks struct {
	Picks []Pick `json:"picks"`
	// Fit is how many models fit the need; Picks are some of them.
	Fit int `json:"fit"`
	// Next is the command that lists every model that fits.
	Next string `json:"next,omitempty"`
}

// Pick is one model of Picks with the reason it is there, one line the CLI
// writes from the line's data: "cheapest that fits", "3.2x the cheapest;
// newest of Nano Banana", and with --fast the typical time first.
type Pick struct {
	ModelBrief
	Reason string `json:"reason"`
	// Model is the whole line of GET models, with --full.
	Model *ModelSummary `json:"model,omitempty"`
}

// Card is GET models/{id}: everything an agent needs to run one model.
type Card struct {
	ModelInfo
	Description string `json:"description,omitempty"`
	Successor   string `json:"successor,omitempty"`
	// Pay lists every source: each provider with an offer of the model,
	// connected or not.
	Pay    []PaySource `json:"pay"`
	Inputs []CardInput `json:"inputs"`
	Fields []CardField `json:"fields"`
	// Combos lists the combinations of fields that exist, when not every
	// combination of their values does: a model with only sizes has 16:9
	// at 2K and 4K and 3:2 at 1.5K. Each is a map of field to value.
	Combos []map[string]any `json:"combos,omitempty"`
	// Rules are sentences that hold between inputs and fields, made from
	// the catalog's data: "With --ref, --duration is 8."
	Rules []string `json:"rules,omitempty"`
	// Unmapped are parameters of the model's offers the vocabulary does not
	// map yet, by the provider's name; a run cannot set them.
	Unmapped []string `json:"unmapped,omitempty"`
	Example  string   `json:"example"`
	// Speaking, on a voice model, is what it speaks and how much text one
	// run takes.
	Speaking *CardSpeaking `json:"speaking,omitempty"`
}

// CardSpeaking is what a voice model's card says beside its fields.
type CardSpeaking struct {
	// LibraryVoices: the voice field takes an id of the maker's library
	// that framy offers, those framy voices lists, and no other.
	LibraryVoices bool `json:"library_voices,omitempty"`
	// MaxChars is the longest text one run takes, in characters (Unicode
	// code points); a longer one is bad_value on prompt.
	MaxChars int `json:"max_chars"`
	// Languages are those the model speaks, as BCP 47 primary language
	// subtags, where the maker publishes a list.
	Languages []string `json:"languages,omitempty"`
	// LanguageFrom is how the model takes the language: text (it hears it
	// in the words), voice (each voice speaks its own) or setting (the
	// field language names it).
	LanguageFrom string `json:"language_from,omitempty"`
}

// PaySource is one way to pay for a model.
type PaySource struct {
	Source string `json:"source"` // openrouter, openai, gemini, xai, alibaba, elevenlabs, fal
	Offer  string `json:"offer,omitempty"`
	// Connected: the person has a key at the provider.
	Connected bool   `json:"connected"`
	Last4     string `json:"last4,omitempty"`
	// Status is the connection's status (valid, verified, needs_billing,
	// needs_verification, no_credits, invalid).
	Status string `json:"status,omitempty"`
	// Only lists fields only this source's offer has.
	Only []string `json:"only,omitempty"`
}

// CardInput is one medium of one role a model takes: a card has one per
// role and medium, so a ref that takes pictures, clips and sounds is three,
// each with its own limits. TotalSecs bounds the seconds of all the files
// of that role and medium together.
type CardInput struct {
	Role      string  `json:"role"`
	Media     string  `json:"media"` // image, video, audio
	Min       int     `json:"min"`
	Max       int     `json:"max"`
	MinSecs   float64 `json:"min_seconds,omitempty"`
	MaxSecs   float64 `json:"max_seconds,omitempty"`
	TotalSecs float64 `json:"total_seconds,omitempty"`
	MaxBytes  int64   `json:"max_bytes,omitempty"`
	Note      string  `json:"note,omitempty"`
}

// CardField is one field a model has.
type CardField struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Values []any    `json:"values,omitempty"`
	Min    *float64 `json:"min,omitempty"`
	Max    *float64 `json:"max,omitempty"`
	// Default is the value a run that leaves the field gets, and
	// DefaultFrom says why: default, input (aspect from a file), or
	// provider, when framy sends nothing and the provider decides; then
	// Default is absent.
	Default     any    `json:"default,omitempty"`
	DefaultFrom string `json:"default_from"`
	// Pricing says the field changes the price; Prices is the estimate of
	// each value with the rest at the defaults, where the server can price
	// it.
	Pricing bool                `json:"pricing,omitempty"`
	Prices  map[string]Estimate `json:"prices,omitempty"`
	// Only is when the field applies: every field named has one of the
	// values listed.
	Only map[string][]any `json:"only,omitempty"`
	// Sources lists the payers whose offer has the field, when not all do.
	Sources []string `json:"sources,omitempty"`
	// Required says every offer that has the field refuses a run without
	// it, as a voice model's voice.
	Required bool `json:"required,omitempty"`
}

// Input is one file of a run in a role: a file id of the person's (an
// upload or a result). A quote may name a file not uploaded yet by Meta
// instead, as the site prices files still in the browser; a run needs File.
type Input struct {
	Role string    `json:"role"`
	File int64     `json:"file,omitempty"`
	Meta *FileMeta `json:"meta,omitempty"`
}

// FileMeta is what the CLI reads of a local file to price a run before the
// file is uploaded. Seconds is left out when the CLI cannot read a clip's
// length (WebM, MP3): the quote then prices the clip as the shortest the
// model takes, never as no clip, and the estimate is "from" with a note
// naming the input. The server measures the file once it is uploaded.
type FileMeta struct {
	ContentType string  `json:"content_type"`
	Bytes       int64   `json:"bytes"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	Seconds     float64 `json:"seconds,omitempty"`
	FPS         float64 `json:"fps,omitempty"`
}

// Continue names the video a run goes on from: result Result (from 1) of a
// run of the person's; Result 0 is the run's only video.
type Continue struct {
	Run    int64 `json:"run"`
	Result int   `json:"result,omitempty"`
}

// Shown is what the agent was shown before a run: the plan's payer and the
// estimate's Shown figure. The server refuses a run that would now be paid
// by another source, offer or key (payer_changed), or at a price whose
// label in USD is higher (price_changed), each with the new plan.
type Shown struct {
	Source string  `json:"source"`
	Offer  string  `json:"offer"`
	Last4  string  `json:"last4,omitempty"`
	USD    float64 `json:"usd"`
}

// RunRequest is the body of POST quote and POST runs. The server turns it
// into the composer's own request; from there it is the same job.
type RunRequest struct {
	// Kind is image or video. It may be left out: the server takes the
	// model's own; a kind the model does not make is bad_value on kind.
	Kind   string `json:"kind,omitempty"`
	Model  string `json:"model"` // id or short id
	Prompt string `json:"prompt"`
	Pay    string `json:"pay,omitempty"` // auto when empty
	// Fields are the vocabulary's, by name. count is one of them. A value
	// has its field's JSON type: a number for an integer or a range field
	// (duration: 8, count: 2), a string for an enum or a text field
	// (aspect: "16:9", res: "2K"), true or false for a boolean. auto is the
	// one string duration takes. Any other type is bad_value, with the
	// values allowed or the range.
	Fields map[string]any `json:"fields,omitempty"`
	Inputs []Input        `json:"inputs,omitempty"`
	// Continue is the video this run goes on from: on the model and the
	// provider that made it, on the person's key.
	Continue *Continue `json:"continue,omitempty"`
	// Deliver sends the results to the person's Telegram DM as well, unless
	// the person turned those messages off.
	Deliver bool `json:"deliver,omitempty"`
	// Shown is what the agent saw in the plan. A run that resolves to a key
	// needs it; ignored by quote.
	Shown *Shown `json:"shown,omitempty"`
	// CustomVoice is the id of a voice the person keeps (GET voices) that a
	// voice run speaks with, on a model of the voice's provider.
	CustomVoice int64 `json:"custom_voice,omitempty"`
	// VoiceConsent is the consent_version of GET voices, sent once the
	// person confirmed its wording: that the voice is theirs or that they
	// may use it. A voice run that clones from a sound among its inputs, or
	// speaks with a custom voice, is voice_consent without it.
	VoiceConsent string `json:"voice_consent,omitempty"`
}

// Voices (docs/agents.md, Kept voices): the voices a person keeps at a provider,
// which a voice run names as custom_voice, and the word a person gives that
// a voice is theirs or that they may use it.

// Providers a voice is kept at.
const (
	VoiceProviderGemini     = "gemini"
	VoiceProviderXAI        = "xai"
	VoiceProviderElevenLabs = "elevenlabs"
)

// Voice is a voice the person keeps at a provider: the answer of POST
// voices, and an item of GET voices.
type Voice struct {
	// ID is framy's id, what a run names as its custom_voice.
	ID int64 `json:"id"`
	// Provider is gemini, xai or elevenlabs.
	Provider string `json:"provider"`
	// ProviderVoiceID is the provider's id: Gemini's voice_..., a SpaceXSI
	// custom voice's, or an ElevenLabs voice id.
	ProviderVoiceID string `json:"provider_voice_id"`
	Name            string `json:"name"`
	// Model is the model the provider made it for, "" when it did not say.
	Model      string     `json:"model,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// ExpiresAt is when the provider drops it unless a run uses it first
	// (Gemini: a year after the last use); none for SpaceXSI's.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// ConsentPhrase is one of Google's consent sentences, which the speaker
// reads aloud for a voice made at AI Studio.
type ConsentPhrase struct {
	Locale string `json:"locale"`
	Text   string `json:"text"`
}

// Voices is the answer of GET voices: the person's voices that have not
// expired, newest first, and what to show before one is used or made: the
// wording of the consent in the person's language with its version, and
// Google's consent sentences.
type Voices struct {
	Voices []Voice `json:"voices"`
	// ConsentVersion is what a run sends as voice_consent and a new voice
	// as consent, once the person confirmed ConsentText.
	ConsentVersion string          `json:"consent_version"`
	ConsentText    string          `json:"consent_text"`
	ConsentPhrases []ConsentPhrase `json:"consent_phrases"`
}

// VoiceRequest is the body of POST voices: {provider gemini, name, source,
// consent_recording, consent} makes a voice at AI Studio from two sounds of
// the person's (uploaded as clips are); {provider xai, voice_id, name?,
// consent} brings a custom voice made in SpaceXSI's console; {provider
// elevenlabs, name, source, consent} makes an instant voice clone (IVC) at
// ElevenLabs from a sound, or {provider elevenlabs, voice_id, name?, consent}
// brings an existing ElevenLabs voice by id.
type VoiceRequest struct {
	Provider string `json:"provider"`
	Name     string `json:"name,omitempty"`
	// Source is a recording of the speaker (10 to 30 s for gemini; a clean
	// audio clip for elevenlabs IVC), and ConsentRecording the speaker
	// reading one of Google's consent phrases: file ids.
	Source           int64 `json:"source,omitempty"`
	ConsentRecording int64 `json:"consent_recording,omitempty"`
	// VoiceID is an existing custom voice's id, for xai or elevenlabs.
	VoiceID string `json:"voice_id,omitempty"`
	// Consent is the consent_version of GET voices the person confirmed.
	Consent string `json:"consent"`
}

// VoiceDeleted is the answer of DELETE voices/{id} when framy forgot the
// voice but could not delete it at its provider: a Gemini voice with no
// working key, which stays in the person's Google project until they
// remove it in AI Studio or it expires. A voice deleted everywhere is 204,
// with no body.
type VoiceDeleted struct {
	Deleted bool `json:"deleted"`
	// LeftAt is the provider where the voice stays: gemini.
	LeftAt string `json:"left_at"`
	// Message says so in the person's language.
	Message string `json:"message"`
}

// QuoteRequest is the body of POST quote: a run, and optionally more models
// to price the same run on.
type QuoteRequest struct {
	RunRequest
	Compare []string `json:"compare,omitempty"`
}

// Payer is who pays for a run, before it (in a plan) or after it.
type Payer struct {
	Source string `json:"source"`
	Offer  string `json:"offer"`
	Last4  string `json:"last4,omitempty"`
	// Why is one sentence on why auto chose this source.
	Why string `json:"why,omitempty"`
}

// ResolvedField is one field of a plan or a run, with where its value came
// from (a SetBy name).
type ResolvedField struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
	SetBy string `json:"set_by"`
}

// Plan is what a run would be: the answer of POST quote, and the plan of a
// run.
type Plan struct {
	Model string `json:"model"`
	Kind  string `json:"kind"`
	Payer Payer  `json:"payer"`
	// Fields are the fields of the run's offer that the run sends, each
	// with its value and where it came from (you, default, input,
	// derived). Unused are the offer's other fields: framy
	// sends nothing for them, and the provider decides them.
	Fields []ResolvedField `json:"fields"`
	Unused []string        `json:"unused,omitempty"`
	Inputs []Input         `json:"inputs,omitempty"`
	// Estimate is the price of the whole run, every result of Count
	// included, not of one result.
	Estimate Estimate `json:"estimate"`
	// Count is the results asked; Jobs how many jobs they take: 1 where
	// the model makes them in one call, more where it does not.
	Count int `json:"count"`
	Jobs  int `json:"jobs"`
	// Refusal is why the run would be refused now, when the reason is who
	// pays (a code of exit 4: no_payer, no_connection,
	// connection_invalid); the plan is still given, with the
	// payer it would have been, so the agent sees what to change. A refusal
	// of a field, a value or an input answers the quote itself.
	Refusal *Error `json:"refusal,omitempty"`
	// CardVersion is the model's card version this plan was made against.
	CardVersion string `json:"card_version"`
	// Consent is there when the run speaks with a voice that is not the
	// model's own, cloned from a sound among its inputs or kept by the
	// person (custom_voice): POST runs then needs voice_consent, sent once
	// the person confirmed this wording.
	Consent *ConsentWording `json:"consent,omitempty"`
}

// ErrVoiceConsent: a voice run that speaks with a voice that is not the
// model's own came without the person's word, or with the word for an older
// wording; consent_version and consent_text say what to show and send.
const ErrVoiceConsent = "voice_consent"

// ConsentWording is what a person confirms before a voice that is not a
// model's own is used: the wording in English, and the version a run sends
// as voice_consent once they did.
type ConsentWording struct {
	ConsentVersion string `json:"consent_version"`
	ConsentText    string `json:"consent_text"`
}

// Quote is the answer of POST quote.
type Quote struct {
	Plan Plan `json:"plan"`
	// Compare is the same run on each model asked, in the order asked, at
	// most 20. A model that cannot take the run has a plan of the model,
	// the count and the refusal alone. Compare does not go with Continue.
	Compare []Plan `json:"compare,omitempty"`
}

// Statuses of a run and of a job. A job has queued, running, done, failed,
// cancelled or expired (the provider did not finish in time). A run is
// queued while all its jobs are; running while any has not ended; done
// when all are done; partial when all ended and some are done; cancelled
// when all were cancelled; failed when all ended and none is done.
const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusDone      = "done"
	StatusPartial   = "partial"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusExpired   = "expired"
)

// File is a result, an input or a sheet: a file of the person's.
type File struct {
	ID int64 `json:"id"`
	// N is a result's number in its run, from 1: the CLI's <run>-<n>.
	N           int     `json:"n,omitempty"`
	ContentType string  `json:"content_type"`
	Bytes       int64   `json:"bytes"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	Seconds     float64 `json:"seconds,omitempty"`
	// Name says what a result is where a run gives several unlike ones: a
	// layer ("background", "red car") or a track ("voice", "effects",
	// "music"), with the provider's Description of it. Box is where a layer
	// lies in the picture, in pixels of the first result: left, top, right,
	// bottom; absent for a layer as large as the picture.
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Box         []int  `json:"box,omitempty"`
	// URL is a presigned link for the owner, good for minutes.
	URL string `json:"url,omitempty"`
}

// Kinds of a charge.
const (
	ChargeBilled   = "billed"   // the provider's bill
	ChargeEstimate = "estimate" // the provider said nothing; USD is the estimate, labelled as one
	ChargeUnknown  = "unknown"  // neither is known; USD is absent
	// ChargeAtLeast: a run's, when some of its jobs' cost is known and some
	// is not; USD is the sum of those known, the least the run cost.
	ChargeAtLeast = "at_least"
)

// Charge is what a run or a job cost and who paid. A run's is the sum of
// its jobs'; its Kind is the least certain of theirs, at_least where some
// are known and some are not. Last4 is the key the job was sent with, absent
// where framy did not record it.
type Charge struct {
	Source string   `json:"source"`
	Last4  string   `json:"last4,omitempty"`
	Kind   string   `json:"kind"`
	USD    *float64 `json:"usd"`
	Label  string   `json:"label"`
	// Free says the free allowance framy had until 10 December 2026 paid
	// a past run; USD is then framy's cost, not the person's. No new run
	// has it.
	Free bool `json:"free,omitempty"`
}

// Job is one job of a run.
type Job struct {
	ID      int64   `json:"id"`
	Status  string  `json:"status"`
	Results []File  `json:"results,omitempty"`
	Charge  *Charge `json:"charge,omitempty"`
	// Error is why the job failed: Code is the job's error class.
	Error *Error `json:"error,omitempty"`
}

// Run is one POST runs: one or several jobs (count on a model that makes
// one result per call). Its id is its first job's; any of its jobs' ids
// finds it.
type Run struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	// Seq grows with every change of any of its jobs.
	Seq     int64      `json:"seq"`
	Request RunRequest `json:"request"`
	Plan    *Plan      `json:"plan,omitempty"`
	Jobs    []Job      `json:"jobs"`
	// Results are every job's results in order, numbered by File.N.
	Results []File `json:"results,omitempty"`
	// Joined is the continued video and this one as one file, when the run
	// went on from a video.
	Joined *File   `json:"joined,omitempty"`
	Charge *Charge `json:"charge,omitempty"`
	// Error is why no result came, when none did.
	Error *Error `json:"error,omitempty"`
	// URL is the run's page on the site, /r/<id>.
	URL            string     `json:"url"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	TypicalSeconds int        `json:"typical_seconds,omitempty"`
}

// Runs is the answer of POST runs (one run), GET runs?ids= and GET
// runs?status=. Before is the cursor of the next page of a list.
type Runs struct {
	Runs   []Run `json:"runs"`
	Before int64 `json:"before,omitempty"`
}

// RunsBrief is the data of framy jobs; framy jobs --full gives Runs.
type RunsBrief struct {
	Runs   []RunBrief `json:"runs"`
	Before int64      `json:"before,omitempty"`
}

// RunBrief is a run in a line; framy get gives it whole.
type RunBrief struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	Kind   string `json:"kind,omitempty"`
	Model  string `json:"model,omitempty"`
	// Prompt is its start.
	Prompt string `json:"prompt,omitempty"`
	// Results is how many it has.
	Results int `json:"results"`
	// Charge is what it cost, in words.
	Charge string `json:"charge,omitempty"`
	// Error is the code of what failed.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// DepthReading is the data of framy depth: a rainbow depth map in meters.
type DepthReading struct {
	Source string `json:"source"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// Grey is the 8-bit map, near light; Millimeters the 16-bit one, whose
	// value is the distance in millimeters.
	Grey        string `json:"grey"`
	Millimeters string `json:"millimeters"`
	// Meters, all of them the model's estimate.
	Nearest  float64 `json:"nearest_m"`
	Median   float64 `json:"median_m"`
	Farthest float64 `json:"farthest_m"`
	// Grid is the median of each third by third of the picture, rows from
	// the top.
	Grid  [][]float64  `json:"grid_m"`
	At    []DepthPoint `json:"at"`
	Notes []string     `json:"notes"`
}

// DepthPoint is the distance at a pixel.
type DepthPoint struct {
	X      int     `json:"x"`
	Y      int     `json:"y"`
	Meters float64 `json:"meters"`
}

// EventRun is the event name of GET events: "event: run", with a Run as
// its data, and ": ping" comments between.
const EventRun = "run"

// Densities of a sheet: the long side of a cell.
const (
	DensityLow  = "low"  // 192 px
	DensityMid  = "mid"  // 320 px
	DensityHigh = "high" // 512 px
)

// Frames of a clip in a sheet.
const (
	SheetFramesMin     = 4
	SheetFramesMax     = 36
	SheetFramesDefault = 9
	// SheetCellsMax is the most cells of one sheet; frames per clip of a
	// run of several clips is capped at SheetCellsMax / clips.
	SheetCellsMax = 36
)

// SheetRequest is the body of POST sheets: a run's results, or files.
type SheetRequest struct {
	Run     int64   `json:"run,omitempty"`
	Files   []int64 `json:"files,omitempty"`
	Frames  int     `json:"frames,omitempty"`
	Density string  `json:"density,omitempty"`
}

// SheetCell is one cell of a sheet, numbered from 1 in reading order.
type SheetCell struct {
	N int `json:"n"`
	// Result is the run's result the cell shows (File.N), for a sheet of a
	// run.
	Result int   `json:"result,omitempty"`
	File   int64 `json:"file"`
	// At is the time in the clip the frame was taken, in seconds; absent for
	// a picture.
	At *float64 `json:"at,omitempty"`
}

// Sheet is the answer of POST sheets.
type Sheet struct {
	File  File        `json:"file"`
	Cells []SheetCell `json:"cells"`
}

// SheetResult is the data of framy sheet: the sheet's path in --out, and
// what it shows. File has no link: the sheet is in Sheet.
type SheetResult struct {
	Sheet string `json:"sheet"`
	File  File   `json:"file"`
	// Cells say what each cell shows; a cell of a run's sheet names its
	// result.
	Cells []SheetCell `json:"cells"`
}

// OpenResult is the data of framy open: the page or the file, and whether
// the system's opener was launched on this machine; what it then shows is
// its own. Opened is false over SSH, without a display, with --no-browser,
// or when the system could not launch it (Why). File is the path as it was
// opened: resolved and absolute.
type OpenResult struct {
	Run    int64  `json:"run,omitempty"`
	URL    string `json:"url,omitempty"`
	File   string `json:"file,omitempty"`
	Opened bool   `json:"opened"`
	Why    string `json:"why,omitempty"`
}

// Capabilities holds provider-reported plan and feature access detected when
// a key was checked (ElevenLabs: subscription tier, Pro+ Image & Video Flows
// access, instant voice cloning, and current credit usage). A key that
// cannot read its subscription (a scoped one) leaves Tier empty and IVC nil:
// unknown, which is not the same as no.
type Capabilities struct {
	Tier         string `json:"tier,omitempty"`
	ImageVideo   bool   `json:"image_video,omitempty"`
	IVC          *bool  `json:"ivc,omitempty"`
	CreditsUsed  int    `json:"credits_used,omitempty"`
	CreditsLimit int    `json:"credits_limit,omitempty"`
}

// Connection is one key of the person's, with what framy's runs on it cost.
type Connection struct {
	Provider string `json:"provider"`
	// Region is the server region of a regional provider (Alibaba Token Plan
	// or ElevenLabs isolated data residency), absent for global endpoints.
	Region string `json:"region,omitempty"`
	Last4  string `json:"last4"`
	Status string `json:"status"`
	// SpentUSD is what framy's runs on the provider cost by the provider's
	// bills since this key was saved, and Spent30d the part of it in the
	// last 30 days. It is not what the provider reports for the key, which
	// counts its use elsewhere too.
	SpentUSD float64 `json:"spent_usd"`
	Spent30d float64 `json:"spent_30d_usd"`
	// LeftUSD is what the key may still spend before the provider refuses
	// it, as the provider tells the key itself: OpenRouter only, the lower
	// of the key's own limit left and its effective budget left (a
	// workspace's or a guardrail's included), read at most once a minute.
	// Absent when nothing bounds the key or OpenRouter could not be asked.
	// It is not the account's credit (docs/agents.md, Paying).
	LeftUSD *float64 `json:"left_usd,omitempty"`
	// Capabilities are plan and feature flags detected on the key
	// (ElevenLabs). Absent for providers without them.
	Capabilities *Capabilities `json:"capabilities,omitempty"`
}

// Status is GET status. What framy does not count where it runs is absent,
// never zero: the files without storage.
type Status struct {
	UserID      int64        `json:"user_id"`
	Name        string       `json:"name"`
	Connections []Connection `json:"connections"`
	Files       *int         `json:"files,omitempty"`
	Bytes       *int64       `json:"bytes,omitempty"`
	// Pay is the payer a run takes when it names none: auto.
	Pay string `json:"pay"`
}

// DeviceStart is the body of POST /auth/device.
type DeviceStart struct {
	Client string `json:"client"`
	Label  string `json:"label"`
}

// DeviceCode is the answer of POST /auth/device (RFC 8628, 3.2). DeviceCode
// is 32 random bytes in base64url.
type DeviceCode struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// DevicePoll is the body of POST /auth/device/token.
type DevicePoll struct {
	DeviceCode string `json:"device_code"`
}

// DeviceToken is the answer of POST /auth/device/token once approved.
// ExpiresIn is seconds from now; use moves it on, as a site session's.
type DeviceToken struct {
	Token     string `json:"token"`
	TokenType string `json:"token_type"`
	ExpiresIn int    `json:"expires_in"`
	UserID    int64  `json:"user_id"`
}

// DeviceRequest is GET /api/device/{user_code}: what the /link page shows
// before the person approves. Label and Client are what the device says of
// itself. Country is where the request came from, YourCountry where the
// person's browser is, both as CF-IPCountry says; the page warns when they
// differ.
type DeviceRequest struct {
	UserCode    string    `json:"user_code"`
	Label       string    `json:"label"`
	Client      string    `json:"client"`
	Country     string    `json:"country,omitempty"`
	YourCountry string    `json:"your_country,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Sessions is GET /api/sessions: the person's sessions on this stack, the
// last used first.
type Sessions struct {
	Sessions []Session `json:"sessions"`
}

// Session is one line of GET /api/sessions: the sessions of the person on
// this stack.
type Session struct {
	ID         string     `json:"id"`   // a uuid
	Kind       string     `json:"kind"` // site, miniapp, cli
	Label      string     `json:"label,omitempty"`
	Client     string     `json:"client,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  time.Time  `json:"expires_at"`
	Current    bool       `json:"current,omitempty"`
}
