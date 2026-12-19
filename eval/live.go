package eval

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"llmr.local/internal/chat"
)

type Trial struct {
	ID       string `json:"task"`
	Family   string `json:"family"`
	Name     string `json:"profile"`
	Repeat   bool   `json:"repeat"`
	Attempts int    `json:"attempts"`
	Correct  bool   `json:"correct"`
	OnTime   bool   `json:"on_time"`
	Cost     *int64 `json:"estimated_micro_usd"`
	Failure  string `json:"failure,omitempty"`
	chat.Trace
}

type Live struct {
	Results       []Trial       `json:"results"`
	Scores        []Score       `json:"scores"`
	Ceiling       []Opportunity `json:"hindsight_only"`
	RepeatChanges int           `json:"repeat_success_changes"`
}

// RunLive is the only code path allowed to call a configured endpoint.
// Reserve the full run before the first dispatch, including repetitions.
// Every submitted call retains its reservation even on error or missing usage.
func RunLive(ctx context.Context, c Config) (Live, error) {
	var report Live
	p, err := c.Preview()
	if err != nil {
		return report, err
	}
	if !p.WithinCap {
		return report, errors.New("live run exceeds the configured cap")
	}
	clients := make([]*chat.HTTP, len(c.Models))
	for i, m := range c.Models {
		if strings.HasPrefix(m.Model, "replace-with-") || strings.HasSuffix(p.Destinations[i].Origin, ".invalid") {
			return report, fmt.Errorf("replace example values for %s before live trials", m.Name)
		}
		key := ""
		if m.KeyEnv != "" {
			key = os.Getenv(m.KeyEnv)
			if key == "" {
				return report, fmt.Errorf("missing credential for profile %s", m.Name)
			}
		}
		client, err := chat.NewHTTP(m.Base, key)
		if err != nil {
			return report, err
		}
		defer client.Close()
		clients[i] = client
	}
	seen := map[string]bool{}
	for j, t := range trials() {
		for offset := range c.Models {
			if ctx.Err() != nil {
				return report, ctx.Err()
			}
			i := (j + offset) % len(c.Models)
			m := c.Models[i]
			clock, cancel := context.WithTimeout(ctx, time.Duration(c.TotalMS)*time.Millisecond)
			r := submit(clock, clients[i], t, m.Model, c.MaxOutput, nil)
			expired := clock.Err() != nil
			cancel()
			row := Trial{ID: t.ID, Family: t.Family, Name: m.Name, Repeat: seen[t.ID], Attempts: 1, Trace: r.Trace}
			// Only known protocol values belong in reports.
			switch row.Finish {
			case "", "stop", "tool_calls", "length", "content_filter":
			default:
				row.Finish = "other"
			}
			row.OnTime = !expired && r.Done && r.FirstMS > 0 && r.FirstMS <= float64(c.FirstMS) && r.TotalMS <= float64(c.TotalMS)
			switch {
			case expired:
				row.Failure = "deadline"
			case r.Err != nil:
				row.Failure = "transport"
				var status chat.HTTPError
				if errors.As(r.Err, &status) {
					row.Failure = status.Error()
				}
			case !complete(r):
				row.Failure = "incomplete"
			case t.Grade(r.Text) != nil:
				row.Failure = "incorrect"
			default:
				row.Correct = true
				if !row.OnTime {
					row.Failure = "deadline"
				}
			}
			if r.Input < 0 || r.Output < 0 || r.Input > inputBound || r.Output > c.MaxOutput {
				report.Results = append(report.Results, row)
				return report, errors.New("provider usage outside declared bounds, stopping")
			}
			if (r.Input > 0 && r.Output > 0) || (*m.InputRate == 0 && *m.OutputRate == 0) {
				cost := m.cost(r.Input, r.Output)
				row.Cost = &cost
			}
			report.Results = append(report.Results, row)
			var status chat.HTTPError
			if errors.As(r.Err, &status) && (status == 401 || status == 403 || status == 429) {
				return report, fmt.Errorf("stopping after %s for %s", status.Error(), m.Name)
			}
		}
		seen[t.ID] = true
	}
	report.summarize(c.Models)
	return report, nil
}

type Score struct {
	Family     string   `json:"family"`
	Profile    string   `json:"profile"`
	Tasks      int      `json:"tasks"`
	Correct    int      `json:"correct"`
	OnTime     int      `json:"on_time"`
	Successful int      `json:"correct_and_on_time"`
	Unknown    int      `json:"unpriced_calls"`
	Total      *int64   `json:"total_micro_usd"`
	PerSuccess *float64 `json:"micro_usd_per_success"`
}

type Opportunity struct {
	Family         string   `json:"family"`
	Profile        string   `json:"fixed_profile"`
	Solved         int      `json:"solved_by_any"`
	Extra          int      `json:"additional_successes_possible"`
	MatchedSavings *float64 `json:"savings_fraction_on_fixed_successes"`
}

func (r *Live) summarize(models []Model) {
	primary := map[[2]string]bool{}
	for _, row := range r.Results {
		k := [2]string{row.ID, row.Name}
		success := row.Correct && row.OnTime
		if !row.Repeat {
			primary[k] = success
		} else if primary[k] != success {
			r.RepeatChanges++
		}
	}
	for _, family := range []string{"all", "invoice", "code", "challenge"} {
		best := map[string]int64{}
		known := true
		for _, row := range r.Results {
			if row.Repeat || (family != "all" && row.Family != family) {
				continue
			}
			if row.Cost == nil {
				known = false
			}
			if !row.Correct || !row.OnTime {
				continue
			}
			cost := int64(0)
			if row.Cost != nil {
				cost = *row.Cost
			}
			if prev, ok := best[row.ID]; !ok || cost < prev {
				best[row.ID] = cost
			}
		}
		for _, model := range models {
			s := Score{Family: family, Profile: model.Name}
			var total, fixed, optimistic int64
			for _, row := range r.Results {
				if row.Name != model.Name || row.Repeat || (family != "all" && row.Family != family) {
					continue
				}
				s.Tasks++
				if row.Cost != nil {
					total += *row.Cost
				} else {
					s.Unknown++
				}
				if row.Correct {
					s.Correct++
				}
				if row.OnTime {
					s.OnTime++
				}
				if row.Correct && row.OnTime {
					s.Successful++
					if row.Cost != nil {
						fixed += *row.Cost
					}
					optimistic += best[row.ID]
				}
			}
			if s.Unknown == 0 {
				s.Total = &total
				if s.Successful > 0 {
					v := float64(total) / float64(s.Successful)
					s.PerSuccess = &v
				}
			}
			r.Scores = append(r.Scores, s)
			o := Opportunity{Family: family, Profile: model.Name, Solved: len(best), Extra: len(best) - s.Successful}
			if known && fixed > 0 {
				v := 1 - float64(optimistic)/float64(fixed)
				o.MatchedSavings = &v
			}
			r.Ceiling = append(r.Ceiling, o)
		}
	}
}
