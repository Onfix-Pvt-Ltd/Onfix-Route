package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode"

	"llmr.local/pkg/route"
)

type ModelInput struct {
	// Only the authenticated workspace catalog can attach an account.
	connection      string
	Protocol        string   `json:"protocol"`
	GPUGroup        string   `json:"gpu_group"`
	GPUSlots        int      `json:"gpu_slots"`
	BudgetUSD       float64  `json:"budget_usd"`
	OutputLimit     int      `json:"output_limit"`
	DeadlineSeconds int      `json:"deadline_seconds"`
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	BaseURL         string   `json:"base_url"`
	Model           string   `json:"model"`
	Label           string   `json:"label"`
	KeyEnv          string   `json:"key_env"`
	Secret          *string  `json:"secret,omitempty"`
	InputRate       *float64 `json:"input_rate"`
	OutputRate      *float64 `json:"output_rate"`
}

var allowedEnv = regexp.MustCompile(`^(?:[A-Z][A-Z0-9_]*_API_KEY|LLMR_PROVIDER_[A-Z0-9_]+)$`)

func validName(text string, limit int) bool {
	return strings.TrimSpace(text) != "" && len(text) <= limit && strings.IndexFunc(text, unicode.IsControl) < 0
}
func cloudModel(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, "-cloud") || strings.HasSuffix(n, ":cloud") || strings.HasSuffix(n, ":cloud-latest")
}
func (in ModelInput) validate() (route.Model, error) {
	var m route.Model
	base, local, err := normalize(in.BaseURL)
	if err != nil {
		return m, err
	}
	switch in.Kind {
	case "gemini":
		if base != geminiBase || (in.Protocol != "" && in.Protocol != "chat") {
			return m, errors.New("Use Chat Completions and the Google Gemini API base URL.")
		}
	case "ollama", "lmstudio", "llamacpp":
		if !local {
			return m, errors.New("Choose a loopback address for this local runtime.")
		}
	case "anthropic":
		if base != "https://api.anthropic.com/v1" || in.Protocol != "messages" {
			return m, errors.New("Choose Messages and https://api.anthropic.com/v1 for Anthropic.")
		}
	case "openai":
		if base != "https://api.openai.com/v1" || in.Protocol == "messages" {
			return m, errors.New("Use https://api.openai.com/v1 for OpenAI or choose a custom endpoint.")
		}
	case "custom", "vllm":
	default:
		return m, errors.New("Choose a supported runtime or a custom endpoint.")
	}
	in.Model = strings.TrimSpace(in.Model)
	if local && cloudModel(in.Model) {
		return m, errors.New("Cloud model aliases cannot be registered as loopback models.")
	}
	in.Label = strings.TrimSpace(in.Label)
	if in.Label == "" {
		in.Label = in.Model
	}
	if !validName(in.Label, 200) || !validName(in.Model, 200) {
		return m, errors.New("Provide a model ID and a short, readable label.")
	}
	if in.KeyEnv != "" && (len(in.KeyEnv) > 128 || !allowedEnv.MatchString(in.KeyEnv) || (in.Secret != nil && *in.Secret != "")) {
		return m, errors.New("Use one temporary key or an environment variable ending in _API_KEY or starting with LLMR_PROVIDER_.")
	}
	if in.Secret != nil && *in.Secret != "" && (!validName(*in.Secret, 8192) || strings.Contains(*in.Secret, " ")) {
		return m, errors.New("Remove spaces and line breaks from the key.")
	}
	if (in.InputRate == nil) != (in.OutputRate == nil) || in.InputRate != nil && (*in.InputRate < 0 || *in.OutputRate < 0 || *in.InputRate > 1e6 || *in.OutputRate > 1e6) {
		return m, errors.New("Enter both nonnegative token prices or leave both blank.")
	}
	if in.Protocol == "" {
		in.Protocol = "chat"
	}
	if in.Protocol != "chat" && in.Protocol != "responses" && in.Protocol != "messages" {
		return m, errors.New("Choose Chat Completions, Responses or Messages.")
	}
	if in.OutputLimit < 0 || in.OutputLimit > 1_000_000 || in.BudgetUSD < 0 || in.BudgetUSD > 1_000_000 || (in.BudgetUSD > 0 && (in.InputRate == nil || in.OutputLimit < 1 || in.BudgetUSD < 0.000001)) {
		return m, errors.New("A budget requires both prices and a positive output limit. Use up to one million tokens and a budget of $0.000001 to $1,000,000.")
	}
	if in.DeadlineSeconds != 0 && (in.DeadlineSeconds < 10 || in.DeadlineSeconds > 86400) {
		return m, errors.New("Choose a deadline from 10 to 86400 seconds or leave it blank.")
	}
	in.GPUGroup = strings.TrimSpace(in.GPUGroup)
	if in.GPUGroup != "" {
		if !local || !validName(in.GPUGroup, 80) || in.GPUSlots < 1 || in.GPUSlots > 32 {
			return m, errors.New("Use a named GPU group with 1 to 32 slots on a loopback model.")
		}
	} else if in.GPUSlots != 0 {
		return m, errors.New("Give the shared GPU a name before assigning slots.")
	}
	return route.Model{Protocol: in.Protocol, GPUGroup: in.GPUGroup, GPUSlots: in.GPUSlots, BudgetUSD: in.BudgetUSD, OutputLimit: in.OutputLimit, DeadlineSeconds: in.DeadlineSeconds, Revision: token("rev_")[:18], ID: in.ID, Label: in.Label, Model: in.Model, BaseURL: base, Local: local, Kind: in.Kind, KeyEnv: in.KeyEnv, InputRate: in.InputRate, OutputRate: in.OutputRate}, nil
}

