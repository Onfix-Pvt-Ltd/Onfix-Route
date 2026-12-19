package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/relay"
)

// This is a local protocol exercise. No prompt is evaluated or replayed.
func demo(ctx context.Context, w http.ResponseWriter, id string, stream, usage bool) relay.Result {
	const text = "Your connection works. This simulated reply was generated on your device. Connect a model to get real answers."
	base := object{"id": "chatcmpl-" + id, "created": time.Now().Unix(), "model": "llmr-demo", "object": "chat.completion"}
	zero := object{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
	result := relay.Result{Status: 200, UsageKnown: true, Reason: "client_disconnected"}
	if !stream {
		start := time.Now()
		base["choices"] = []object{{"index": 0, "finish_reason": "stop", "message": object{"role": "assistant", "content": text}}}
		base["usage"] = zero
		respond(w, base)
		result.FirstMS = max(0.001, float64(time.Since(start).Microseconds())/1000)
	} else {
		start := time.Now()
		w.Header().Set("Content-Type", "text/event-stream")
		base["object"] = "chat.completion.chunk"
		send := func(delta object, finish any) bool {
			base["choices"] = []object{{"index": 0, "finish_reason": finish, "delta": delta}}
			if delta == nil {
				base["choices"] = []object{}
				base["usage"] = zero
			}
			b, _ := json.Marshal(base)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return false
			}
			return http.NewResponseController(w).Flush() == nil
		}
		if !send(object{"role": "assistant", "content": ""}, nil) {
			return result
		}
		words := strings.SplitAfter(text, " ")
		for i, word := range words {
			select {
			case <-ctx.Done():
				return result
			case <-time.After(40 * time.Millisecond):
			}
			if i == 0 {
				result.FirstMS = float64(time.Since(start).Microseconds()) / 1000
			}
			if !send(object{"content": word}, nil) {
				return result
			}
		}
		if !send(object{}, "stop") || usage && !send(nil, nil) {
			return result
		}
		if _, err := fmt.Fprint(w, "data: [DONE]\n\n"); err != nil {
			return result
		}
	}
	result.Completed = true
	result.Finish = "stop"
	result.Reason = "ok"
	return result
}
