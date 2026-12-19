package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const geminiBase = "https://generativelanguage.googleapis.com/v1beta/openai"
const openAIBase = "https://api.openai.com/v1"

type provider struct {
	base, protocol string
	local          bool
}

var providers = map[string]provider{
	"openai":    {openAIBase, "responses", false},
	"chatgpt":   {openAIBase, "responses", false},
	"anthropic": {"https://api.anthropic.com/v1", "messages", false},
	"gemini":    {geminiBase, "chat", false},
	"ollama":    {"http://127.0.0.1:11434/v1", "chat", true},
	"llamacpp":  {"http://127.0.0.1:8080/v1", "chat", true},
	"lmstudio":  {"http://127.0.0.1:1234/v1", "chat", true},
}

const maxCatalog = 2048

// Classify an untrusted response into fixed copy. Never log, relay or persist
// upstream error strings, which can contain an echoed key or private prompt.
func providerIssue(status int, body io.Reader) string {
	_, detail := providerFailure(status, body)
	return detail
}

func providerFailure(status int, body io.Reader) (string, string) {
	var payload struct {
		Error struct {
			Message string
			Code    any
			Type    string
			Status  string
		}
	}
	if body != nil {
		_ = json.NewDecoder(io.LimitReader(body, 32<<10)).Decode(&payload)
	}
	e := payload.Error
	detail := strings.ToLower(fmt.Sprint(e.Code, " ", e.Type, " ", e.Status, " ", e.Message))
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(detail, p) {
				return true
			}
		}
		return false
	}
	switch {
	case status == 401 || has("api_key_invalid", "invalid_api_key", "api key not valid", "invalid x-api-key", "unauthenticated", "revoked_token"):
		return "credential_rejected", "Credential rejected. Reconnect the provider with a valid key or sign in again."
	case has("subscription_sharing_usage_limit_exceeded", "subscription_sharing_usage_unavailable"):
		return "subscription_sharing_usage_limit_exceeded", "ChatGPT plan usage is unavailable or at its limit. Check app access and usage in ChatGPT settings."
	case has("credit balance", "insufficient credit", "out of credits", "insufficient_quota", "billing_hard_limit", "spend limit", "spending limit", "monthly budget"):
		return "insufficient_quota", "Insufficient API credits or spending limit reached. Check the provider's billing settings."
	case status == 402 || has("billing_error", "payment required", "billing account"):
		return "billing_required", "Billing is required. Check the API project's billing settings."
	case has("context_length_exceeded", "context window", "maximum context length", "prompt is too long"):
		return "context_length_exceeded", "This conversation is too long for the model. Shorten the message or start a new chat."
	case status == 403:
		return "access_denied", "Access denied. Check project permissions and model access."
	case status == 429 || has("resource_exhausted", "rate_limit"):
		return "rate_limit_exceeded", "Rate or quota limit reached. Check your plan or wait for the limit to reset."
	case status == 404 || has("model_not_found", "unsupported_model", "unknown model"):
		return "model_not_found", "Model or endpoint unavailable. Refresh models and check the selected protocol."
	case status >= 300 && status < 400:
		return "provider_redirect", "Provider redirected the request. LLMR did not follow the redirect."
	case status == 408 || status == 504:
		return "provider_timeout", "The provider timed out. The request may have been processed. Check Activity before sending again."
	case status >= 500:
		return "provider_unavailable", "Provider temporarily unavailable. Try again later."
	default:
		return "request_rejected", "Provider rejected the request. Check model support and account settings."
	}
}

func allowedTextModel(name, id string, methods []string) bool {
	low := strings.ToLower(id)
	for _, part := range []string{"embedding", "embed-", "-tts", "-transcribe", "whisper", "moderation", "dall-e", "-image", "imagen-", "music-", "-audio", "-realtime", "-live", "sora-", "veo-", "-search-api", "video-", "-deep-research", "-speech", "-robotics"} {
		if strings.Contains(low, part) {
			return false
		}
	}
	if name == "gemini" {
		for _, v := range methods {
			if v == "generateContent" {
				return true
			}
		}
		return false
	}
	if name == "openai" {
		return strings.HasPrefix(low, "gpt-") || strings.HasPrefix(low, "chatgpt-") || strings.HasPrefix(low, "ft:") ||
			(len(low) > 1 && low[0] == 'o' && low[1] >= '0' && low[1] <= '9')
	}
	return true
}

type providerPage struct {
	Data []struct {
		ID        string
		Label     string `json:"display_name"`
		MaxTokens *int   `json:"max_tokens"`
	}
	HasMore bool   `json:"has_more"`
	Last    string `json:"last_id"`
	Next    string `json:"nextPageToken"`
	Models  []struct {
		Name, DisplayName, Slug, Visibility string
		Label                               string   `json:"display_name"`
		Methods                             []string `json:"supportedGenerationMethods"`
		OutputLimit                         *int     `json:"outputTokenLimit"`
	}
}