func (s *store) put(in ModelInput) (route.Model, error) {
	m, err := in.validate()
	if err != nil {
		return m, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	if in.connection != "" {
		m.Connection = in.connection
		if s.linkedKey(m) == "" {
			return route.Model{}, errors.New("Connection changed. Refresh the catalog first.")
		}
		for _, saved := range cfg.Models {
			if saved.Connection == m.Connection && saved.Model == m.Model && saved.Protocol == m.Protocol {
				return route.Model{}, errors.New("This model is already in Models.")
			}
		}
	}
	for _, other := range cfg.Models {
		if m.GPUGroup != "" && other.ID != m.ID && strings.EqualFold(other.GPUGroup, m.GPUGroup) {
			if other.GPUSlots != m.GPUSlots {
				return m, errors.New("Models sharing a GPU must use the same slot count.")
			}
			m.GPUGroup = other.GPUGroup
		}
	}
	var secret string
	if in.Secret != nil {
		secret = *in.Secret
	}
	index := len(cfg.Models)
	if m.ID != "" {
		for i, old := range cfg.Models {
			if old.ID != m.ID {
				continue
			}
			if old.Kind == "demo" || old.ID == cfg.Pinned {
				return m, errors.New("Pin another model before changing the active connection.")
			}
			if old.BaseURL == m.BaseURL && m.KeyEnv == "" && in.Secret == nil {
				secret = s.temporary[m.ID]
				if old.Connection != "" && old.Model == m.Model && old.Kind == m.Kind && old.Protocol == m.Protocol {
					m.Connection = old.Connection
				}
			}
			index = i
			break
		}
		if index == len(cfg.Models) {
			return m, route.ErrAbsent
		}
		cfg.Previous = nil
	} else {
		if len(cfg.Models) >= 64 {
			return m, errors.New("Remove a saved model before adding another.")
		}
		m.ID = token("m_")[:14]
		cfg.Models = append(cfg.Models, m)
	}
	m.Temporary = secret != ""
	cfg.Models[index] = m
	if err = s.save(cfg); err != nil {
		return m, err
	}
	if secret != "" {
		s.temporary[m.ID] = secret
	} else {
		delete(s.temporary, m.ID)
	}
	return s.snapshot().Models[index], nil
}

func (g *Gateway) change(action, id string, local *bool) error {
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	old := cfg.Profile
	switch action {
	case "delete":
		if id == "demo" || id == cfg.Pinned {
			return errors.New("The demo and the active model cannot be removed.")
		}
		found := false
		for i, m := range cfg.Models {
			if m.ID == id {
				cfg.Models = append(cfg.Models[:i], cfg.Models[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			return route.ErrAbsent
		}
		cfg.Previous = nil
	case "policy":
		if local == nil {
			return errors.New("Choose a destination policy.")
		}
		cfg.LocalOnly = *local
		if cfg.LocalOnly {
			for _, m := range cfg.Models {
				if m.ID == cfg.Pinned && !m.Local {
					cfg.Pinned = "demo"
				}
			}
		}
	case "pin":
		cfg.Pinned = id
		if _, err := route.Plan(cfg.Profile, cfg.Models, ""); err != nil {
			return err
		}
	case "undo":
		if cfg.Previous == nil {
			return errors.New("No previous route to restore.")
		}
		cfg.Profile = *cfg.Previous
		if _, err := route.Plan(cfg.Profile, cfg.Models, ""); err != nil {
			return fmt.Errorf("Cannot restore this route. %w", err)
		}
		cfg.Previous = nil
	default:
		return errors.New("Unknown action.")
	}
	if action != "undo" && old != cfg.Profile {
		cfg.Previous = &old
	}
	if err := s.save(cfg); err != nil {
		return err
	}
	if action == "delete" {
		delete(s.temporary, id)
	}
	if cfg.LocalOnly && !old.LocalOnly {
		s.space.pending = nil
		clear(s.space.checks)
		g.revokeClaude()
		g.cancelHosted()
		g.hostedCtx, g.cancelHosted = context.WithCancel(context.Background())
		g.hosted.CloseIdleConnections()
	}
	return nil
}

func (g *Gateway) adminModel(w http.ResponseWriter, r *http.Request) {
	var in ModelInput
	if !bind(w, r, &in) {
		return
	}
	m, err := g.store.put(in)
	if err != nil {
		problem(w, 400, "invalid_model", err.Error())
		return
	}
	respond(w, m)
}
