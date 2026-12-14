// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

// Uploads (docs/agents.md, The agent API): a run takes files of the
// person's by id, so each local input goes up first, on the routes the
// site uses:
//
//   - a picture is the raw body of POST /api/uploads;
//   - a clip or a sound gets a presigned link from POST
//     /api/videos/uploads, goes into the bucket by a PUT of exactly its
//     length, and is taken by framy as a task (POST /api/videos) the CLI
//     follows (GET /api/videos/{task}) until it is a file.
//
// Uploads come after the quote and the inspect gate, so nothing goes up
// for a run that is refused before it starts. The same local path given
// twice goes up once.

// uploadedFile is a file framy keeps: the answer of POST /api/uploads, and
// the file of a clip's task.
type uploadedFile struct {
	ID          int64   `json:"id"`
	ContentType string  `json:"content_type"`
	Bytes       int64   `json:"bytes"`
	Seconds     float64 `json:"seconds,omitempty"`
}

// clipUpload is the answer of POST /api/videos/uploads: where to put one
// clip of the size asked.
type clipUpload struct {
	Token      string  `json:"token"`
	URL        string  `json:"url"`
	MaxBytes   int64   `json:"max_bytes"`
	MaxSeconds float64 `json:"max_seconds"`
}

// clipTask is a clip framy is taking: POST /api/videos and GET
// /api/videos/{task}.
type clipTask struct {
	Task   string        `json:"task"`
	Status string        `json:"status"`
	File   *uploadedFile `json:"file,omitempty"`
}

// taskID is what a clip's task id may be.
var taskID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// The statuses of a clip's task.
const (
	taskDone = "done"
)

// The pauses between the asks about a clip's task, as the site's: the
// first few short, then longer.
const (
	taskPollFirst = 700 * time.Millisecond
	taskPollThen  = 1500 * time.Millisecond
	taskPollQuick = 5
	// busyPause is the least wait after busy, when Retry-After says less.
	busyPause = 2 * time.Second
)

// uploads are the files a command uploaded, by the path as the command
// line gave it.
type uploads map[string]int64

// uploadInputs gives the inputs of a run by file id, in the order of the
// flags: a file id as it is, a local file uploaded. metas are the inputs
// of the quote, one per file, with what each local file is.
func (x *Exec) uploadInputs(ctx context.Context, c *client.Client, files []inputFile, metas []agentapi.Input) ([]agentapi.Input, uploads, error) {
	out := make([]agentapi.Input, 0, len(files))
	done := uploads{}
	// Several runs of one command share what went up.
	if x.upped == nil {
		x.upped = map[string]int64{}
	}
	byAbs := x.upped
	for i, in := range files {
		if in.Path == "" {
			out = append(out, agentapi.Input{Role: in.Role, File: in.File})
			continue
		}
		abs, err := filepath.Abs(in.Path)
		if err != nil {
			abs = in.Path
		}
		id, ok := byAbs[abs]
		if !ok {
			var m agentapi.FileMeta
			if i < len(metas) && metas[i].Meta != nil {
				m = *metas[i].Meta
			} else if m, err = readInput(in); err != nil {
				return nil, done, err
			}
			id, err = x.upload(ctx, c, in, m)
			if err != nil {
				return nil, done, err
			}
			byAbs[abs] = id
		}
		done[in.Path] = id
		out = append(out, agentapi.Input{Role: in.Role, File: id})
	}
	return out, done, nil
}

// upload puts one local file up and gives its id.
func (x *Exec) upload(ctx context.Context, c *client.Client, in inputFile, m agentapi.FileMeta) (int64, error) {
	x.Out.progress(fmt.Sprintf("uploading %s (%s, %s)", in.Path, m.ContentType, bytesText(m.Bytes)))
	var id int64
	var err error
	if strings.HasPrefix(m.ContentType, "image/") {
		id, err = x.uploadPicture(ctx, c, in, m)
	} else {
		id, err = x.uploadClip(ctx, c, in, m)
	}
	if err != nil {
		return 0, x.inputFailure(in, err)
	}
	return id, nil
}

// uploadPicture is POST /api/uploads with the picture as the body. It is
// not sent again after a lost answer: it is not a request the contract
// counts as safe to repeat.
func (x *Exec) uploadPicture(ctx context.Context, c *client.Client, in inputFile, m agentapi.FileMeta) (int64, error) {
	var f uploadedFile
	err := c.Do(ctx, client.Request{
		Method: http.MethodPost, Path: "/api/uploads", Auth: client.Bearer,
		Content: fileContent(in.Path, m), Timeout: timeLeft(ctx),
	}, &f)
	if err != nil {
		return 0, err
	}
	if f.ID <= 0 {
		return 0, fail(agentapi.ErrBadResponse, "POST /api/uploads gave no file id")
	}
	return f.ID, nil
}

