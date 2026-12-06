// SPDX-License-Identifier: Apache-2.0
package jobs

import (
	"errors"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// A dubbing clones the speakers' voices from a video's soundtrack as from a
// sound, so a video among a voice run's files is a voice cloned, and needs the
// person's word as a sound does.
func TestAVideoAmongAVoiceRunsFilesIsClonedToo(t *testing.T) {
	video := Input{ContentType: "video/mp4"}
	audio := Input{ContentType: "audio/mpeg"}
	picture := Input{ContentType: "image/png"}
	for name, tc := range map[string]struct {
		inputs []Input
		want   bool
	}{
		"nothing":         {nil, false},
		"a picture":       {[]Input{picture}, false},
		"a sound":         {[]Input{audio}, true},
		"a video":         {[]Input{video}, true},
		"both":            {[]Input{picture, video, audio}, true},
		"video/quicktime": {[]Input{{ContentType: "video/quicktime"}}, true},
	} {
		if got := Clones(tc.inputs); got != tc.want {
			t.Errorf("%s: Clones = %v, want %v", name, got, tc.want)
		}
	}

	j := Job{Kind: catalog.Speech, Inputs: []Input{video}}
	if err := CheckVoice(j); !errors.Is(err, ErrNoConsent) {
		t.Errorf("a video with no word: %v", err)
	}
	j.Consent = &Consent{By: 7, Version: "v"}
	if err := CheckVoice(j); err != nil {
		t.Errorf("a video with the word: %v", err)
	}
	// A video run (lip sync) is no voice run: its files hold no voice cloned.
	if err := CheckVoice(Job{Kind: catalog.Video, Inputs: []Input{video}}); err != nil {
		t.Errorf("a video run: %v", err)
	}
}
