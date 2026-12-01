// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// gateProbe stands for the run commands of #72: "framy gate-probe <model>
// [version]" passes the gate as a run does, and with --dry-run gives the
// card as a dry run does.
var gateProbe = &Command{
	Name:    "gate-probe",
	Summary: "a run that only passes the inspect gate",
	Usage:   "framy gate-probe <model> [version] [--dry-run]",
	Example: "framy gate-probe wan-3.0",
	MinArgs: 1,
	MaxArgs: 2,
	Setup: func(fs *flag.FlagSet) Runner {
		dry := fs.Bool("dry-run", false, "give the card as a dry run does")
		return func(ctx context.Context, x *Exec) (any, error) {
			version := ""
			if len(x.Args) == 2 {
				version = x.Args[1]
			}
			if *dry {
				card, err := x.DryRunCard(ctx, x.Args[0], version)
				if err != nil {
					return nil, err
				}
				return agentapi.DryRun{Plan: agentapi.Plan{Model: x.Args[0], CardVersion: version}, Card: card}, nil
			}
			if err := x.RequireInspected(ctx, x.Args[0], version); err != nil {
				return nil, err
			}
			return map[string]string{"ran": x.Args[0]}, nil
		}
	},
}

// runProbe stands for a run of #72 with the run grammar: "framy run-probe
// <prompt> --model <id>" reads its prompt first, then passes the gate.
var runProbe = &Command{
	Name:    "run-probe",
	Summary: "a run with a prompt that only passes the inspect gate",
	Usage:   "framy run-probe <prompt> --model <id>",
	Example: "framy run-probe \"a fox\" --model wan-3.0",
	MaxArgs: -1,
	Setup: func(fs *flag.FlagSet) Runner {
		rf := addRunFlags(fs)
		return func(ctx context.Context, x *Exec) (any, error) {
			prompt, err := rf.prompt(x)
			if err != nil {
				return nil, err
			}
			if err := x.RequireInspected(ctx, rf.model.text, ""); err != nil {
				return nil, err
			}
			return map[string]string{"ran": rf.model.text, "prompt": prompt}, nil
		}
	},
}

func withProbe(t *testing.T) {
	t.Helper()
	old := registry
	registry = append(append([]*Command{}, registry...), gateProbe, runProbe)
	t.Cleanup(func() { registry = old })
}

// seen is the gate's record of model (a full id) on the harness's server,
// from the cache folder or the fallback.
func (h *harness) seen(model string) (config.SeenCard, bool) {
	dirs := []string{h.paths.Seen()}
	if d, err := config.FallbackDir(h.env["TMPDIR"], false); err == nil {
		dirs = append(dirs, config.Seen(d))
	}
	return config.LookupSeen(dirs, h.env["FRAMY_URL"], model)
}

// blockedDir is a folder no one can make, root included: it sits under a
// file.
func blockedDir(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(file, "dir")
}

func TestTheGateRefusesTheFirstRun(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	r := h.run("gate-probe", "wan-3.0", "wan-1")
	e := r.failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	card, _ := e["card"].(map[string]any)
	if card["id"] != "alibaba/wan-3.0" || card["card_version"] != "wan-1" || card["fields"] == nil || card["inputs"] == nil {
		t.Errorf("the refusal's card %v", card)
	}
	if e["hint"] != "framy gate-probe wan-3.0 wan-1" || !strings.Contains(e["message"].(string), "has not shown the card of alibaba/wan-3.0") {
		t.Errorf("error %v", e)
	}
	if c, ok := h.seen("alibaba/wan-3.0"); !ok || c.CardVersion != "wan-1" || !c.SeenAt.Equal(h.clock.Now()) {
		t.Errorf("seen %+v %v", c, ok)
	}
	// Records are kept by the full id alone.
	if _, ok := h.seen("wan-3.0"); ok {
		t.Error("a record under the short id")
	}

	// The same command again runs. By the full id the record answers
	// alone; a short id is resolved by the card first.
	asks := len(h.f.cat.cardAsks)
	var out map[string]string
	h.run("gate-probe", "alibaba/wan-3.0", "wan-1").data(t, &out)
	if out["ran"] != "alibaba/wan-3.0" || len(h.f.cat.cardAsks) != asks {
		t.Errorf("ran %v, cards asked %v", out, h.f.cat.cardAsks[asks:])
	}
	h.run("gate-probe", "wan-3.0", "wan-1").data(t, &out)
	if len(h.f.cat.cardAsks) != asks+1 {
		t.Errorf("cards asked %v", h.f.cat.cardAsks[asks:])
	}

	// Without a version the gate asks the card for the current one.
	h.run("gate-probe", "alibaba/wan-3.0").data(t, &out)
	if len(h.f.cat.cardAsks) != asks+2 {
		t.Errorf("cards asked %v", h.f.cat.cardAsks[asks:])
	}

	// Another server's record does not count there.
	other := newFake(t)
	h.env["FRAMY_URL"] = other.srv.URL
	h.run("gate-probe", "alibaba/wan-3.0", "wan-1").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
}

