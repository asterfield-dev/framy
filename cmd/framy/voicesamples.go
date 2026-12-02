// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/config"
	"github.com/asterfield-dev/framy/internal/r2"
	"github.com/asterfield-dev/framy/internal/safehttp"
	"github.com/asterfield-dev/framy/internal/samples"
)

// voiceSamplesUsage is the help of `framy voice-samples`, which runs inside
// the service's container, with its environment and its secrets.
const voiceSamplesUsage = `usage: framy voice-samples <command>

  sync                        bring in the public sample of every voice the catalog
                              offers (the service does it itself every few hours; free)
  synthesize [--budget USD]   list the voices that have no sample, the line each reads
                              and what making them costs; spends nothing
  synthesize --go [--budget USD]
                              make them on the service's OPENROUTER_API_KEY and keep
                              them as the samples; only on the owner's go
`

// samplesRefresh is how old a sample may be before the sync reads its file
// again to see whether it changed, and samplesEvery how often the service
// syncs. A sync reads a few lists and checks the rows; a file is fetched
// only when it is new or old.
const (
	samplesRefresh = 30 * 24 * time.Hour
	samplesEvery   = 6 * time.Hour
	// samplesFirst waits for the catalog sync of a fresh start.
	samplesFirst = 3 * time.Minute
)

