// SPDX-License-Identifier: Apache-2.0

// Package agentapi is the wire contract between framy's agent API and the
// framy CLI (docs/agents.md). The server and the CLI both build on these
// types, so a change here is a change to docs/agents.md in the same work,
// and a released CLI reads what an older or newer server of the same API
// version writes: fields are added, never renamed or retyped, and a client
// ignores a field it does not know.
//
// The package holds types and names only. It imports nothing of the server,
// so the CLI can import it without the server's dependencies.
package agentapi

import "time"

// Version is the agent API's version, the v1 of PathPrefix. A change that
// an existing CLI would misread is a new version, served beside the old one
// for as long as Meta.MinCLI allows CLIs that speak it.
const Version = 1

// PathPrefix is where the agent API's routes live.
const PathPrefix = "/api/agent/v1/"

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
)

// Roles of the inputs of a run, each a flag of the CLI that takes a file.
const (
	RoleRef      = "ref"
	RoleStart    = "start"
	RoleEnd      = "end"
	RoleSource   = "source"
	RoleContinue = "continue"
)

// The effort ladder. A model takes a part of it.
var EffortLadder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// Payers of a run (docs/agents.md, Paying).
const (
	PayAuto       = "auto"
	PayFree       = "free"
	PayOpenRouter = "openrouter"
	PayOpenAI     = "openai"
	PayGemini     = "gemini"
)

// Kinds of a run and of a model.
const (
	KindImage = "image"
	KindVideo = "video"
)

// Kinds of an estimate, as the site's quote has them.
const (
	EstimateExact   = "exact"
	EstimateAbout   = "about"
	EstimateUpTo    = "up_to"
	EstimateFrom    = "from"
	EstimateUnknown = "unknown"
)

// Where a resolved field's value came from.
const (
	SetByYou     = "you"
	SetByDefault = "default"
	SetByInput   = "input"
	SetByPlan    = "free_plan"
)

// Error codes of the agent API and of device sign-in, beside the 45 codes
// the site's API already answers (internal/api). The four device codes
// follow RFC 8628.
const (
	ErrUnsupportedField = "unsupported_field" // the model has no such field; Error.Field, Error.SupportedBy
	ErrBadValue         = "bad_value"         // the model does not take the value; Error.Field, Error.Allowed
	ErrUnknownModel     = "unknown_model"     // no shown model has this id or short id
	ErrNoPayer          = "no_payer"          // no source the person has can pay for this run; Error.Sources
	ErrCLITooOld        = "cli_too_old"       // Meta.MinCLI is newer than the client
	ErrInspectFirst     = "inspect_first"     // CLI only: the model's current card was not shown on this machine

	ErrAuthorizationPending = "authorization_pending"
	ErrSlowDown             = "slow_down"
	ErrAccessDenied         = "access_denied"
	ErrExpiredToken         = "expired_token"
)

// Exit codes of the CLI (docs/agents.md, Output).
const (
	ExitOK          = 0
	ExitFailed      = 1
	ExitUsage       = 2
	ExitAuth        = 3
	ExitMoney       = 4
	ExitRefused     = 5
	ExitUnavailable = 6
	ExitWaitTimeout = 7
	ExitInspect     = 8
)

// Error is the body of every refusal: {"error": code, "message": …} and the
// fields the code names. Hint is the CLI's, never the server's.
type Error struct {
	Code    string `json:"error"`
	Message string `json:"message,omitempty"`
	// Field and Allowed with bad_value; Field and SupportedBy (model ids)
	// with unsupported_field; Sources with no_payer.
	Field       string   `json:"field,omitempty"`
	Allowed     []any    `json:"allowed,omitempty"`
	SupportedBy []string `json:"supported_by,omitempty"`
	Sources     []string `json:"sources,omitempty"`
	// Plan comes with price_changed: the plan at today's price, which the
	// CLI shows and does not run.
	Plan *Plan `json:"plan,omitempty"`
	// FreesAt comes with free_limit: when the next free slot opens.
	FreesAt *time.Time `json:"frees_at,omitempty"`
	// Interval comes with slow_down: the new polling interval in seconds.
	Interval int `json:"interval,omitempty"`
}