func TestTheGateAfterFramyModel(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	var card agentapi.Card
	h.run("model", "gpt-image-2.6-flare").data(t, &card)
	var out map[string]string
	h.run("gate-probe", "openai/gpt-image-2.6-flare", "flare-1").data(t, &out)
	if out["ran"] != "openai/gpt-image-2.6-flare" {
		t.Errorf("ran %v", out)
	}

	// A card that changed is shown again, and the message says so.
	h.f.cat.cards["openai/gpt-image-2.6-flare"].CardVersion = "flare-2"
	h.clock.now = h.clock.now.Add(3600e9)
	e := h.run("gate-probe", "gpt-image-2.6-flare", "flare-2").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	if !strings.Contains(e["message"].(string), "changed since framy showed it on 1 Dec 12:00 UTC") {
		t.Errorf("message %v", e["message"])
	}
	h.run("gate-probe", "gpt-image-2.6-flare", "flare-2").data(t, &out)

	// A plan made against the old version passes once the current card
	// was shown: the card the agent read is what counts.
	h.run("gate-probe", "gpt-image-2.6-flare", "flare-1").data(t, &out)

	// framy model in text marks the card too: writeCardText wrote it.
	h.f.cat.cards["alibaba/wan-3.0"].CardVersion = "wan-9"
	h.term = true
	if r := h.run("model", "wan-3.0"); r.code != 0 {
		t.Fatalf("model: %d %s", r.code, r.stderr)
	}
	h.term = false
	h.run("gate-probe", "alibaba/wan-3.0", "wan-9").data(t, &out)

	// A card that failed to come is not marked.
	h.run("model", "nope").failed(t, agentapi.ExitUsage, agentapi.ErrUnknownModel)
	if _, ok := h.seen("nope"); ok {
		t.Error("a missing card was marked")
	}
}

