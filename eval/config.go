package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"regexp"
	"strings"

	"llmr.local/eval/fixture"
	"llmr.local/internal/chat"
)

// Config is operator supplied. All cost accounting is in integer micro-USD.
// Rates expressed as USD/million tokens are numerically micro-USD/token.
type Config struct {
	Cap       *int64  `json:"cap_micro_usd"`
	FirstMS   int     `json:"first_ms"`
	TotalMS   int     `json:"completion_ms"`
	MaxOutput int     `json:"max_tokens"`
	Models    []Model `json:"models"`
}

type Model struct {
	Name       string   `json:"name"`
	Base       string   `json:"base_url"`
	Model      string   `json:"model"`
	KeyEnv     string   `json:"key_env,omitempty"`
	InputRate  *float64 `json:"input_usd_per_million"`
	OutputRate *float64 `json:"output_usd_per_million"`
	Fixed      int64    `json:"fixed_micro_usd,omitempty"`
}

type Estimate struct {
	Name       string  `json:"name"`
	Model      string  `json:"model"`
	Origin     string  `json:"origin"`
	Calls      int     `json:"calls"`
	Ceiling    int64   `json:"ceiling_micro_usd"`
	InputRate  float64 `json:"input_usd_per_million"`
	OutputRate float64 `json:"output_usd_per_million"`
	Fixed      int64   `json:"fixed_micro_usd"`
}
type Preview struct {
	Destinations []Estimate `json:"destinations"`
	FirstMS      int        `json:"first_ms"`
	TotalMS      int        `json:"completion_ms"`
	InputBound   int        `json:"assumed_max_input_tokens"`
	MaxTokens    int        `json:"max_tokens"`
	Cap          int64      `json:"cap_micro_usd"`
	Ceiling      int64      `json:"ceiling_micro_usd"`
	WithinCap    bool       `json:"within_cap"`
}

// This ceiling is conditional on the operator's prices and provider honoring
// the output limit. The small fixed fixtures also have a byte-size preflight.
const inputBound = 4096

var label = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)

func ReadConfig(path string) (Config, error) {
	var c Config
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF {
		return c, errors.New("expected one configuration object with known fields")
	}
	return c, nil
}

func (m Model) cost(in, out int) int64 {
	return m.Fixed + int64(math.Ceil(float64(in)*(*m.InputRate)+float64(out)*(*m.OutputRate)))
}

func trials() []fixture.Task {
	var primary, repeats []fixture.Task
	for _, t := range tasks() {
		if t.Fault != "" {
			continue
		}
		primary = append(primary, t)
		switch t.ID {
		case "invoice-04", "invoice-07", "code-04", "edge-03":
			repeats = append(repeats, t)
		}
	}
	return append(primary, repeats...)
}

func (c Config) Preview() (Preview, error) {
	var p Preview
	if c.Cap == nil || *c.Cap < 0 || c.FirstMS <= 0 || c.TotalMS < c.FirstMS || c.TotalMS > 600000 || c.MaxOutput < 16 || c.MaxOutput > 8192 || len(c.Models) == 0 || len(c.Models) > 12 {
		return p, errors.New("provide a nonnegative cap, 1..12 models, 16..8192 output tokens and positive ordered deadlines up to 600000 ms")
	}
	p = Preview{Cap: *c.Cap, FirstMS: c.FirstMS, TotalMS: c.TotalMS, InputBound: inputBound, MaxTokens: c.MaxOutput}
	selected := trials()
	seen := map[string]bool{}
	for _, m := range c.Models {
		if !label.MatchString(m.Name) || seen[m.Name] || strings.TrimSpace(m.Model) == "" || len(m.Model) > 200 || (m.KeyEnv != "" && !label.MatchString(m.KeyEnv)) {
			return p, errors.New("invalid or duplicate profile name, model or key variable")
		}
		seen[m.Name] = true
		if m.InputRate == nil || m.OutputRate == nil || !validRate(*m.InputRate) || !validRate(*m.OutputRate) || m.Fixed < 0 || m.Fixed > 1000000000 {
			return p, fmt.Errorf("%s needs explicit nonnegative prices", m.Name)
		}
		client, err := chat.NewHTTP(m.Base, "")
		if err != nil {
			return p, err
		}
		client.Close()
		u, _ := url.Parse(m.Base)
		for _, t := range selected {
			if len(body(t, m.Model, c.MaxOutput))+512 > inputBound {
				return p, errors.New("input exceeds the reserved bound")
			}
		}
		worst := int64(len(selected)) * m.cost(inputBound, c.MaxOutput)
		p.Ceiling += worst
		p.Destinations = append(p.Destinations, Estimate{m.Name, m.Model, u.Scheme + "://" + u.Host, len(selected), worst, *m.InputRate, *m.OutputRate, m.Fixed})
	}
	p.WithinCap = p.Ceiling <= p.Cap
	return p, nil
}

func validRate(x float64) bool { return x >= 0 && x <= 1e6 }
