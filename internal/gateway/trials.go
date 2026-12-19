package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"
	"time"

	cases "llmr.local/eval/fixture"
	"llmr.local/internal/relay"
	"llmr.local/pkg/route"
)

// The Chat relay has already validated stream order and finish markers. Keep
// only plain assistant text for the independent grader, in memory for one turn.
type gradeSink struct {
	sink
	text    strings.Builder
	invalid bool
}

func (s *gradeSink) Write(frame []byte) (int, error) {
	var payload bytes.Buffer
	for _, line := range bytes.Split(frame, []byte{'\n'}) {
		if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			payload.Write(data)
			payload.WriteByte('\n')
		}
	}
	data := bytes.TrimSpace(payload.Bytes())
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return len(frame), nil
	}
	var event struct {
		Choices []struct {
			Delta struct {
				Content string            `json:"content"`
				Tools   []json.RawMessage `json:"tool_calls"`
				Call    json.RawMessage   `json:"function_call"`
				Refusal string            `json:"refusal"`
			}
		}
	}
	if json.Unmarshal(data, &event) != nil {
		s.invalid = true
		return len(frame), nil
	}
	for _, c := range event.Choices {
		d := c.Delta
		if len(d.Tools) > 0 || len(d.Call) > 0 && string(d.Call) != "null" || d.Refusal != "" || s.text.Len()+len(d.Content) > 256<<10 {
			s.invalid = true
			continue
		}
		s.text.WriteString(d.Content)
	}
	return len(frame), nil
}

func simulated(t cases.Task, i, n int) route.Observation {
	// Deliberately scripted controls. Demonstrate how different winners by
	// family can change the economics without creating production evidence.
	row := route.Observation{Task: t.ID, Family: t.Family, ID: []string{"sample_ref", "sample_small"}[i], FirstMS: float64(220 + 37*(n%7)), TotalMS: float64(850 + 85*(n%8))}
	price := .006 + float64(n%4)*.0003
	answer := t.Example
	if i == 1 {
		price *= .36
		row.FirstMS *= .6
		row.TotalMS *= .72
		if t.Family == "code" && n%3 == 0 || t.Family == "challenge" && n%2 == 0 {
			answer = t.Wrong
		}
	} else if n == 2 || n == 26 {
		answer = t.Wrong
	}
	if n == 16 && i == 1 {
		row.FirstMS = 2500
		row.TotalMS = 3500
	}
	row.CostUSD = &price
	row.Correct = t.Grade(answer) == nil
	row.Checked = invoiceCheck(t, answer)
	row.OnTime = row.FirstMS <= 2000 && row.TotalMS <= 15000
	if !row.Correct {
		row.Failure = "incorrect"
	} else if !row.OnTime {
		row.Failure = "deadline"
	}
	return row
}

// Return an empty observation for admission failures. Submitted failures are
// counted, including their charges. No retries, speculative calls or fallbacks.
func (g *Gateway) trial(ctx context.Context, b *batch, i, n int) (route.Observation, error) {
	var row route.Observation
	sel, err := g.currentTarget(b, i)
	if err != nil {
		return row, err
	}
	t := b.fixtures[n]
	if b.Suite == "demo" {
		return row, errors.New("invalid comparison target")
	}
	body := testBody(t, b.Limit)
	start := time.Now()
	select {
	case g.inflight <- struct{}{}:
		defer func() { <-g.inflight }()
	default:
		return row, errors.New("The gateway is busy. A comparison cannot safely start another call.")
	}
	request := (&http.Request{Header: http.Header{}}).WithContext(ctx)
	rec := newReceipt(sel, true)
	v, denied := g.admit(request, sel, body, &rec, nil, false)
	if denied != nil {
		return row, errors.New(denied.detail)
	}
	s := &gradeSink{sink: sink{http.Header{}}}
	wait := time.Since(start)
	child, cancel := v.context(ctx, sel, time.Duration(b.Total)*time.Millisecond-wait)
	result := relay.Forward(child, s, body, sel.target)
	expired := child.Err() != nil
	cancel()
	rec.finish(result, sel.model)
	v.settle(&rec)
	row = route.Observation{Task: t.ID, Family: t.Family, ID: sel.ID, TotalMS: float64(time.Since(start).Nanoseconds()) / 1e6}
	if result.FirstMS > 0 {
		row.FirstMS = result.FirstMS + float64(wait.Nanoseconds())/1e6
	}
	row.TotalMS = max(row.TotalMS, row.FirstMS)
	row.OnTime = !expired && result.Completed && row.FirstMS > 0 && row.FirstMS <= float64(b.First) && row.TotalMS <= float64(b.Total)
	if result.Completed && result.UsageKnown {
		row.CostUSD = rec.Cost
	}
	if !result.Completed {
		row.Failure = result.Reason
		if result.Status == 401 || result.Status == 403 || result.Status == 429 {
			return row, fmt.Errorf("Provider returned HTTP %d. Stopped without retry. Check credentials and quota before a new test.", result.Status)
		}
	} else if s.invalid || result.Finish != "stop" || !result.HasText {
		row.OnTime = false
		row.Failure = "incomplete"
	} else if t.Grade(s.text.String()) != nil {
		row.Failure = "incorrect"
	} else {
		row.Correct = true
		if !row.OnTime {
			row.Failure = "deadline"
		}
	}
	if b.Suite != "holdout" {
		answer := ""
		if result.Completed && !s.invalid && result.Finish == "stop" && result.HasText {
			answer = s.text.String()
		}
		row.Checked = invoiceCheck(t, answer)
	}
	if result.UsageKnown && (result.Output > b.Limit || result.Input > len(body)+len(sel.Model)+1024) {
		return row, errors.New("Reported usage exceeded the approved input or generation bound. Further calls stopped.")
	}
	return row, nil
}