// failingWriter takes nothing: a full disk, a closed pipe.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// TestARefusalIsShownOnlyWhenWritten: the refusal's card is recorded only
// once stdout took the refusal. One stdout did not take leaves the older
// record as it was and no file behind, and the same command is refused
// again, with the card.
func TestARefusalIsShownOnlyWhenWritten(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	if err := config.RecordSeen(h.paths.Seen(), h.env["FRAMY_URL"], config.SeenCard{Model: "alibaba/wan-3.0", CardVersion: "wan-0", SeenAt: h.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	h.stdout = failingWriter{}
	for _, term := range []bool{false, true} {
		h.term = term
		r := h.run("gate-probe", "wan-3.0", "wan-0")
		if r.code != agentapi.ExitInspect || !strings.Contains(r.stderr, "could not write its output: no space left") {
			t.Errorf("term %v: exit %d, stderr %q", term, r.code, r.stderr)
		}
		if c, ok := h.seen("alibaba/wan-3.0"); !ok || c.CardVersion != "wan-0" {
			t.Errorf("term %v: the record became %+v %v", term, c, ok)
		}
	}
	h.stdout, h.term = nil, false
	err := filepath.WalkDir(h.paths.Seen(), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), ".") {
			t.Errorf("a staged record was left: %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// Written, the refusal records the card, and the command then runs.
	e := h.run("gate-probe", "wan-3.0", "wan-0").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	if e["card"] == nil {
		t.Errorf("the refusal has no card: %v", e)
	}
	if c, ok := h.seen("alibaba/wan-3.0"); !ok || c.CardVersion != "wan-1" {
		t.Errorf("seen %+v %v", c, ok)
	}
	var out map[string]string
	h.run("gate-probe", "wan-3.0", "wan-1").data(t, &out)
}

func TestACardIsShownOnlyWhenWritten(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	h.stdout = failingWriter{}
	for _, term := range []bool{false, true} {
		h.term = term
		if r := h.run("model", "wan-3.0"); r.code != agentapi.ExitFailed || !strings.Contains(r.stderr, "could not write its output: no space left") {
			t.Errorf("term %v: exit %d, stderr %q", term, r.code, r.stderr)
		}
	}
	h.stdout, h.term = nil, false
	if _, ok := h.seen("alibaba/wan-3.0"); ok {
		t.Error("a card that was not written was marked")
	}

	// Text counts the cards writeCardText wrote, not those the data
	// carries.
	o := &Output{stdout: io.Discard}
	if cards, err := o.ok(silentCard{ID: "x/y", CardVersion: "1"}); len(cards) != 0 || err != nil {
		t.Errorf("text without the card: %v %v", cards, err)
	}
	if cards, err := o.ok(cardOut{ModelInfo: agentapi.ModelInfo{ID: "x/y", CardVersion: "1"}}); len(cards) != 1 || err != nil {
		t.Errorf("text with the card: %v %v", cards, err)
	}
	o.json = true
	if cards, _ := o.ok(silentCard{ID: "x/y", CardVersion: "1"}); len(cards) != 1 {
		t.Errorf("JSON carrying the card: %v", cards)
	}
}

// silentCard carries a card in its JSON but leaves it out of its text.
type silentCard agentapi.ModelInfo

func (c silentCard) printedCards() []*agentapi.Card {
	return []*agentapi.Card{{ModelInfo: agentapi.ModelInfo(c)}}
}

func (silentCard) writeText(w io.Writer) { io.WriteString(w, "a card was here\n") }

func TestTheGateTreatsACorruptRecordAsNone(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	path := config.SeenFile(h.paths.Seen(), h.env["FRAMY_URL"], "alibaba/wan-3.0")
	for _, junk := range []string{"{not json", `{"model": 3}`, "", `{"model": "alibaba/wan-3.0", "card_version": ""}`, `{"model": "other/x", "card_version": "wan-1"}`} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(junk), 0o600); err != nil {
			t.Fatal(err)
		}
		h.run("gate-probe", "alibaba/wan-3.0", "wan-1").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
		if _, ok := h.seen("alibaba/wan-3.0"); !ok {
			t.Errorf("%q was not written again", junk)
		}
		var out map[string]string
		h.run("gate-probe", "alibaba/wan-3.0", "wan-1").data(t, &out)
	}
}

func TestTheGateWithoutACardVersion(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	h.f.cat.cards["alibaba/wan-3.0"].CardVersion = ""
	h.run("model", "wan-3.0").failed(t, agentapi.ExitFailed, agentapi.ErrBadResponse)
	h.run("gate-probe", "wan-3.0", "").failed(t, agentapi.ExitFailed, agentapi.ErrBadResponse)
	if _, ok := h.seen("alibaba/wan-3.0"); ok {
		t.Error("a card without a version was recorded")
	}
	// An empty version never passes, whatever is recorded.
	if (seenHere{dirs: []string{h.paths.Seen()}, server: h.f.srv.URL}).has("alibaba/wan-3.0", "") {
		t.Error("an empty version passed")
	}
}

func TestTheGateFallsBackToTheTempFolder(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	h.paths.Cache = blockedDir(t)
	h.run("gate-probe", "wan-3.0", "wan-1").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	dir, err := config.FallbackDir(h.env["TMPDIR"], false)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o700) {
		t.Errorf("fallback %v %v", info.Mode(), err)
	}
	// The record in the fallback is read the next time.
	var out map[string]string
	h.run("gate-probe", "wan-3.0", "wan-1").data(t, &out)

	// No $HOME and no cache folder, as in a sandbox: the fallback still
	// keeps the record.
	h2 := newHarness(t)
	h2.noHome = true
	h2.run("gate-probe", "wan-3.0", "wan-1").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	h2.run("gate-probe", "wan-3.0", "wan-1").data(t, &out)
}

func TestTheGateWhenNothingCanBeRecorded(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	h.paths.Cache = blockedDir(t)
	h.env["TMPDIR"] = blockedDir(t)
	e := h.run("gate-probe", "wan-3.0", "wan-1").failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
	card, _ := e["card"].(map[string]any)
	if card["id"] != "alibaba/wan-3.0" || !strings.Contains(e["message"].(string), "XDG_CACHE_HOME") {
		t.Errorf("error %v", e)
	}
	if _, ok := e["hint"]; ok {
		t.Errorf("hint %v", e["hint"])
	}

	// framy model still prints the card, and says on stderr that it was
	// not recorded.
	var c agentapi.Card
	r := h.run("model", "wan-3.0")
	r.data(t, &c)
	if !strings.Contains(r.stderr, "could not record that it showed the card of alibaba/wan-3.0") {
		t.Errorf("stderr %q", r.stderr)
	}
}

