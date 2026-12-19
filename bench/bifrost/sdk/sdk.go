// Package sdk adapts Bifrost's typed Go SDK to the week-one chat benchmark.
// It is deliberately restricted to an instrumented loopback provider.
package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	bifrost "github.com/maximhq/bifrost/core"
	"github.com/maximhq/bifrost/core/providers/openai"
	"github.com/maximhq/bifrost/core/schemas"
	"llmr.local/internal/chat"
)

type account struct {
	origin string
}

func (a account) GetConfiguredProviders() ([]schemas.ModelProvider, error) {
	return []schemas.ModelProvider{schemas.OpenAI}, nil
}

func (a account) GetConfigForProvider(provider schemas.ModelProvider) (*schemas.ProviderConfig, error) {
	if provider != schemas.OpenAI {
		return nil, errors.New("provider outside benchmark")
	}
	return &schemas.ProviderConfig{
		NetworkConfig: schemas.NetworkConfig{
			BaseURL:                        a.origin,
			DefaultRequestTimeoutInSeconds: 30,
			StreamIdleTimeoutInSeconds:     10,
			MaxRetries:                     0,
			MaxConnsPerHost:                256,
		},
		ConcurrencyAndBufferSize: schemas.ConcurrencyAndBufferSize{
			Concurrency: 128,
			BufferSize:  256,
		},
		ProxyConfig: &schemas.ProxyConfig{Type: schemas.NoProxy},
	}, nil
}

func (a account) GetKeysForProvider(_ context.Context, provider schemas.ModelProvider) ([]schemas.Key, error) {
	if provider != schemas.OpenAI {
		return nil, errors.New("provider outside benchmark")
	}
	return []schemas.Key{{
		ID:     "llmr-benchmark",
		Value:  *schemas.NewSecretVar("llmr-test-key"),
		Models: schemas.WhiteList{"*"},
		Weight: 1,
	}}, nil
}

type transport struct {
	client    *bifrost.Bifrost
	closed    atomic.Bool
	closeOnce sync.Once
}

var _ chat.Transport = (*transport)(nil)

// New configures a single OpenAI provider on a literal loopback IP, with no
// provider fallbacks, proxy, or configured retries. baseURL must end in /v1;
// Bifrost itself appends the versioned operation path to the origin.
func New(baseURL string) (chat.Transport, error) {
	origin, err := loopbackOrigin(baseURL)
	if err != nil {
		return nil, err
	}
	client, err := bifrost.Init(context.Background(), schemas.BifrostConfig{
		Account:         account{origin: origin},
		Logger:          bifrost.NewNoOpLogger(),
		InitialPoolSize: 256,
	})
	if err != nil {
		return nil, fmt.Errorf("initialize Bifrost: %w", err)
	}
	return &transport{client: client}, nil
}

func loopbackOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "http" && u.User == nil &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" &&
		u.RawPath == "" && strings.TrimSuffix(u.Path, "/") == "/v1" {
		ip := net.ParseIP(u.Hostname())
		port, portErr := strconv.Atoi(u.Port())
		if ip != nil && ip.IsLoopback() && portErr == nil && port > 0 && port <= 65535 {
			return "http://" + u.Host, nil
		}
	}
	return "", errors.New("Bifrost benchmark requires http://<literal loopback IP>:<port>/v1")
}

// Stream supports the benchmark's single-choice text and function-tool
// requests. The common Event contract does not carry a choice or tool index,
// so requests for parallel tool calls are outside this adapter's coverage.
func (t *transport) Stream(ctx context.Context, body []byte, emit func(chat.Event) error) error {
	if t.closed.Load() {
		return errors.New("Bifrost adapter closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	req, err := decodeRequest(body)
	if err != nil {
		return err
	}
	bc, cancel := schemas.NewBifrostContextWithCancel(ctx)
	defer cancel()
	stream, sdkErr := t.client.ChatCompletionStreamRequest(bc, req)
	if sdkErr != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		return providerError(sdkErr)
	}
	if stream == nil {
		return errors.New("Bifrost returned no stream")
	}
	finished := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case chunk, ok := <-stream:
			if err := ctx.Err(); err != nil {
				return err
			}
			if !ok {
				terminal, _ := bc.Value(schemas.BifrostContextKeyStreamEndIndicator).(bool)
				if !terminal || !finished {
					return errors.New("Bifrost stream closed without a terminal finish")
				}
				return emit(chat.Event{Done: true})
			}
			if chunk == nil || schemas.IsStreamCommitMarker(chunk) {
				continue
			}
			if chunk.BifrostError != nil {
				return providerError(chunk.BifrostError)
			}
			response := chunk.BifrostChatResponse
			if response == nil {
				return errors.New("unexpected Bifrost response type")
			}
			for _, choice := range response.Choices {
				if choice.Index != 0 {
					return errors.New("multi-choice stream is unsupported")
				}
				if choice.ChatStreamResponseChoice != nil && choice.Delta != nil {
					if err := sendDelta(choice.Delta, emit); err != nil {
						return err
					}
				}
				if reason := value(choice.FinishReason); reason != "" {
					finished = true
					if err := emit(chat.Event{Finish: reason}); err != nil {
						return err
					}
				}
			}
			usage := response.Usage
			if usage != nil && usage.Estimation == nil &&
				(usage.PromptTokens > 0 || usage.PromptTokensExplicitZero) &&
				(usage.CompletionTokens > 0 || usage.CompletionTokensExplicitZero) {
				if err := emit(chat.Event{Input: usage.PromptTokens, Output: usage.CompletionTokens}); err != nil {
					return err
				}
			}
		}
	}
}

