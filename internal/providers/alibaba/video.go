// SPDX-License-Identifier: Apache-2.0
package alibaba

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// DashScope async task statuses.
const (
	taskPending   = "PENDING"
	taskRunning   = "RUNNING"
	taskSucceeded = "SUCCEEDED"
	taskFailed    = "FAILED"
	taskCanceled  = "CANCELED"
	taskUnknown   = "UNKNOWN"
)

// taskIDPattern validates DashScope task ids before putting them in a path.
var taskIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$`)

type taskSubmitAnswer struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Output  struct {
		TaskID     string `json:"task_id"`
		TaskStatus string `json:"task_status"`
	} `json:"output"`
}

type taskPollAnswer struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Output  struct {
		TaskID     string `json:"task_id"`
		TaskStatus string `json:"task_status"`
		VideoURL   string `json:"video_url"`
		Code       string `json:"code"`
		Message    string `json:"message"`
	} `json:"output"`
	Usage *videoUsage `json:"usage"`
}

type videoUsage struct {
	Duration            float64 `json:"duration"`
	OutputVideoDuration float64 `json:"output_video_duration"`
	InputVideoDuration  float64 `json:"input_video_duration"`
	SR                  int     `json:"SR"`
}

// startVideo submits an async video generation job.
func (p *Provider) startVideo(ctx context.Context, base, key string, c call) (jobs.Submission, error) {
	resp, err := p.send(ctx, base, key, http.MethodPost, c.path, c.body, true)
	if err != nil {
		return jobs.Submission{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxSmall))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return jobs.Submission{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	if err != nil {
		return jobs.Submission{}, readError(ctx, err, maxSmall)
	}
	var ans taskSubmitAnswer
	if err := json.Unmarshal(data, &ans); err != nil {
		return jobs.Submission{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the answer to the video request cannot be read; the run may have been submitted")}
	}
	if ans.Code != "" {
		return jobs.Submission{}, apiBodyError(resp.StatusCode, ans.Code, ans.Message, key)
	}
	if !taskIDPattern.MatchString(ans.Output.TaskID) {
		return jobs.Submission{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the answer to the video request has no task id; the run may have been submitted")}
	}
	return jobs.Submission{ProviderJobID: ans.Output.TaskID}, nil
}

// pollVideo queries GET /api/v1/tasks/{task_id}. Costs nothing.
func (p *Provider) pollVideo(ctx context.Context, j jobs.Job) (jobs.Outcome, error) {
	if !taskIDPattern.MatchString(j.ProviderJobID) {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.Internal, Err: errors.New("the job has no usable Alibaba task id")}
	}
	key, base, err := p.creds(ctx, j)
	if err != nil {
		return jobs.Outcome{}, err
	}
	resp, err := p.send(ctx, base, key, http.MethodGet, taskPath+url.PathEscape(j.ProviderJobID), nil, false)
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxSmall))
	switch {
	case resp.StatusCode != http.StatusOK:
		pe := statusError(resp.StatusCode, resp.Header, data, key)
		if pe.Class == jobs.Refused || pe.Class == jobs.Moderation {
			return jobs.Outcome{}, fmt.Errorf("poll the video: %w", pe.Err)
		}
		return jobs.Outcome{}, pe
	case err != nil:
		return jobs.Outcome{}, readError(ctx, err, maxSmall)
	}
	var ans taskPollAnswer
	if err := json.Unmarshal(data, &ans); err != nil {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the video's status cannot be read")}
	}
	if ans.Code != "" {
		return jobs.Outcome{}, apiBodyError(resp.StatusCode, ans.Code, ans.Message, key)
	}
	return videoOutcome(ans, j.Settings, j.Offer, key), nil
}

func videoOutcome(ans taskPollAnswer, settings map[string]any, of catalog.Offer, key string) jobs.Outcome {
	switch strings.ToUpper(ans.Output.TaskStatus) {
	case taskSucceeded:
		cost := videoCost(ans.Usage, settings, of)
		u, ok := safeAlibabaURL(ans.Output.VideoURL)
		if !ok {
			return jobs.Outcome{
				CostUSD: cost,
				Err:     &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("Alibaba finished the video without a usable link")},
			}
		}
		return jobs.Outcome{
			Results: []jobs.Result{{ContentType: "video/mp4", URL: u}},
			CostUSD: cost,
		}
	case taskFailed, taskCanceled:
		return jobs.Outcome{Err: taskError(ans.Output.Code, ans.Output.Message, key)}
	case taskUnknown:
		return jobs.Outcome{Err: &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("Alibaba no longer has this video task (expired or unknown)")}}
	case taskPending, taskRunning, "":
		return jobs.Outcome{Running: true}
	default:
		// Unknown task state: keep polling until the queue's deadline.
		return jobs.Outcome{Running: true}
	}
}

// videoCost is the reference USD cost of a finished video: the seconds
// DashScope reports times the offer's own duration_seconds_<res> SKU
// (catalog/alibaba.yaml), so the rate after the run is the one the estimate
// used. The tier is the SR DashScope reports, else the resolution asked for,
// else 720p. Wan 3.0, Wan 3.0 Prime and HappyWan bill the input video's
// seconds beside the output's; HappyHorse 1.1 bills the output only
// (Alibaba's model pricing, 7 December 2026). With no SKU for the tier the
// cost stays unknown rather than guessed.
func videoCost(u *videoUsage, settings map[string]any, of catalog.Offer) *float64 {
	if u == nil {
		return nil
	}
	total := u.OutputVideoDuration
	if total <= 0 {
		total = u.Duration
	}
	if of.ProviderModelID != modelHappyHorse11 {
		total += u.InputVideoDuration
	}
	if total <= 0 {
		return nil
	}
	tier := "720p"
	switch {
	case u.SR > 0 && u.SR <= 480:
		tier = "480p"
	case u.SR > 0 && u.SR <= 720:
		tier = "720p"
	case u.SR > 720:
		tier = "1080p"
	default:
		if r, ok := settings["resolution"].(string); ok && r != "" {
			tier = strings.ToLower(r)
		}
	}
	rate, ok := skuRate(of, "duration_seconds_"+tier)
	if !ok {
		return nil
	}
	usd := total * rate
	return &usd
}

func skuRate(of catalog.Offer, name string) (float64, bool) {
	for _, r := range of.Routes {
		if v, ok := r.SKUs[name]; ok {
			f, err := strconv.ParseFloat(v, 64)
			return f, err == nil && f >= 0
		}
	}
	return 0, false
}