func TestTheFallbackIsRefusedWhenNotOurs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows")
	}
	tmp := t.TempDir()
	elsewhere := t.TempDir()
	dir := filepath.Join(tmp, "framy-"+strconv.Itoa(os.Getuid()))
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := config.FallbackDir(tmp, true); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("a symlink was taken: %v", err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := config.FallbackDir(tmp, true); err != nil || got != dir {
		t.Fatalf("our own folder: %s %v", got, err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", info.Mode())
	}
}

func TestTheGateOfADryRun(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	var d agentapi.DryRun
	h.run("gate-probe", "seedance-2.5", "seed-1", "--dry-run").data(t, &d)
	if d.Card == nil || d.Card.ID != "bytedance/seedance-2.5" {
		t.Fatalf("dry run %+v", d)
	}
	// Printed with the plan, the card counts as seen: the next dry run
	// leaves it out and the run passes.
	var again agentapi.DryRun
	h.run("gate-probe", "seedance-2.5", "seed-1", "--dry-run").data(t, &again)
	if again.Card != nil {
		t.Errorf("the card came twice: %+v", again.Card)
	}
	var out map[string]string
	h.run("gate-probe", "seedance-2.5", "seed-1").data(t, &out)

	// A dry run that failed printed no card, and marked none.
	delete(h.f.cat.cards, "bytedance/seedance-2.5")
	h.run("gate-probe", "seedance-2.5", "seed-2", "--dry-run").failed(t, agentapi.ExitUsage, agentapi.ErrUnknownModel)
	if c, _ := h.seen("bytedance/seedance-2.5"); c.CardVersion != "seed-1" {
		t.Errorf("seen %+v", c)
	}
}

func TestTheGateInText(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	h.term = true
	r := h.run("gate-probe", "wan-3.0", "wan-1")
	if r.code != agentapi.ExitInspect {
		t.Fatalf("exit %d", r.code)
	}
	for _, want := range []string{"Wan 3.0 (alibaba/wan-3.0, short id wan-3.0)", "fields\n  --duration  2, 5, 10", "example\n  framy video"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "(inspect_first)") || !strings.Contains(r.stderr, "next: framy gate-probe wan-3.0 wan-1") {
		t.Errorf("stderr %q", r.stderr)
	}

	// On Windows the hint is quoted for PowerShell.
	h.goos = "windows"
	h.term = false
	h.f.cat.cards["alibaba/wan-3.0"].CardVersion = "wan-2"
	e := h.run("gate-probe", "wan-3.0", "it's @new").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	if e["hint"] != "framy gate-probe wan-3.0 'it''s @new'" {
		t.Errorf("hint %v", e["hint"])
	}
}

// TestSeenRecordsInParallel records 160 cards from 8 writers at once into
// one folder, as CLIs started in parallel do: every record is kept.
func TestSeenRecordsInParallel(t *testing.T) {
	dir := t.TempDir()
	at := (&fakeClock{}).Now()
	var wg sync.WaitGroup
	errs := make(chan error, 160)
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 20 {
				id := fmt.Sprintf("maker/model-%d-%d", w, i)
				errs <- config.RecordSeen(dir, "https://a", config.SeenCard{Model: id, CardVersion: "v" + id, SeenAt: at})
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	lost := 0
	for w := range 8 {
		for i := range 20 {
			id := fmt.Sprintf("maker/model-%d-%d", w, i)
			if c, ok := config.LookupSeen([]string{dir}, "https://a", id); !ok || c.CardVersion != "v"+id {
				lost++
			}
		}
	}
	if lost > 0 {
		t.Errorf("%d of 160 records lost", lost)
	}
	if _, ok := config.LookupSeen([]string{dir}, "https://b", "maker/model-0-0"); ok {
		t.Error("another server's record answered")
	}
	if info, err := os.Stat(config.SeenFile(dir, "https://a", "maker/model-0-0")); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o600) {
		t.Errorf("mode %v %v", info.Mode(), err)
	}
}