// uploadClip puts a clip or a sound into the bucket by its presigned link
// and follows framy taking it.
func (x *Exec) uploadClip(ctx context.Context, c *client.Client, in inputFile, m agentapi.FileMeta) (int64, error) {
	var up clipUpload
	err := c.Do(ctx, client.Request{
		Method: http.MethodPost, Path: "/api/videos/uploads", Auth: client.Bearer,
		Body: map[string]int64{"bytes": m.Bytes},
	}, &up)
	if err != nil {
		return 0, err
	}
	if up.Token == "" || up.URL == "" {
		return 0, fail(agentapi.ErrBadResponse, "POST /api/videos/uploads gave no link to put the file")
	}
	// The link is the bucket's: it gets no token, and its answers are not
	// framy's.
	err = c.Do(ctx, client.Request{
		Method: http.MethodPut, Path: up.URL, Auth: client.Anonymous,
		Content: fileContent(in.Path, m), Timeout: timeLeft(ctx),
	}, nil)
	if err != nil {
		return 0, bucketFailure(err, "the upload of the file into framy's storage")
	}
	for again := true; ; again = false {
		file, err := x.takeClip(ctx, c, up.Token)
		// A task framy forgot (it restarted) is started again from the
		// clip, which stays in the bucket until it is taken.
		if again && client.IsCode(err, agentapi.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		return file.ID, nil
	}
}

// takeClip asks framy to take the clip put under token, waiting out busy,
// and follows the task until it ends.
func (x *Exec) takeClip(ctx context.Context, c *client.Client, token string) (*uploadedFile, error) {
	var t clipTask
	for {
		// The same request again is the same task, so it may be sent
		// again after a lost answer.
		err := c.Do(ctx, client.Request{
			Method: http.MethodPost, Path: "/api/videos", Auth: client.Bearer,
			Body: map[string]string{"upload": token}, Idempotent: true,
		}, &t)
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code == agentapi.ErrBusy {
			if err := x.Env.Sleep(ctx, max(ce.RetryAfter, busyPause)); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	if !taskID.MatchString(t.Task) {
		// The task goes into the path of a request with the token, which
		// must stay on CLIRoutes: no slash, no dot segment.
		return nil, fail(agentapi.ErrBadResponse, "POST /api/videos gave the task %q, which is not a task's id", t.Task)
	}
	for n := 0; ; n++ {
		if t.Status == taskDone {
			if t.File == nil || t.File.ID <= 0 {
				return nil, fail(agentapi.ErrBadResponse, "the task of the clip ended with no file")
			}
			return t.File, nil
		}
		pause := taskPollThen
		if n < taskPollQuick {
			pause = taskPollFirst
		}
		if err := x.Env.Sleep(ctx, pause); err != nil {
			return nil, err
		}
		// A task that failed answers its error with its status.
		task := t.Task
		if err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: "/api/videos/" + url.PathEscape(task), Auth: client.Bearer}, &t); err != nil {
			return nil, err
		}
		t.Task = task
	}
}

// fileContent is a local file as a request's body: opened afresh for each
// attempt, and refused when its size changed since framy read it.
func fileContent(path string, m agentapi.FileMeta) *client.Content {
	return &client.Content{
		Type:   m.ContentType,
		Length: m.Bytes,
		Open: func() (io.ReadCloser, error) {
			f, err := os.Open(path)
			if err != nil {
				return nil, err
			}
			info, err := f.Stat()
			if err == nil && info.Size() != m.Bytes {
				err = fmt.Errorf("%s changed while framy read it: it was %d bytes and is %d", path, m.Bytes, info.Size())
			}
			if err != nil {
				f.Close()
				return nil, err
			}
			return f, nil
		},
	}
}

// timeLeft is the time the command has left, for a request that sends a
// file and may outlast a minute; 0, a minute, when the command has no
// deadline.
func timeLeft(ctx context.Context) time.Duration {
	if dl, ok := ctx.Deadline(); ok {
		if d := time.Until(dl); d > 0 {
			return d
		}
	}
	return 0
}

// inputFailure says which input a failure was about.
func (x *Exec) inputFailure(in inputFile, err error) error {
	f := x.failure(err)
	f.Message = fmt.Sprintf("--%s %s: %s", in.Role, in.Path, f.Message)
	if f.Field == "" {
		f.Field = in.Role
	}
	return f
}

// bucketFailure is a request to the bucket that failed: no answer is the
// network's, and any answer of the bucket that is not a 2xx is
// storage_unavailable, since its codes are not framy's and a new link
// (the same command again) is what helps.
func bucketFailure(err error, what string) error {
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Status == 0 {
		return err
	}
	return fail(agentapi.ErrStorageUnavailable, "%s failed: the storage answered %d %s", what, ce.Status, http.StatusText(ce.Status))
}