func listPage(ctx context.Context, c *http.Client, name, key, cursor string) (providerPage, error) {
	var page providerPage
	addr := providers[name].base + "/models"
	args := url.Values{}
	switch name {
	case "gemini":
		addr = "https://generativelanguage.googleapis.com/v1beta/models"
		args.Set("pageSize", "100")
		if cursor != "" {
			args.Set("pageToken", cursor)
		}
	case "anthropic":
		args.Set("limit", "100")
		if cursor != "" {
			args.Set("after_id", cursor)
		}
	}
	if len(args) > 0 {
		addr += "?" + args.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return page, errors.New("Invalid catalog endpoint.")
	}
	switch name {
	case "gemini":
		req.Header.Set("x-goog-api-key", key)
	case "anthropic":
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", messagesVersion)
	default:
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.Do(req)
	if err != nil {
		return page, errors.New("Could not reach the provider. Check connectivity and hosted access.")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return page, errors.New(providerIssue(res.StatusCode, res.Body))
	}
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &page) != nil {
		return page, errors.New("Invalid or oversized model catalog.")
	}
	return page, nil
}

func (g *Gateway) catalog(ctx context.Context, name, key string) ([]entry, error) {
	spec, ok := providers[name]
	if !ok {
		return nil, errors.New("Unknown provider.")
	}
	seen := map[string]bool{}
	items := []entry{}
	add := func(id, label string, limit *int) {
		if !validName(id, 200) || strings.TrimSpace(id) != id || seen[id] || (key != "" && strings.Contains(id, key)) {
			return
		}
		if !validName(label, 160) || (key != "" && strings.Contains(label, key)) {
			label = id
		}
		seen[id] = true
		proto := spec.protocol
		if name == "openai" && (strings.HasPrefix(id, "gpt-3.5") || strings.HasPrefix(id, "gpt-4-0")) {
			proto = "chat"
		}
		e := entry{Model: id, Label: label, Protocol: proto}
		if limit != nil {
			e.OutputLimit = *limit
			if *limit <= 0 {
				e.Unsupported = "This listing has no usable text output allowance. Refresh the catalog or choose another model."
			}
		}
		e.preflight(name)
		items = append(items, e)
	}
	if spec.local {
		list, err := discoverRuntime(ctx, g.local, name)
		if err != nil {
			return nil, err
		}
		for _, id := range list {
			add(id, id, nil)
		}
	} else {
		if key == "" {
			return nil, errors.New("Reconnect this provider first.")
		}
		cursor := ""
		pages := map[string]bool{}
		for n := 0; ; n++ {
			if n >= 24 || pages[cursor] || len(cursor) > 2048 {
				return nil, errors.New("Incomplete provider catalog. Kept the previous list.")
			}
			pages[cursor] = true
			page, err := listPage(ctx, g.hosted, name, key, cursor)
			if err != nil {
				return nil, err
			}
			cursor = ""
			switch name {
			case "gemini":
				for _, row := range page.Models {
					id := strings.TrimPrefix(row.Name, "models/")
					if allowedTextModel(name, id, row.Methods) {
						add(id, row.DisplayName, row.OutputLimit)
					}
				}
				cursor = page.Next
			case "chatgpt":
				for _, row := range page.Models {
					if row.Visibility == "list" {
						add(row.Slug, row.Label, nil)
					}
				}
			default:
				for _, row := range page.Data {
					if allowedTextModel(name, row.ID, nil) {
						var limit *int
						if name == "anthropic" {
							limit = row.MaxTokens
						}
						add(row.ID, row.Label, limit)
					}
				}
				if page.HasMore {
					if name != "anthropic" || page.Last == "" {
						return nil, errors.New("Incomplete model catalog. Try again later.")
					}
					cursor = page.Last
				}
			}
			if len(items) > maxCatalog {
				return nil, errors.New("Provider returned too many models.")
			}
			if cursor == "" {
				break
			}
		}
	}
	if len(items) == 0 {
		return nil, errors.New("No compatible text models found. Check the account or local runtime.")
	}
	return items, nil
}

func reconcile(old, fresh []entry) []entry {
	prior := map[string]entry{}
	for _, m := range old {
		prior[m.Model] = m
	}
	for i, m := range fresh {
		prev, exists := prior[m.Model]
		fresh[i].Fresh = len(old) > 0 && (!exists || prev.Missing)
		if exists && !prev.Missing && prev.Protocol == m.Protocol && prev.OutputLimit == m.OutputLimit && prev.Unsupported == m.Unsupported {
			fresh[i].Ready = prev.Ready
			fresh[i].Detail = prev.Detail
			fresh[i].Evidence = prev.Evidence
		}
		delete(prior, m.Model)
	}
	// One generation of tombstones explains a removal without indefinite growth.
	for _, m := range old {
		if _, ok := prior[m.Model]; ok && !m.Missing {
			m.Missing = true
			m.Fresh = false
			m.Ready = false
			m.Evidence = nil
			m.Detail = "No longer listed. Choose another model."
			fresh = append(fresh, m)
		}
	}
	return fresh
}