// Meta is GET meta.
type Meta struct {
	API int `json:"api"`
	// Server is the server's version; the CLI of the same version is the
	// one /cli/latest.json serves.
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
	// Unit names what a number counts, "seconds", "ms" or "times".
	Unit string `json:"unit,omitempty"`
}

// RoleDef is one role of the inputs, listed with the fields.
type RoleDef struct {
	Name    string   `json:"name"`
	Flag    string   `json:"flag"`
	Media   []string `json:"media"` // image, video, audio, run
	Meaning string   `json:"meaning"`
}

// Fields is GET fields.
type Fields struct {
	Fields []FieldDef `json:"fields"`
	Roles  []RoleDef  `json:"roles"`
}

// Estimate is a price with how far to trust it, in USD. Kind is one of the
// Estimate kinds; USD is the figure of exact, about and from, MaxUSD that of
// up_to. Amounts never round down.
type Estimate struct {
	Kind   string  `json:"kind"`
	USD    float64 `json:"usd,omitempty"`
	MaxUSD float64 `json:"max_usd,omitempty"`
	// Label is the figure as the person reads it: "about $0.04".
	Label string `json:"label"`
	// Discount is the share OpenRouter takes off the listed price, 0.4 for
	// 40%; ListUSD the listed price.
	Discount float64 `json:"discount,omitempty"`
	ListUSD  float64 `json:"list_usd,omitempty"`
}

// ModelSummary is one line of GET models.
type ModelSummary struct {
	ID      string   `json:"id"`
	ShortID string   `json:"short_id"`
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Maker   string   `json:"maker"`
	Note    string   `json:"note,omitempty"`
	Roles   []string `json:"roles"`
	Fields  []string `json:"fields"`
	// Price is the estimate at the defaults, from the cheapest source the
	// person can pay with, else from the cheapest offer.
	Price          *Estimate `json:"price,omitempty"`
	TypicalSeconds int       `json:"typical_seconds,omitempty"`
	Free           bool      `json:"free,omitempty"`
	// Payable says the person can pay for a run now: a free slot or a
	// connected key. Absent for nobody signed in.
	Payable    *bool  `json:"payable,omitempty"`
	Suggested  bool   `json:"suggested,omitempty"`
	Outdated   string `json:"outdated_by,omitempty"`
	Deprecated bool   `json:"deprecated,omitempty"`
	ShutsDown  string `json:"shuts_down,omitempty"`
	// CardVersion is a hash of the model's inputs, fields, values, defaults
	// and rules, not of its prices: it changes when what an agent must know
	// changes. The CLI's inspect gate keeps it, and can tell a changed card
	// from the list alone.
	CardVersion string `json:"card_version"`
}

// Models is GET models.
type Models struct {
	Models []ModelSummary `json:"models"`
}

// Card is GET models/{id}: everything an agent needs to run one model. Its
// Inputs and Fields replace the summary's lists of names under the same
// JSON keys.
type Card struct {
	ModelSummary
	Description string `json:"description,omitempty"`
	Successor   string `json:"successor,omitempty"`
	// Pay lists every source: the free allowance, and each provider with an
	// offer of the model, connected or not.
	Pay    []PaySource `json:"pay"`
	Inputs []CardInput `json:"inputs"`
	Fields []CardField `json:"fields"`
	// Rules are sentences that hold between inputs and fields, made from
	// the catalog's data: "With --ref, --duration is 8."
	Rules []string `json:"rules,omitempty"`
	// Unmapped are parameters of the model's offers the vocabulary does not
	// map yet, by the provider's name; a run cannot set them.
	Unmapped []string `json:"unmapped,omitempty"`
	Example  string   `json:"example"`
}

// PaySource is one way to pay for a model.
type PaySource struct {
	Source    string `json:"source"` // free, openrouter, openai, gemini
	Offer     string `json:"offer,omitempty"`
	Connected bool   `json:"connected"`
	Last4     string `json:"last4,omitempty"`
	// Status is the connection's status (valid, verified, needs_billing,
	// needs_verification, no_credits, invalid).
	Status string `json:"status,omitempty"`
	// Locks are the fields a free plan fixes, and their values.
	Locks map[string]any `json:"locks,omitempty"`
	// Only lists fields only this source's offer has.
	Only []string `json:"only,omitempty"`
}

