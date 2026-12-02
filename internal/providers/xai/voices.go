// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// Custom voices (docs/design.md, Voice). SpaceXSI makes one from a clip in
// its console, free, up to 30 a team; making one through the API is for
// Enterprise teams only, so a person makes it there and pastes its id into
// framy. framy checks the id with GET /v1/custom-voices/{id} on the person's
// key, which costs nothing, and a voice run then names it as its voice_id.
// SpaceXSI offers custom voices in the United States only, Illinois
// excepted; framy does not judge that, and reports SpaceXSI's refusal.

// customVoiceID is the shape of a pasted id: SpaceXSI's are eight lowercase
// letters and digits (its custom voices page, read 2 December 2026), and the
// shape is kept a little wider, so an id of another length is SpaceXSI's to
// refuse, not framy's. It keeps a pasted string from becoming a path.
var customVoiceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// IsCustomVoiceID reports whether id has the shape of a custom voice's id.
func IsCustomVoiceID(id string) bool { return customVoiceID.MatchString(id) }

// CustomVoice is a custom voice as SpaceXSI describes it.
type CustomVoice struct {
	ID   string
	Name string
}

// ErrNoSuchVoice: SpaceXSI knows no custom voice of that id in the key's
// team.
var ErrNoSuchVoice = errors.New("spacexsi knows no such custom voice")

// CustomVoice asks SpaceXSI whether the key's team has the custom voice id.
// A 404 is ErrNoSuchVoice; any other answer that is not a 2xx is a
// *jobs.Error as a run's is, with SpaceXSI's words: a team without custom
// voices, or outside the United States, is refused with a 403.
func (p *Provider) CustomVoice(ctx context.Context, key, id string) (CustomVoice, error) {
	id = strings.TrimSpace(id)
	if !IsCustomVoiceID(id) {
		return CustomVoice{}, ErrNoSuchVoice
	}
	resp, err := p.send(ctx, key, http.MethodGet, "/custom-voices/"+url.PathEscape(id), nil)
	if err != nil {
		return CustomVoice{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSmall))
	if err != nil {
		return CustomVoice{}, &jobs.Error{Class: jobs.Unavailable, Err: fmt.Errorf("read the custom voice of spacexsi: %w", err)}
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return CustomVoice{}, ErrNoSuchVoice
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return CustomVoice{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	var v struct {
		VoiceID string `json:"voice_id"`
		ID      string `json:"id"`
		Name    string `json:"name"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return CustomVoice{}, &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("read the custom voice of spacexsi: %w", err)}
	}
	got := v.VoiceID
	if got == "" {
		got = v.ID
	}
	if got != "" && !strings.EqualFold(got, id) {
		return CustomVoice{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("spacexsi answered about another voice")}
	}
	return CustomVoice{ID: id, Name: strings.TrimSpace(v.Name)}, nil
}
