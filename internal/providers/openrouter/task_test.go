// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

const sourceClip = "https://files.example/c.mp4?X-Amz-Signature=sigC"

func inVideo(link string) jobs.Input { return jobs.Input{ContentType: "video/mp4", URL: link} }

// taskJob is a run on model, which takes the tasks given, with the settings
// and the files given.
func taskJob(model string, tasks []any, settings map[string]any, inputs ...jobs.Input) jobs.Job {
	of := catalog.Offer{
		ID: catalog.OfferID(catalog.OpenRouter, model), ModelID: model, Provider: catalog.OpenRouter,
		ProviderModelID: model, Kind: catalog.Video,
		Params: map[string]catalog.Param{
			"duration":       {Type: catalog.Enum, Values: []any{2.0, 5.0, 6.0, 8.0}},
			"resolution":     {Type: catalog.Enum, Values: []any{"480p", "720p"}},
			"aspect_ratio":   {Type: catalog.Enum, Values: []any{"16:9", "9:16"}},
			"generate_audio": {Type: catalog.Boolean},
			"frame_images":   {Type: catalog.Enum, Values: []any{"first_frame"}},
		},
	}
	if tasks != nil {
		of.Params["task"] = catalog.Param{Type: catalog.Enum, Values: tasks}
	}
	return jobs.Job{
		ID: 7, UserID: 1001, OfferID: of.ID, ModelID: model, Provider: of.Provider, Kind: catalog.Video,
		Prompt: "give the fox a scarf", Settings: settings, Offer: of, Inputs: inputs,
	}
}

var allTasks = []any{"generate", "edit", "extend"}

func TestTheTaskGoesWhereItIsNamedOrTheModelTakesOnlyOne(t *testing.T) {
	for _, tc := range []struct {
		name     string
		model    string
		tasks    []any
		settings map[string]any
		inputs   []jobs.Input
		want     string // the task sent, "" for none
	}{
		{name: "no task named: the model's earlier behaviour", model: "alibaba/happywan", tasks: allTasks, inputs: []jobs.Input{inVideo(sourceClip)}},
		{name: "a model that takes no task", model: "minimax/hailuo-3", inputs: []jobs.Input{inVideo(sourceClip)}},
		{name: "an edit named", model: "alibaba/happywan", tasks: allTasks, settings: map[string]any{"task": "edit"}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "edit"},
		{name: "an extension of a previous job", model: "alibaba/happywan", tasks: allTasks, settings: map[string]any{"task": "extend", "previous_job_id": "gen-vid-1789493115-a1B2c3D4e5F6g7H8i9J0"}, want: "extend"},
		{name: "generate with a video as a reference", model: "alibaba/happywan", tasks: allTasks, settings: map[string]any{"task": "generate"}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "generate"},
		{name: "the one task of FLUX Video Edit", model: "black-forest-labs/flux-video-edit", tasks: []any{"edit"}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "edit"},
		{name: "xAI's edit with no settings of its own", model: "x-ai/grok-imagine-video", tasks: allTasks, settings: map[string]any{"task": "edit"}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "edit"},
		{name: "xAI's extension with its length", model: "x-ai/grok-imagine-video", tasks: allTasks, settings: map[string]any{"task": "extend", "duration": 6.0}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "extend"},
		{name: "Omni edits an attached video for a length", model: "google/gemini-omni-1.2-flash", tasks: allTasks, settings: map[string]any{"task": "edit", "duration": 5.0}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "edit"},
		{name: "Omni extends a previous job", model: "google/gemini-omni-1.2-flash", tasks: allTasks, settings: map[string]any{"task": "extend", "previous_job_id": "gen-vid-1789493115-a1B2c3D4e5F6g7H8i9J0"}, want: "extend"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := videoRequest(taskJob(tc.model, tc.tasks, tc.settings, tc.inputs...), "")
			if err != nil {
				t.Fatal(err)
			}
			got, _ := body["task"].(string)
			if got != tc.want {
				t.Errorf("task %q, want %q; body %s", got, tc.want, bodyJSON(t, body))
			}
		})
	}
}