// CardInput is one role a model takes.
type CardInput struct {
	Role     string   `json:"role"`
	Media    []string `json:"media"`
	Min      int      `json:"min"`
	Max      int      `json:"max"`
	MinSecs  float64  `json:"min_seconds,omitempty"`
	MaxSecs  float64  `json:"max_seconds,omitempty"`
	MaxBytes int64    `json:"max_bytes,omitempty"`
	Note     string   `json:"note,omitempty"`
}

// CardField is one field a model has.
type CardField struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Values []any    `json:"values,omitempty"`
	Min    *float64 `json:"min,omitempty"`
	Max    *float64 `json:"max,omitempty"`
	// Default is the value a run that leaves the field gets, and
	// DefaultFrom says why: "default", or "input" for aspect from a file.
	Default     any    `json:"default,omitempty"`
	DefaultFrom string `json:"default_from,omitempty"`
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
}

// Input is one file of a run: a file id of the person's (an upload or a
// result) in a role.
type Input struct {
	Role string `json:"role"`
	File int64  `json:"file"`
}

// RunRequest is the body of POST quote and POST runs. The server turns it
// into the composer's own request; from there it is the same job.
type RunRequest struct {
	Kind   string `json:"kind"`
	Model  string `json:"model"` // id or short id
	Prompt string `json:"prompt"`
	Pay    string `json:"pay,omitempty"` // auto when empty
	// Fields are the vocabulary's, by name. count is one of them.
	Fields map[string]any `json:"fields,omitempty"`
	Inputs []Input        `json:"inputs,omitempty"`
	// Continue is a run of the person's whose video this run goes on from.
	Continue int64 `json:"continue,omitempty"`
	// Deliver sends the results to the person's Telegram DM as well.
	Deliver bool `json:"deliver,omitempty"`
	// ShownUSD is the plan's figure the agent saw; a run on a key needs it
	// (docs/agents.md, Paying). Ignored by quote.
	ShownUSD *float64 `json:"shown_usd,omitempty"`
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
	// FreeLeft and FreeLimit are the free slots of the run's kind left and
	// in all, after this run; FreesAt when the next one opens.
	FreeLeft  *int       `json:"free_left,omitempty"`
	FreeLimit int        `json:"free_limit,omitempty"`
	FreesAt   *time.Time `json:"frees_at,omitempty"`
	// Why is one sentence on why auto chose this source.
	Why string `json:"why,omitempty"`
}

// ResolvedField is one field of a plan or a run, with where its value came
// from.
type ResolvedField struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
	SetBy string `json:"set_by"`
}

// Plan is what a run would be: the answer of POST quote, and the plan of a
// run.
type Plan struct {
	Model    string          `json:"model"`
	Kind     string          `json:"kind"`
	Payer    Payer           `json:"payer"`
	Fields   []ResolvedField `json:"fields"`
	Unused   []string        `json:"unused,omitempty"`
	Inputs   []Input         `json:"inputs,omitempty"`
	Estimate Estimate        `json:"estimate"`
	// Jobs is how many jobs the run becomes: 1, or count where the model
	// makes one result per call.
	Jobs int `json:"jobs"`
	// Refusal is why the run would be refused now, when it would; the plan
	// is still given so the agent sees what to change.
	Refusal *Error `json:"refusal,omitempty"`
	// CardVersion is the model's card version this plan was made against.
	CardVersion string `json:"card_version"`
}

// Quote is the answer of POST quote.
type Quote struct {
	Plan Plan `json:"plan"`
	// Compare is the same run on each model asked, in the order asked.
	Compare []Plan `json:"compare,omitempty"`
}

// Statuses of a run, the jobs' own.
const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusDone      = "done"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusExpired   = "expired"
)

