// Package experiment is shared by the small native CLI and the isolated
// comparison binary. The SDK is not part of the default dependency graph.
package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"time"

	"llmr.local/bench/transport"
	"llmr.local/eval"
)

type Report struct {
	Version    string                `json:"report_version"`
	Started    time.Time             `json:"started_utc"`
	Platform   string                `json:"platform"`
	Go         string                `json:"go"`
	Processors int                   `json:"gomaxprocs"`
	SDK        string                `json:"bifrost_core,omitempty"`
	Mode       string                `json:"mode"`
	Controls   *eval.Controls        `json:"loopback_controls,omitempty"`
	Transport  *transport.Comparison `json:"loopback_transport,omitempty"`
	Preview    *eval.Preview         `json:"live_preflight,omitempty"`
	Live       *eval.Live            `json:"model_trials,omitempty"`
	Complete   bool                  `json:"complete"`
}

func Main(factory transport.Factory) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := Run(ctx, os.Args[1:], factory, os.Stdout)
	stop()
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func Run(ctx context.Context, args []string, factory transport.Factory, w io.Writer) error {
	f := flag.NewFlagSet("llmr bench", flag.ContinueOnError)
	f.SetOutput(w)
	output := f.String("out", "", "save JSON to a new file, default prints JSON")
	samples := f.Int("samples", 200, "measured requests per path, 20..10000")
	size := f.Int("bytes", 4096, "serialized probe size, 4096..1048576")
	rate := f.Int("rate", 100, "scheduled requests per second, 1..1000")
	config := f.String("config", "", "optional model file for local cost preview")
	live := f.Bool("live", false, "send the suite to every configured model after preflight")
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		f.Usage()
		return flag.ErrHelp
	}
	if args[0] != "bench" {
		return errors.New("expected llmr bench, use bench -h for options")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if *live && *config == "" {
		return errors.New("-live requires -config")
	}
	r := Report{Version: "1", Started: time.Now().UTC(), Platform: runtime.GOOS + "/" + runtime.GOARCH, Go: runtime.Version(), Processors: runtime.GOMAXPROCS(0), Mode: "offline_controls"}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range build.Deps {
			if dep.Path == "github.com/maximhq/bifrost/core" {
				r.SDK = dep.Version
			}
		}
	}
	var cfg eval.Config
	if *config != "" {
		var err error
		cfg, err = eval.ReadConfig(*config)
		if err != nil {
			return err
		}
		p, err := cfg.Preview()
		if err != nil {
			return err
		}
		r.Preview = &p
		if *live && !p.WithinCap {
			return errors.New("estimated ceiling exceeds cap, no requests sent")
		}
	}
	dest := w
	if *output != "" {
		file, err := os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		defer file.Close()
		dest = file
	}
	// The controls and direct baseline are prerequisites for all model trials.
	controls, err := eval.RunControls(ctx)
	r.Controls = &controls
	if err == nil {
		var comparison transport.Comparison
		comparison, err = transport.Compare(ctx, factory, *size, *samples, *rate)
		r.Transport = &comparison
		if err == nil && !comparison.Paths[0].Conformant {
			err = errors.New("direct baseline failed conformance")
		}
	}
	if err == nil && *live {
		r.Mode = "live_trials"
		var results eval.Live
		results, err = eval.RunLive(ctx, cfg)
		r.Live = &results
	}
	r.Complete = err == nil
	enc := json.NewEncoder(dest)
	enc.SetIndent("", "  ")
	if writeErr := enc.Encode(r); writeErr != nil {
		return writeErr
	}
	if *output != "" {
		fmt.Fprintf(w, "Controls %d/%d, accepted %d correct and rejected %d wrong, recovery %d/2\n", controls.Passed, len(controls.Rows), controls.Accepted, controls.Rejected, controls.Recovery)
		if r.Transport != nil {
			for _, p := range r.Transport.Paths {
				fmt.Fprintf(w, "%s  p95 first %.3f ms  %d/%d requests succeeded\n", p.Name, p.Load.First.P95, p.Load.Sent-p.Load.Errors, p.Load.Sent)
				for _, check := range p.Checks {
					if !check.Passed {
						fmt.Fprintln(w, "  failed", check.Case)
					}
				}
			}
			fmt.Fprintln(w, r.Transport.Recommendation)
		}
		if r.Preview != nil {
			fmt.Fprintf(w, "Declared ceiling $%.6f, cap $%.6f\n", float64(r.Preview.Ceiling)/1e6, float64(r.Preview.Cap)/1e6)
		}
		if r.Live == nil {
			fmt.Fprintln(w, "No model calls. Controls cannot estimate model accuracy or savings.")
		} else {
			fmt.Fprintln(w, "Live trials recorded", len(r.Live.Results))
		}
		fmt.Fprintln(w, "Report saved to", *output)
	}
	return err
}