// voiceSamplesMain is main's `voice-samples`; it returns the exit code.
func voiceSamplesMain(args []string, out, errOut io.Writer) int {
	if len(args) == 0 || (args[0] != "sync" && args[0] != "synthesize") {
		fmt.Fprint(errOut, voiceSamplesUsage)
		return 2
	}
	fs := flag.NewFlagSet("voice-samples "+args[0], flag.ContinueOnError)
	fs.SetOutput(errOut)
	goAhead := fs.Bool("go", false, "synthesize for real; without it nothing is spent")
	budget := fs.Float64("budget", 1.00, "stop before the estimates of what was made pass this many dollars")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *goAhead && args[0] != "synthesize" {
		fmt.Fprint(errOut, voiceSamplesUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewJSONHandler(errOut, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if err := voiceSamples(ctx, args[0], *goAhead, *budget, out, log); err != nil {
		fmt.Fprintln(errOut, "voice-samples:", err)
		return 1
	}
	return 0
}

func voiceSamples(ctx context.Context, command string, goAhead bool, budget float64, out io.Writer, log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if !cfg.Primary() {
		// The table is shared by the stacks and production keeps it.
		return errors.New("the samples are kept by production; this is the stack " + cfg.Stack)
	}
	store, err := connect(ctx, cfg.DatabaseURL, cfg.Stack, log)
	if err != nil {
		return err
	}
	defer store.Close()
	records := samples.NewStore(store.Pool())
	syncer, err := samplesSyncer(cfg, store.Catalog, records, log)
	if err != nil {
		return err
	}
	if command == "sync" {
		rep, err := syncer.Once(ctx)
		fmt.Fprintf(out, "voice models %d, files named %d: fetched %d, unchanged %d, no file %d, failed %d\n",
			rep.Models, rep.Voices, rep.Fetched, rep.Unchanged, rep.Missing, rep.Failed)
		return err
	}
	models, err := store.Catalog(ctx)
	if err != nil {
		return fmt.Errorf("read the catalog: %w", err)
	}
	d := synthesis{models: models, records: records, sources: syncer.Sources(), log: log, now: time.Now}
	if goAhead {
		if cfg.OpenRouterKey == "" {
			return errors.New("OPENROUTER_API_KEY is not set: there is no key to make the samples on")
		}
		d.sync = func(ctx context.Context) error { _, err := syncer.Once(ctx); return err }
		d.synth = &samples.Synthesizer{
			HTTP: &http.Client{Timeout: 2 * time.Minute}, Base: cfg.OpenRouterAPIBase, Key: cfg.OpenRouterKey,
			UserAgent: "framy/" + version + " (+https://github.com/asterfield-dev/framy)",
			Records:   records, Bucket: syncer.Bucket, Prefix: cfg.R2.Prefix, Log: log,
		}
	}
	return d.run(ctx, out, goAhead, budget)
}

// synthesis is what the synthesize command works on; sync and synth are set
// only with --go, so a dry run cannot spend by a slip.
type synthesis struct {
	models  []catalog.Model
	records samples.Records
	sources []samples.Source
	log     *slog.Logger
	now     func() time.Time
	// sync brings in the public files first, so a voice a maker has a file of
	// is never paid for.
	sync  func(context.Context) error
	synth interface {
		Run(ctx context.Context, p samples.Plan, budgetUSD float64) (samples.Result, error)
	}
}

func (d synthesis) run(ctx context.Context, out io.Writer, goAhead bool, budget float64) error {
	if goAhead {
		if err := d.sync(ctx); err != nil {
			return fmt.Errorf("the free sync before the synthesis: %w", err)
		}
	}
	kept, named, err := samples.Coverage(ctx, d.models, d.records, d.sources)
	if err != nil {
		return err
	}
	// A dry run counts a voice a maker names a file of as done: the sync brings
	// it in. A synthesis counts only what is kept, after that sync, so a file
	// that is gone leaves its voice to be made.
	have := func(model, voice string) bool {
		k := [2]string{model, voice}
		return kept[k] || (!goAhead && named[k])
	}
	plan := samples.BuildPlan(d.models, have, d.now())
	samples.WritePlan(out, plan, budget)
	if !goAhead {
		fmt.Fprintln(out, "\nNothing was spent. Run it with --go to make these.")
		return nil
	}
	if plan.USD > budget {
		return fmt.Errorf("the estimate $%.4f is over the budget $%.2f; raise --budget if that is meant", plan.USD, budget)
	}
	res, err := d.synth.Run(ctx, plan, budget)
	fmt.Fprintf(out, "\nmade %d, skipped %d, failed %d; estimated spend $%.4f\n", res.Made, res.Skipped, res.Failed, res.SpentUSD)
	return err
}

// samplesSyncer is the sync the service runs and the command runs once.
func samplesSyncer(cfg config.Config, models func(context.Context) ([]catalog.Model, error), records samples.Records, log *slog.Logger) (*samples.Syncer, error) {
	if !cfg.R2.Enabled() {
		return nil, errors.New("no R2 token: the samples have nowhere to be kept")
	}
	bucket, err := samplesBucket(cfg)
	if err != nil {
		return nil, err
	}
	// Every URL the sync reads was named by a maker's page or list.
	h := safehttp.Client(30 * time.Second)
	return &samples.Syncer{
		Models: models,
		Sources: func() []samples.Source {
			s, err := samples.DefaultSources(h, samples.Endpoints{})
			if err != nil {
				// The tables are embedded and a test reads them all.
				panic(err)
			}
			return s
		},
		Records: records, Bucket: bucket, Prefix: cfg.R2.Prefix, HTTP: h,
		Log:   log.With("component", "voice-samples"),
		Every: samplesEvery, First: samplesFirst, Refresh: samplesRefresh,
	}, nil
}

// sampleHandler serves the samples; nil without an R2 token. The links it
// signs are for the bucket the sync wrote to.
func sampleHandler(cfg config.Config, records samples.Records, log *slog.Logger) (*samples.Handler, error) {
	if !cfg.R2.Enabled() {
		return nil, nil
	}
	bucket, err := samplesBucket(cfg)
	if err != nil {
		return nil, err
	}
	return &samples.Handler{Records: records, Links: bucket, Log: log.With("component", "voice-samples")}, nil
}

func samplesBucket(cfg config.Config) (*r2.Client, error) {
	return r2.New(r2.Config{
		Endpoint: cfg.R2.Endpoint, Bucket: cfg.R2.Bucket,
		AccessKeyID: cfg.R2.AccessKeyID, SecretAccessKey: cfg.R2.SecretAccessKey,
	})
}