func TestATaskThatCannotBeRightIsRefusedBeforeItIsSent(t *testing.T) {
	const prev = "gen-vid-1789493115-a1B2c3D4e5F6g7H8i9J0"
	for _, tc := range []struct {
		name     string
		model    string
		tasks    []any
		settings map[string]any
		inputs   []jobs.Input
		want     string
	}{
		{name: "a task the model does not take", model: "minimax/hailuo-3", settings: map[string]any{"task": "edit"}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "task is not a setting"},
		{name: "a task outside the model's", model: "black-forest-labs/flux-video-edit", tasks: []any{"edit"}, settings: map[string]any{"task": "extend"}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "task=extend"},
		{name: "an edit with nothing to edit", model: "alibaba/happywan", tasks: allTasks, settings: map[string]any{"task": "edit"}, want: "needs the video it works on"},
		{name: "an edit of a picture", model: "alibaba/happywan", tasks: allTasks, settings: map[string]any{"task": "edit"}, inputs: []jobs.Input{inImage(linkA)}, want: "needs the video it works on"},
		{name: "an edit of two videos", model: "alibaba/happywan", tasks: allTasks, settings: map[string]any{"task": "edit"}, inputs: []jobs.Input{inVideo(sourceClip), inVideo(sourceClip)}, want: "has 2"},
		{name: "a previous job and a video", model: "alibaba/happywan", tasks: allTasks, settings: map[string]any{"task": "extend", "previous_job_id": prev}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "not both"},
		{name: "generate from a previous job", model: "alibaba/happywan", tasks: allTasks, settings: map[string]any{"task": "generate", "previous_job_id": prev}, want: "makes a new one"},
		{name: "Omni edits no previous job", model: "google/gemini-omni-1.2-flash", tasks: allTasks, settings: map[string]any{"task": "edit", "previous_job_id": prev}, want: "only extends"},
		{name: "Omni's edit without a length", model: "google/gemini-omni-1.2-flash", tasks: allTasks, settings: map[string]any{"task": "edit"}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "needs the duration"},
		{name: "xAI's edit with a resolution", model: "x-ai/grok-imagine-video", tasks: allTasks, settings: map[string]any{"task": "edit", "resolution": "720p"}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "resolution is not sent"},
		{name: "xAI's extension with sound", model: "x-ai/grok-imagine-video", tasks: allTasks, settings: map[string]any{"task": "extend", "generate_audio": true}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "generate_audio is not sent"},
		{name: "xAI's edit with a length", model: "x-ai/grok-imagine-video", tasks: allTasks, settings: map[string]any{"task": "edit", "duration": 5.0}, inputs: []jobs.Input{inVideo(sourceClip)}, want: "keeps the source's length"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := videoRequest(taskJob(tc.model, tc.tasks, tc.settings, tc.inputs...), "")
			pe := classOf(t, err)
			if pe.Class != jobs.Invalid || !strings.Contains(pe.Error(), tc.want) {
				t.Errorf("class %s, error %q; want a refusal mentioning %q", pe.Class, pe.Error(), tc.want)
			}
		})
	}
}

// status_detail and progress come with a job still running, as OpenRouter's
// OpenAPI describes them on 8 December 2026.
func TestARunningJobSaysItsStepAndPercent(t *testing.T) {
	pct := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		name  string
		job   videoJob
		stage string
		pct   *float64
	}{
		{name: "nothing said", job: videoJob{Status: videoPending}},
		{name: "queued at the provider", job: videoJob{Status: videoPending, StatusDetail: "queued_at_provider"}, stage: stageQueued},
		{name: "generating, a fraction done", job: videoJob{Status: videoInProgress, StatusDetail: "generating", Progress: pct(42.5)}, stage: stageGenerating, pct: pct(42.5)},
		{name: "finalizing drops the percent", job: videoJob{Status: videoInProgress, StatusDetail: "finalizing", Progress: pct(100)}, stage: stageFinalizing},
		{name: "a percent without a step", job: videoJob{Status: videoInProgress, Progress: pct(10)}, pct: pct(10)},
		{name: "a percent out of range", job: videoJob{Status: videoInProgress, StatusDetail: "generating", Progress: pct(140)}, stage: stageGenerating},
		{name: "a step framy does not know", job: videoJob{Status: videoInProgress, StatusDetail: "rendering"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.job.progress()
			if got.Stage != tc.stage || (got.Percent == nil) != (tc.pct == nil) || got.Percent != nil && *got.Percent != *tc.pct {
				t.Errorf("progress %q %v, want %q %v", got.Stage, deref(got.Percent), tc.stage, deref(tc.pct))
			}
		})
	}
}
