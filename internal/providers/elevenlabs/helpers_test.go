// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/jobs"
)

const testKey = "sk_0123456789abcdef0123456789abcdef0123456789abcdef"

func offerOf(t *testing.T, model string) catalog.Offer {
	t.Helper()
	snap, _ := catalogtest.Built(t)
	for _, m := range snap.Models {
		for _, of := range m.Offers {
			if of.ID == "elevenlabs:"+model {
				return of
			}
		}
	}
	t.Fatalf("offer elevenlabs:%s not found in the built catalog", model)
	return catalog.Offer{}
}

// jobOf is a job of the offer of model, with the kind its model has.
func jobOf(t *testing.T, model string, kind catalog.Kind, prompt string, settings map[string]any, inputs ...jobs.Input) jobs.Job {
	t.Helper()
	of := offerOf(t, model)
	return jobs.Job{
		ID: 1, UserID: 7, Provider: catalog.ElevenLabs, Kind: kind, OfferID: of.ID, ModelID: of.ModelID,
		Offer: of, Prompt: prompt, Settings: settings, Inputs: inputs,
	}
}

// consent is the person's word for a voice among a run's files.
func consent(j jobs.Job) jobs.Job {
	j.Consent = &jobs.Consent{By: j.UserID, Version: "test"}
	return j
}

func dataInput(contentType string, data []byte) jobs.Input {
	return jobs.Input{ContentType: contentType, URL: "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data), Bytes: int64(len(data))}
}

// seen is one request the fake ElevenLabs got.
type seen struct {
	Method, Path, Query string
	Header              http.Header
	Body                []byte
}

func (s seen) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(s.Body, &m); err != nil {
		t.Fatalf("%s %s: the body is not JSON: %v\n%s", s.Method, s.Path, err, s.Body)
	}
	return m
}

// form reads a multipart body: its text fields (repeated ones in order) and
// its file.
func (s seen) form(t *testing.T) (fields map[string][]string, fileField, fileName, fileType string, file []byte) {
	t.Helper()
	mt, params, err := mime.ParseMediaType(s.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		t.Fatalf("%s %s: content type %q", s.Method, s.Path, s.Header.Get("Content-Type"))
	}
	mr := multipart.NewReader(strings.NewReader(string(s.Body)), params["boundary"])
	fields = map[string][]string{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("multipart: %v", err)
		}
		data, _ := io.ReadAll(part)
		if part.FileName() != "" {
			fileField, fileName, fileType, file = part.FormName(), part.FileName(), part.Header.Get("Content-Type"), data
			continue
		}
		fields[part.FormName()] = append(fields[part.FormName()], string(data))
	}
}

// reply is what the fake answers with.
type reply struct {
	status      int
	contentType string
	body        []byte
	header      map[string]string
}

func jsonReply(status int, body string) reply {
	return reply{status: status, contentType: "application/json", body: []byte(body)}
}

func audioReply(data string) reply {
	return reply{status: 200, contentType: "audio/mpeg", body: []byte(data)}
}

type fake struct {
	*httptest.Server
	mu    sync.Mutex
	calls []seen
}

// serve starts a fake ElevenLabs over TLS (the person's files are fetched
// from it too, as from presigned links) answering every request with handle.
func serve(t *testing.T, handle func(s seen) reply) *fake {
	t.Helper()
	f := &fake{}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s := seen{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body}
		f.mu.Lock()
		f.calls = append(f.calls, s)
		f.mu.Unlock()
		rep := handle(s)
		if rep.contentType != "" {
			w.Header().Set("Content-Type", rep.contentType)
		}
		for k, v := range rep.header {
			w.Header().Set(k, v)
		}
		if rep.status == 0 {
			rep.status = 200
		}
		w.WriteHeader(rep.status)
		_, _ = w.Write(rep.body)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) requests() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.calls...)
}

// only is the one request the fake got.
func (f *fake) only(t *testing.T) seen {
	t.Helper()
	c := f.requests()
	if len(c) != 1 {
		t.Fatalf("%d requests, want 1: %+v", len(c), c)
	}
	return c[0]
}

func (f *fake) provider(region string) *Provider {
	return New(Config{
		Base: f.URL,
		HTTP: f.Client(),
		Key: func(context.Context, jobs.Job) (string, string, error) {
			return testKey, region, nil
		},
	})
}

// run submits j and returns what came of it.
func submit(t *testing.T, p *Provider, j jobs.Job) (jobs.Submission, error) {
	t.Helper()
	return p.Submit(context.Background(), j)
}

func asJobError(t *testing.T, err error) *jobs.Error {
	t.Helper()
	var pe *jobs.Error
	if err == nil {
		t.Fatal("no error")
	}
	if !errors.As(err, &pe) {
		t.Fatalf("error %v is not a *jobs.Error", err)
	}
	return pe
}
