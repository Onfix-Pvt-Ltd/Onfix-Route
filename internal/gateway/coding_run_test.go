package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/collab"
)

// Exercise one team across all three wire formats. Intercept both HTTP
// transports before registering fake accounts, so this test stays offline.
func TestCodingMixedProviders(t *testing.T) {
	s := setupStudio(t)
	s.send("/admin/policy", s.admin, object{"local_only": false}, 200)
	var drafts, critics atomic.Int32
	stub := workspaceTransport(func(r *http.Request) (int, string) {
		body, _ := io.ReadAll(r.Body)
		text := string(body)
		if strings.Contains(text, fixtureKey) || !strings.Contains(text, "Explain the approved function.") {
			t.Error("bad task context")
		}
		switch r.URL.Host {
		case "api.openai.com":
			n := drafts.Add(1)
			answer := "first-response"
			if n == 2 {
				if !strings.Contains(text, "review-messages") || !strings.Contains(text, "review-chat") || !strings.Contains(text, "first-response") {
					t.Error("missing review handoff")
				}
				answer = "revised-solution"
			}
			if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer "+fixtureKey || n > 2 {
				t.Error("wrong OpenAI request")
			}
			return 200, "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_a","status":"completed","output":[{"id":"msg_a","type":"message","role":"assistant","content":[{"type":"output_text","text":"` + answer + `"}]}]}}` + "\n\n"
		case "api.anthropic.com":
			critics.Add(1)
			if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != fixtureKey || !strings.Contains(text, "first-response") || strings.Contains(text, "review-chat") {
				t.Error("bad Messages handoff")
			}
			return 200, `{"id":"msg_a","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"review-messages"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":7,"output_tokens":3}}`
		case "generativelanguage.googleapis.com":
			critics.Add(1)
			if !strings.HasSuffix(r.URL.Path, "/chat/completions") || !strings.Contains(text, "first-response") || strings.Contains(text, "review-messages") {
				t.Error("bad Chat handoff")
			}
			return 200, `{"choices":[{"index":0,"message":{"role":"assistant","content":"review-chat"},"finish_reason":"stop"}]}`
		}
		t.Error("unexpected provider")
		return 400, "{}"
	})
	s.hosted.Transport = stub
	s.local.Transport = stub
	members := codingCatalog(s, "openai", entry{Model: "gpt-test", Protocol: "responses"})
	members = append(members, codingCatalog(s, "anthropic", entry{Model: "claude-test", Protocol: "messages"})...)
	members = append(members, codingCatalog(s, "gemini", entry{Model: "gemini-test", Protocol: "chat"})...)
	members[1].Role = "review"
	members[2].Role = "tests"
	token := s.review("plan", codingBody("team", members))
	raw := s.post("collaborate", object{"token": token}, 200)
	if !strings.Contains(raw, "revised-solution") || strings.Contains(raw, fixtureKey) || drafts.Load() != 2 || critics.Load() != 2 {
		t.Fatal(raw)
	}
	state := s.state()
	if len(state.Receipts) != 4 || state.Pinned != "demo" {
		t.Fatal("incorrect accounting")
	}
	for _, receipt := range state.Receipts {
		b, _ := json.Marshal(receipt)
		if receipt.Status != "completed" || receipt.Attempts != 1 || strings.Contains(string(b), "first-response") || strings.Contains(string(b), "approved function") {
			t.Fatal("unexpected receipt")
		}
	}
}

func TestCodingWithheldReplies(t *testing.T) {
	for _, tc := range []struct {
		name   string
		at     int32
		status int
		text   string
	}{
		{"unsafe draft", 1, 200, "password: fake-credential-value"},
		{"unsafe review", 2, 200, "password: fake-credential-value"},
		{"provider failure", 2, 400, "private provider failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := setupStudio(t)
			members := codingCatalog(s, "lmstudio", entry{Model: "alpha", Protocol: "chat"}, entry{Model: "beta", Protocol: "chat"})
			var calls atomic.Int32
			s.local.Transport = workspaceTransport(func(r *http.Request) (int, string) {
				n := calls.Add(1)
				text := "some draft"
				if n == tc.at {
					if tc.status != 200 {
						return tc.status, `{"error":{"message":"private provider failure"}}`
					}
					text = tc.text
				}
				if n > tc.at {
					t.Error("unexpected later handoff")
				}
				return 200, fmt.Sprintf(`{"choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, text)
			})
			k := s.review("plan", codingBody("team", members))
			raw := s.post("collaborate", object{"token": k}, 200)
			if calls.Load() != tc.at || !strings.Contains(raw, `"state":"failed"`) || !strings.Contains(raw, `"done":true`) || strings.Contains(raw, tc.text) {
				t.Fatalf("unexpected failure stream: %s", raw)
			}
		})
	}
}

func TestCodingReviewerScheduling(t *testing.T) {
	steps := []codingStep{{}, {codingMember: codingMember{Role: "ui"}, group: "gpu"}, {codingMember: codingMember{Role: "tests"}, group: "gpu"}, {codingMember: codingMember{Role: "architecture"}, group: "separate"}, {}}
	started := make(chan int, 3)
	release := make([]chan struct{}, 4)
	for i := 1; i <= 3; i++ {
		release[i] = make(chan struct{})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- executeCodingSteps(ctx, steps, func(i int, draft string, reviews []collab.Feedback) (string, error) {
			if i == 0 {
				return "original", nil
			}
			if draft != "original" {
				return "", errors.New("draft changed")
			}
			if i == 4 {
				want := []collab.Feedback{{Role: "ui", Text: "1"}, {Role: "tests", Text: "2"}, {Role: "architecture", Text: "3"}}
				if !reflect.DeepEqual(reviews, want) {
					return "", fmt.Errorf("unordered reviews: %v", reviews)
				}
				return "final", nil
			}
			if len(reviews) != 0 {
				return "", errors.New("peer saw sibling review")
			}
			started <- i
			select {
			case <-release[i]:
				return fmt.Sprint(i), nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
	}()
	next := func() int {
		select {
		case n := <-started:
			return n
		case <-ctx.Done():
			t.Fatal("reviewers failed to advance")
			return 0
		}
	}
	first, second := next(), next()
	if !(first == 1 && second == 3 || first == 3 && second == 1) {
		t.Fatalf("unexpected initial calls %d, %d", first, second)
	}
	close(release[3])
	close(release[1])
	if next() != 2 {
		t.Fatal("missing serialized reviewer")
	}
	close(release[2])
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestCodingCancelStopsHandoffs(t *testing.T) {
	s := setupStudio(t)
	members := codingCatalog(s, "ollama", entry{Model: "lead", Protocol: "chat"}, entry{Model: "critic", Protocol: "chat"})
	started, stopped := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s.local.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		if calls.Add(1) != 1 {
			t.Error("unexpected handoff after cancellation")
			return 400, "{}"
		}
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			t.Error("upstream request did not cancel")
		}
		close(stopped)
		return 400, "{}"
	})
	token := s.review("plan", codingBody("team", members))
	body, _ := json.Marshal(object{"id": s.project.ID, "token": token})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/admin/studio/collaborate", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", s.base)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("provider did not start")
	}
	cancel()
	_, _ = io.Copy(io.Discard, res.Body)
	select {
	case <-stopped:
	case <-time.After(4 * time.Second):
		t.Fatal("provider remained active")
	}
	s.post("collaborate", object{"token": token}, 409)
}
