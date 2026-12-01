// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func withProbe(t *testing.T) {
	t.Helper()
	old := registry
	registry = append(append([]*Command{}, registry...), gateProbe)
	t.Cleanup(func() { registry = old })
}

func (h *harness) seen(t *testing.T) *config.Seen {
	t.Helper()
	b, err := os.ReadFile(h.paths.Seen())
	if err != nil {
		t.Fatalf("seen.json: %v", err)
	}
	var s config.Seen
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("seen.json is not JSON: %v\n%s", err, b)
	}
	return &s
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
	if c, ok := h.seen(t).Lookup(h.f.srv.URL, "wan-3.0"); !ok || c.CardVersion != "wan-1" || c.ShortID != "wan-3.0" || !c.SeenAt.Equal(h.clock.Now()) {
		t.Errorf("seen %+v %v", c, ok)
	}

	// The same command again runs, by the short id or the id, and asks
	// for no card.
	asks := len(h.f.cat.cardAsks)
	var out map[string]string
	h.run("gate-probe", "wan-3.0", "wan-1").data(t, &out)
	h.run("gate-probe", "alibaba/wan-3.0", "wan-1").data(t, &out)
	if out["ran"] != "alibaba/wan-3.0" || len(h.f.cat.cardAsks) != asks {
		t.Errorf("ran %v, cards asked %v", out, h.f.cat.cardAsks[asks:])
	}

	// Without a version the gate asks the card for the current one.
	h.run("gate-probe", "wan-3.0").data(t, &out)
	if len(h.f.cat.cardAsks) != asks+1 {
		t.Errorf("cards asked %v", h.f.cat.cardAsks[asks:])
	}

	// Another server's record does not count here.
	h.env["FRAMY_URL"] = strings.Replace(h.f.srv.URL, "127.0.0.1", "localhost", 1)
	h.run("gate-probe", "wan-3.0", "wan-1").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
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

	// framy model in text marks the card too.
	h.f.cat.cards["alibaba/wan-3.0"].CardVersion = "wan-9"
	h.term = true
	if r := h.run("model", "wan-3.0"); r.code != 0 {
		t.Fatalf("model: %d %s", r.code, r.stderr)
	}
	h.term = false
	h.run("gate-probe", "wan-3.0", "wan-9").data(t, &out)

	// A card that failed to come is not marked.
	h.run("model", "nope").failed(t, agentapi.ExitUsage, agentapi.ErrUnknownModel)
	if _, ok := h.seen(t).Lookup(h.f.srv.URL, "nope"); ok {
		t.Error("a missing card was marked")
	}
}

func TestTheGateTreatsACorruptFileAsEmpty(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	for _, junk := range []string{"{not json", `{"servers": 3}`, "", `{"servers": {"x": {"m": {"card_version": 4}}}}`} {
		if err := os.MkdirAll(h.paths.Cache, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(h.paths.Seen(), []byte(junk), 0o600); err != nil {
			t.Fatal(err)
		}
		h.run("gate-probe", "wan-3.0", "wan-1").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
		if _, ok := h.seen(t).Lookup(h.f.srv.URL, "alibaba/wan-3.0"); !ok {
			t.Errorf("%q was not written again", junk)
		}
		var out map[string]string
		h.run("gate-probe", "wan-3.0", "wan-1").data(t, &out)
	}
}

func TestTheGateWhenSeenCannotBeWritten(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	// The cache folder sits under a file, which no one can make a folder
	// under, root included.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.paths.Cache = filepath.Join(blocker, "framy")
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
	h.f.cat.cards["bytedance/seedance-2.5"].CardVersion = "seed-2"
	delete(h.f.cat.cards, "bytedance/seedance-2.5")
	h.run("gate-probe", "seedance-2.5", "seed-2", "--dry-run").failed(t, agentapi.ExitUsage, agentapi.ErrUnknownModel)
	if c, _ := h.seen(t).Lookup(h.f.srv.URL, "seedance-2.5"); c.CardVersion != "seed-1" {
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
}

func TestSeenKeepsOtherRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache", "seen.json")
	if s := config.LoadSeen(path); len(s.Servers) != 0 {
		t.Errorf("a missing file is %+v", s)
	}
	at := (&fakeClock{}).Now()
	if err := config.RecordSeen(path, "https://a", map[string]config.SeenCard{"m/x": {ShortID: "x", CardVersion: "1", SeenAt: at}}); err != nil {
		t.Fatal(err)
	}
	if err := config.RecordSeen(path, "https://b", map[string]config.SeenCard{"m/y": {ShortID: "y", CardVersion: "2", SeenAt: at}}); err != nil {
		t.Fatal(err)
	}
	// The overlay gave the short id x to another model: the old record no
	// longer answers for it.
	if err := config.RecordSeen(path, "https://a", map[string]config.SeenCard{"n/x": {ShortID: "x", CardVersion: "3", SeenAt: at}}); err != nil {
		t.Fatal(err)
	}
	s := config.LoadSeen(path)
	if c, ok := s.Lookup("https://a", "x"); !ok || c.CardVersion != "3" {
		t.Errorf("x on a: %+v", c)
	}
	if c, ok := s.Lookup("https://a", "m/x"); !ok || c.CardVersion != "1" {
		t.Errorf("m/x on a: %+v", c)
	}
	if _, ok := s.Lookup("https://b", "y"); !ok {
		t.Error("b's record was lost")
	}
	if info, err := os.Stat(path); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o600) {
		t.Errorf("mode %v %v", info.Mode(), err)
	}
}