// File is a result, an input or a sheet: a file of the person's.
type File struct {
	ID          int64   `json:"id"`
	ContentType string  `json:"content_type"`
	Bytes       int64   `json:"bytes"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	Seconds     float64 `json:"seconds,omitempty"`
	// URL is a presigned link for the owner, good for minutes.
	URL string `json:"url,omitempty"`
}

// Charge is what a run cost and who paid, once the provider said.
type Charge struct {
	Source string  `json:"source"`
	Last4  string  `json:"last4,omitempty"`
	USD    float64 `json:"usd"`
	Label  string  `json:"label"`
	// Free says the free allowance paid; USD is then framy's cost, not the
	// person's.
	Free bool `json:"free,omitempty"`
}

// Run is a run as GET runs/{id} and POST runs give it. A run of several
// jobs (count on a model with one result per call) is one Run per job,
// sharing Batch.
type Run struct {
	ID      int64      `json:"id"`
	Batch   string     `json:"batch,omitempty"`
	Status  string     `json:"status"`
	Seq     int64      `json:"seq"`
	Request RunRequest `json:"request"`
	Plan    *Plan      `json:"plan,omitempty"`
	Results []File     `json:"results,omitempty"`
	Joined  *File      `json:"joined,omitempty"`
	Charge  *Charge    `json:"charge,omitempty"`
	// Error is why the run failed: Code is the job's error class.
	Error *Error `json:"error,omitempty"`
	// URL is the run's page on the site, /r/<id>.
	URL            string     `json:"url"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	TypicalSeconds int        `json:"typical_seconds,omitempty"`
}

// Runs is the answer of POST runs and GET runs.
type Runs struct {
	Runs []Run `json:"runs"`
}

// Event is one line of GET events: a run's new state. A stream sends
// "event: run" with a Run as data, and ": ping" comments between.
type Event struct {
	Run Run `json:"run"`
}

// Densities of a sheet: the long side of a cell.
const (
	DensityLow  = "low"  // 192 px
	DensityMid  = "mid"  // 320 px
	DensityHigh = "high" // 512 px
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
	N    int   `json:"n"`
	File int64 `json:"file"`
	// At is the time in the clip the frame was taken, in seconds; absent for
	// a picture.
	At *float64 `json:"at,omitempty"`
}

// Sheet is the answer of POST sheets.
type Sheet struct {
	File  File        `json:"file"`
	Cells []SheetCell `json:"cells"`
}

// Meter is one free window.
type Meter struct {
	Used          int        `json:"used"`
	Limit         int        `json:"limit"`
	Left          int        `json:"left"`
	WindowSeconds int64      `json:"window_seconds"`
	FreesAt       *time.Time `json:"frees_at,omitempty"`
}

// Connection is one key of the person's, with what framy's runs on it cost.
type Connection struct {
	Provider string  `json:"provider"`
	Last4    string  `json:"last4"`
	Status   string  `json:"status"`
	SpentUSD float64 `json:"spent_usd"`
	Spent30d float64 `json:"spent_30d_usd"`
	// LeftUSD is what the provider says is left on the key: OpenRouter only.
	LeftUSD *float64 `json:"left_usd,omitempty"`
}

// Status is GET status.
type Status struct {
	UserID      int64        `json:"user_id"`
	Name        string       `json:"name"`
	FreeImages  Meter        `json:"free_images"`
	FreeVideos  Meter        `json:"free_videos"`
	Connections []Connection `json:"connections"`
	Files       int          `json:"files"`
	Bytes       int64        `json:"bytes"`
	// Pay is the payer a run takes when it names none: auto.
	Pay string `json:"pay"`
}

// DeviceStart is the body of POST /auth/device.
type DeviceStart struct {
	Client string `json:"client"`
	Label  string `json:"label"`
}

// DeviceCode is the answer of POST /auth/device (RFC 8628, 3.2).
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
type DeviceToken struct {
	Token     string `json:"token"`
	TokenType string `json:"token_type"`
	ExpiresIn int    `json:"expires_in"`
	UserID    int64  `json:"user_id"`
}

// Session is one line of GET /api/sessions.
type Session struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"` // site, miniapp, cli
	Label      string     `json:"label,omitempty"`
	Client     string     `json:"client,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  time.Time  `json:"expires_at"`
	Current    bool       `json:"current,omitempty"`
}