func (g *Gateway) executeComparison(ctx context.Context, b *batch, r Run) {
	var observations []route.Observation
	var knownCost float64
	var pending, unknown int64
	var unpriced bool
	for _, arm := range b.reserves {
		for _, amount := range arm {
			pending += amount
		}
	}
	var failure error
	// Rotate the starting model on every task to balance effects of order.
outer:
	for n, t := range b.fixtures {
		for offset := range b.Models {
			if ctx.Err() != nil {
				break outer
			}
			i := (n + offset) % len(b.Models)
			var row route.Observation
			if b.Suite == "demo" {
				row = simulated(t, i, n)
			} else {
				row, failure = g.trial(ctx, b, i, n)
			}
			if row.ID == "" {
				break outer
			}
			if b.Suite == "study" {
				row.Group = b.groups[n]
				shape := taskShape(t)
				row.Shape = &shape
			}
			observations = append(observations, row)
			r.Done++
			if row.CostUSD != nil {
				knownCost += *row.CostUSD
			} else {
				unpriced = true
			}
			if b.Suite != "demo" {
				amount := b.reserves[i][n]
				pending -= amount
				if row.CostUSD == nil {
					unknown += amount
				}
				if row.CostUSD != nil && math.Round(*row.CostUSD*1e9) > float64(amount) {
					failure = errors.New("Reported spend exceeded its reservation. No further tests were sent.")
				}
			}
			r.Held = float64(unknown+pending) / 1e9
			if !unpriced && b.Suite != "demo" {
				r.Cost = &knownCost
			} else {
				r.Cost = nil
			}
			if err := g.lab.saveRun(r, &row); err != nil {
				log.Print(testStorage)
				return
			}
			if failure != nil {
				break outer
			}
		}
	}
	now := time.Now().UTC()
	r.Finished = &now
	r.Held = float64(unknown) / 1e9
	if !unpriced {
		r.Cost = &knownCost
	}
	switch {
	case ctx.Err() != nil:
		r.Status = "canceled"
		r.Detail = "Comparison canceled. Unsent work was released. Any unresolved charges remain held."
	case failure != nil || r.Done != r.Calls:
		r.Status = "failed"
		r.Detail = "Incomplete comparison. The active route is unchanged."
		if failure != nil {
			r.Detail = failure.Error()
		}
	default:
		r.Status = "complete"
		r.Scores = route.Evaluate(observations, r.Models[0].ID, b.Suite == "holdout", r.Cost)
		r.Reason = "Development results only. Use fresh independent invoice groups for qualification."
		if b.Suite == "demo" {
			zero := 0.0
			r.Cost = &zero
			r.Detail = "Simulation only. Sample prices and timings are illustrative. No inference was sent or charged."
			r.Reason = "Simulated results cannot qualify a deployment."
		} else if b.Suite == "holdout" {
			for _, score := range r.Scores {
				if score.ID == r.Models[1].ID {
					r.Eligible = score.Eligible
					r.Reason = score.Reason
				}
			}
			if r.Models[0].Local && !r.Models[1].Local {
				r.Eligible = false
				r.Reason = "A local reference cannot be replaced by a hosted deployment in this pilot."
			}
		}
	}
	if r.Status != "complete" {
		r.Reason = "An incomplete comparison cannot change routing."
	}
	if g.lab.saveRun(r, nil) != nil {
		log.Print(testStorage)
	}
}
