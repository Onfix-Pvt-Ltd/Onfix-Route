package whole

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"llmr.local/eval"
	"llmr.local/eval/code"
	"llmr.local/eval/extract"
	"llmr.local/eval/fixture"
	"llmr.local/internal/chat"
)

const (
	// Tool schemas, source code and the model's previous edit are all
	// billed again when they occur in the third turn.
	inputBound   = 8192
	callsPerPath = 12*3 + 12
)

func suite() []fixture.Task {
	return append(code.Tasks(), extract.Tasks()[:12]...)
}

func charge(m eval.Model, in, out int) int64 {
	return m.Fixed + int64(math.Ceil(float64(in)*(*m.InputRate)+float64(out)*(*m.OutputRate)))
}

// Preview is deliberately independent of credentials and dispatch. Reserve
// the worst case for BOTH paths up front, even if a tool fails early.
func Preview(c eval.Config) (eval.Preview, error) {
	if len(c.Models) != 2 {
		return eval.Preview{}, errors.New("choose exactly two named Chat Completions connections, candidate first and baseline second")
	}
	p, err := c.Preview()
	if err != nil {
		return eval.Preview{}, err
	}
	p.InputBound, p.Ceiling = inputBound, 0
	for i, m := range c.Models {
		d := &p.Destinations[i]
		d.Calls = callsPerPath
		d.Ceiling = int64(d.Calls) * charge(m, inputBound, c.MaxOutput)
		p.Ceiling += d.Ceiling
	}
	p.WithinCap = p.Ceiling <= p.Cap
	return p, nil
}

// Live is the only entry for user-supplied endpoints. Partial results after
// a safety stop retain all 24 assigned tasks per side in their denominators.
func Live(ctx context.Context, c eval.Config) (Report, error) {
	p, err := Preview(c)
	if err != nil {
		return Report{}, err
	}
	if !p.WithinCap {
		return Report{}, errors.New("the full whole-task run exceeds the approved cap")
	}
	var clients [2]*chat.HTTP
	for i, m := range c.Models {
		if strings.HasPrefix(m.Model, "replace-with-") || strings.Contains(strings.ToLower(p.Destinations[i].Origin), ".invalid") {
			return Report{}, fmt.Errorf("replace the example destination for %s before running", m.Name)
		}
		key := ""
		if m.KeyEnv != "" {
			key = os.Getenv(m.KeyEnv)
			if key == "" {
				return Report{}, fmt.Errorf("set the credential for %s before running", m.Name)
			}
		}
		client, err := chat.NewHTTP(m.Base, key)
		if err != nil {
			return Report{}, err
		}
		defer client.Close()
		clients[i] = client
	}
	return run(ctx, c, p, clients, false), nil
}

func run(ctx context.Context, c eval.Config, p eval.Preview, clients [2]*chat.HTTP, demo bool) Report {
	r := Report{Schema: Schema, Simulated: demo, FirstMS: c.FirstMS, TotalMS: c.TotalMS, MaxTokens: c.MaxOutput, CapMicro: p.Cap, CeilingMicro: p.Ceiling, Checks: []Check{}}
	r.Candidate.Name, r.Baseline.Name = c.Models[0].Name, c.Models[1].Name
	for j, t := range suite() {
		pair := Pair{Task: t.ID, Family: t.Family}
		sides := [2]*Result{&pair.Candidate, &pair.Baseline}
		// Alternate the starting path so it does not always pay cold cost.
		for offset := range sides {
			i := (j + offset) % 2
			if ctx.Err() != nil && r.Stopped == "" {
				r.Stopped = "canceled"
			}
			if r.Stopped != "" {
				*sides[i] = Result{Status: "skipped", Turns: []Turn{}, CostUSD: new(float64)}
				continue
			}
			*sides[i], r.Stopped = execute(ctx, c, c.Models[i], t, clients[i].WithSession(rand.Text()))
		}
		r.Rows = append(r.Rows, pair)
	}
	r.summarize()
	return r
}

// There is one absolute task deadline. Tool work and previous turns consume
// it. The first useful output is timed once, including building the request.
func execute(parent context.Context, c eval.Config, m eval.Model, t fixture.Task, client chat.Transport) (Result, string) {
	elapsed := chat.Stopwatch()
	ctx, cancel := context.WithTimeout(parent, time.Duration(c.TotalMS)*time.Millisecond)
	defer cancel()
	result := Result{Turns: []Turn{}}
	stop := ""
	ask := func(action string, body []byte) chat.Result {
		if ctx.Err() != nil {
			return chat.Result{Err: ctx.Err()}
		}
		if len(body)+512 > inputBound || len(result.Turns) >= 3 || stop != "" {
			stop = "bounds"
			return chat.Result{Err: errors.New("request outside reserved bounds")}
		}
		offset := elapsed()
		out := chat.Run(ctx, client, body, false)
		turn := Turn{Action: action, Input: out.Input, Output: out.Output, FirstMS: out.FirstMS, TotalMS: out.TotalMS, Complete: out.Err == nil && out.Done}
		if out.FirstMS > 0 && len(result.Turns) == 0 {
			result.FirstMS = offset + out.FirstMS
		}
		if errors.Is(out.Err, chat.ErrRepeatedUsage) || out.Input < 0 || out.Input > inputBound || out.Output < 0 || out.Output > c.MaxOutput {
			// Never charge a maliciously large usage count or let a reported
			// limit violation disappear into what looks like a free turn.
			stop = "usage"
			turn.Input, turn.Output, turn.Complete = 0, 0, false
			out.Err = errors.New("usage outside reserved bounds")
		} else if out.UsageKnown || (*m.InputRate == 0 && *m.OutputRate == 0) {
			usd := float64(charge(m, out.Input, out.Output)) / 1e6
			turn.CostUSD = &usd
		}
		var status chat.HTTPError
		if errors.As(out.Err, &status) {
			switch status {
			case 401, 403:
				stop = "authorization"
			case 429:
				stop = "rate_limit"
			}
		}
		result.Turns = append(result.Turns, turn)
		if ctx.Err() != nil {
			out.Err = ctx.Err()
		}
		return out
	}
	result.Status, result.Edits = play(t, m.Model, c.MaxOutput, ask)
	result.TotalMS = max(.001, result.FirstMS, elapsed())
	switch {
	case stop == "usage":
		result.Status = "usage"
	case parent.Err() != nil:
		stop = "canceled"
		if len(result.Turns) == 0 {
			result.Status, result.TotalMS = "skipped", 0
		}
	case ctx.Err() != nil && result.Edits == 0 && result.Status != "passed" && result.Status != "incorrect":
		result.Status = "deadline"
	}
	// A late valid answer remains a correct answer. Timeliness is a
	// separate measurement. A timeout without an answer is a failure.
	result.measure(c.FirstMS, c.TotalMS)
	return result, stop
}
