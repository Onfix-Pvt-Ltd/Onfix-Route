// Package route makes a deterministic decision over a bounded snapshot.
// The fixed policy intentionally has no automatic downgrades, fallbacks or scoring.
package route

import (
	"errors"
	"net/url"
	"time"
)

type Model struct {
	Connection      string   `json:"connection,omitempty"`
	Protocol        string   `json:"protocol"`
	GPUGroup        string   `json:"gpu_group"`
	GPUSlots        int      `json:"gpu_slots"`
	BudgetUSD       float64  `json:"budget_usd"`
	OutputLimit     int      `json:"output_limit"`
	DeadlineSeconds int      `json:"deadline_seconds"`
	Revision        string   `json:"revision,omitempty"`
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Kind            string   `json:"kind"`
	BaseURL         string   `json:"base_url"`
	Model           string   `json:"model"`
	KeyEnv          string   `json:"key_env"`
	Temporary       bool     `json:"temporary,omitempty"`
	HasKey          bool     `json:"has_key"`
	NeedsKey        bool     `json:"needs_key"`
	Local           bool     `json:"local"`
	Verified        bool     `json:"verified"`
	InputRate       *float64 `json:"input_rate"`
	OutputRate      *float64 `json:"output_rate"`
}

type Profile struct {
	Pinned    string `json:"pinned"`
	LocalOnly bool   `json:"local_only"`
}

type Exclusion struct {
	Label  string `json:"label"`
	Reason string `json:"reason"`
}

type Decision struct {
	PilotPercent int         `json:"pilot_percent,omitempty"`
	Experiment   string      `json:"experiment,omitempty"`
	Workload     string      `json:"workload,omitempty"`
	Shadow       string      `json:"shadow,omitempty"`
	Expires      *time.Time  `json:"expires_at,omitempty"`
	ID           string      `json:"id"`
	Label        string      `json:"label"`
	Model        string      `json:"model"`
	Destination  string      `json:"destination"`
	Local        bool        `json:"local"`
	Demo         bool        `json:"demo"`
	Reason       string      `json:"reason"`
	Exclusions   []Exclusion `json:"exclusions"`
}

var (
	ErrLocal  = errors.New("Local only is on. Choose a loopback model or change the destination policy first.")
	ErrKey    = errors.New("This model needs a credential. Update its key or restart with its environment variable set.")
	ErrVerify = errors.New("Verify a streamed reply before using this model.")
	ErrAbsent = errors.New("The selected model is unavailable. Choose another model.")
)

// Plan also handles the administrator's explicit verification of a single
// unverified connection. This can waive only the prior verification check.
func Plan(p Profile, models []Model, verifyID string) (Decision, error) {
	target := p.Pinned
	if verifyID != "" {
		target = verifyID
	}
	d := Decision{Exclusions: []Exclusion{}}
	var blocked error = ErrAbsent
	for _, m := range models {
		var why error
		switch {
		case p.LocalOnly && !m.Local:
			why = ErrLocal
		case m.NeedsKey:
			why = ErrKey
		case !m.Verified && m.ID != verifyID:
			why = ErrVerify
		}
		if m.ID != target {
			reason := "Another model is pinned."
			if why != nil {
				reason = why.Error()
			}
			d.Exclusions = append(d.Exclusions, Exclusion{m.Label, reason})
			continue
		}
		d.ID, d.Label, d.Model, d.Destination, d.Local, d.Demo = m.ID, m.Label, m.Model, m.BaseURL, m.Local, m.Kind == "demo"
		// Only expose the origin to inference clients and the receipt store.
		// Private deployments sometimes include tenant IDs in the base path.
		if u, err := url.Parse(m.BaseURL); err == nil && u.Host != "" {
			d.Destination = u.Scheme + "://" + u.Host
		}
		d.Reason = "Pinned by you. Model quality is unverified."
		if d.Demo {
			d.Destination = "Built-in demo"
			d.Reason = "Simulated on this device. No model provider receives this request."
		}
		if verifyID != "" {
			d.Reason = "One connection check requested by you. The active model stays unchanged."
		}
		blocked = why
	}
	if blocked != nil {
		d.Reason = blocked.Error()
	}
	return d, blocked
}