func (t *transport) Close() {
	t.closeOnce.Do(func() {
		t.closed.Store(true)
		t.client.Shutdown()
	})
}

func providerError(e *schemas.BifrostError) error {
	// Provider errors can contain echoed prompt text. The benchmark categorizes
	// the HTTP status without copying provider-controlled text to its reports.
	if e.StatusCode != nil {
		return fmt.Errorf("Bifrost provider error (HTTP %d)", *e.StatusCode)
	}
	return errors.New("Bifrost request or stream failed")
}

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func sendDelta(d *schemas.ChatStreamResponseChoiceDelta, emit func(chat.Event) error) error {
	if value(d.Refusal) != "" || d.Audio != nil || len(d.Images) != 0 || len(d.Annotations) != 0 ||
		len(d.ExtraContent) != 0 || len(d.Context) != 0 {
		return errors.New("unsupported delta in text/function benchmark")
	}
	if len(d.ToolCalls) > 1 {
		return errors.New("parallel tool deltas are unsupported")
	}
	if err := emit(chat.Event{Text: value(d.Content)}); err != nil {
		return err
	}
	for _, call := range d.ToolCalls {
		if call.Index != 0 || call.Custom != nil ||
			(call.Type != nil && *call.Type != "function") {
			return errors.New("unsupported tool call")
		}
		if err := emit(chat.Event{
			ToolID: value(call.ID), ToolName: value(call.Function.Name),
			ToolArgs: call.Function.Arguments,
		}); err != nil {
			return err
		}
	}
	return nil
}

func decodeRequest(body []byte) (*schemas.BifrostChatRequest, error) {
	// Reject unsupported top-level fields instead of allowing Bifrost's
	// decoder to silently discard them or enable additional features.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, errors.New("invalid chat request")
	}
	for field := range fields {
		switch field {
		case "model", "messages", "stream", "max_tokens", "max_completion_tokens",
			"stream_options", "response_format", "tools", "tool_choice",
			"parallel_tool_calls", "temperature", "top_p", "seed", "n":
		default:
			return nil, errors.New("unsupported request field in benchmark")
		}
	}

	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(fields["messages"], &messages); err != nil || len(messages) == 0 {
		return nil, errors.New("benchmark requires messages")
	}
	for _, message := range messages {
		for field := range message {
			switch field {
			case "role", "content", "name", "tool_call_id", "tool_calls":
			default:
				return nil, errors.New("unsupported benchmark message field")
			}
		}
		// Reject all structured message content, including URL-bearing file,
		// image and audio parts that could otherwise cause additional egress.
		var content *string
		if raw, present := message["content"]; present && json.Unmarshal(raw, &content) != nil {
			return nil, errors.New("benchmark requires text-only messages")
		}
	}
	var wire openai.OpenAIChatRequest
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, errors.New("Bifrost could not decode chat request")
	}
	if strings.TrimSpace(wire.Model) == "" || len(wire.Messages) == 0 ||
		(wire.Stream != nil && !*wire.Stream) || (wire.N != nil && *wire.N != 1) ||
		(wire.ParallelToolCalls != nil && *wire.ParallelToolCalls) {
		return nil, errors.New("benchmark requires a model, streaming and a single choice")
	}
	if wire.StreamOptions != nil &&
		(wire.StreamOptions.IncludeObfuscation != nil ||
			(wire.StreamOptions.IncludeUsage != nil && !*wire.StreamOptions.IncludeUsage)) {
		return nil, errors.New("Bifrost overrides stream options in this SDK version")
	}
	if wire.MaxTokens != nil && wire.MaxCompletionTokens != nil {
		return nil, errors.New("ambiguous token limits")
	}
	for _, limit := range []*int{wire.MaxTokens, wire.MaxCompletionTokens} {
		if limit != nil && *limit < 16 {
			return nil, errors.New("Bifrost would raise a token limit below 16")
		}
	}
	for _, tool := range wire.Tools {
		if tool.Type != schemas.ChatToolTypeFunction {
			return nil, errors.New("only function tools are supported")
		}
	}
	req := wire.ToBifrostChatRequest(schemas.NewBifrostContext(context.Background(), schemas.NoDeadline))
	// The typed conversion interprets provider/model prefixes. The benchmark
	// controls the provider and must preserve the requested model literally.
	req.Provider = schemas.OpenAI
	req.Model = wire.Model
	req.Fallbacks = nil
	return req, nil
}
