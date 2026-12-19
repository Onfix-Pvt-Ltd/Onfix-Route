package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	matrixPrompt  = "private-matrix-prompt-871"
	matrixReply   = "private-matrix-reply-872"
	matrixPrivate = "private-matrix-upstream-873"
)

type matrixTransport func(*http.Request) (*http.Response, error)

func (fn matrixTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

type matrixWire struct {
	media, good, truncated, applicationError, incomplete, wrongProtocol string
}

func matrixWires() map[string]matrixWire {
	const responseDelta = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"" + matrixReply + "\"}\n\n"
	const responseDone = "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_matrix","status":"completed","output":[{"id":"msg_matrix","type":"message","role":"assistant","content":[{"type":"output_text","text":"` + matrixReply + `"}]}]}}` + "\n\n"
	const responseFailed = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_matrix","status":"failed","error":{"code":"` + matrixPrivate + `","message":"` + fixtureKey + `"}}}` + "\n\n"
	const responseIncomplete = "event: response.incomplete\ndata: " + `{"type":"response.incomplete","response":{"id":"resp_matrix","status":"incomplete","output":[],"incomplete_details":{"reason":"max_output_tokens"}}}` + "\n\n"
	const chat = `{"choices":[{"index":0,"message":{"role":"assistant","content":"` + matrixReply + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`
	const message = `{"id":"msg_matrix","type":"message","role":"assistant","model":"example","content":[{"type":"text","text":"` + matrixReply + `"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":7,"output_tokens":3}}`
	const envelope = `,"error":{"code":"` + matrixPrivate + `","message":"` + fixtureKey + `"}}`
	return map[string]matrixWire{
		"responses": {"text/event-stream", responseDone, responseDelta, responseDelta + responseFailed, responseDelta + responseIncomplete, chat},
		"messages":  {"application/json", message, message[:len(message)-1], message[:len(message)-1] + envelope, strings.Replace(message, `"end_turn"`, `"max_tokens"`, 1), chat},
		"chat":      {"application/json", chat, chat[:len(chat)-1], chat[:len(chat)-1] + envelope, strings.Replace(chat, `"stop"`, `"length"`, 1), message},
	}
}

// Every provider exercises the same user-facing send contract. Both HTTP
// clients are replaced to catch any unexpected fallback or replay offline.
func TestWorkspaceProviderMatrix(t *testing.T) {
	for _, provider := range []struct {
		name, model, protocol, url string
		local                      bool
	}{
		{"chatgpt", "example", "responses", "https://api.openai.com/v1/responses", false},
		{"openai", "gpt-example", "responses", "https://api.openai.com/v1/responses", false},
		{"openai", "gpt-3.5-turbo", "chat", "https://api.openai.com/v1/chat/completions", false},
		{"anthropic", "example", "messages", "https://api.anthropic.com/v1/messages", false},
		{"gemini", "example", "chat", "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", false},
		{"ollama", "example", "chat", "http://127.0.0.1:11434/v1/chat/completions", true},
		{"lmstudio", "example", "chat", "http://127.0.0.1:1234/v1/chat/completions", true},
		{"llamacpp", "example", "chat", "http://127.0.0.1:8080/v1/chat/completions", true},
	} {
		t.Run(provider.name+"/"+provider.protocol, func(t *testing.T) {
			f := setup(t, t.TempDir())
			f.send("/admin/login", "", object{"token": f.admin}, 200)
			if !provider.local {
				f.send("/admin/policy", "", object{"local_only": false}, 200)
			}
			key := fixtureKey
			if provider.local {
				key = ""
			}
			a := &account{
				Provider: provider.name, Revision: "matrix-connection",
				credential: credential{Key: key, Expires: time.Now().Add(time.Hour), Subject: "fixture", Client: "fixture-client"},
				Catalog:    []entry{{Model: provider.model, Label: "Matrix model", Protocol: provider.protocol}},
			}
			f.store.mu.Lock()
			err := f.store.saveAccount(provider.name, a)
			f.store.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			model := catalogFor(t, f, provider.name)[0]
			wire := matrixWires()[provider.protocol]
			type testCase struct {
				name, media, body string
				status            int
				ok                bool
			}
			cases := []testCase{
				{"declared format", wire.media, wire.good, 200, true},
				{"declared charset", wire.media + "; charset=utf-8", wire.good, 200, true},
				{"missing format", "", wire.good, 200, true},
				{"generic binary", "application/octet-stream", wire.good, 200, true},
				{"generic text", "text/plain", wire.good, 200, true},
				{"empty body", wire.media, "", 200, false},
				{"unexpected format", "text/html", "<html>" + matrixPrivate + fixtureKey + "</html>", 200, false},
				{"wrong protocol", "", wire.wrongProtocol, 200, false},
				{"malformed body", wire.media, `{"unclosed":"` + matrixPrivate + fixtureKey, 200, false},
				{"truncated reply", "", wire.truncated, 200, false},
				{"application error", wire.media, wire.applicationError, 200, false},
				{"incomplete reply", wire.media, wire.incomplete, 200, false},
				{"HTTP rejected", "application/json", `{"error":{"message":"` + matrixPrivate + fixtureKey + `"}}`, 403, false},
				{"HTTP unavailable", "application/octet-stream", matrixPrivate + fixtureKey, 503, false},
				{"HTTP status wins", wire.media, wire.good, 503, false},
				{"redirect refused", "application/json", `{"error":{"message":"` + matrixPrivate + fixtureKey + `"}}`, 302, false},
				{"transport failure", "", "", 0, false},
				{"explicit later send", wire.media, wire.good, 200, true},
			}
			if key != "" {
				// Even a complete response must be discarded if text contains a credential.
				cases = append(cases, testCase{"echoed credential", wire.media, strings.ReplaceAll(wire.good, matrixReply, fixtureKey), 200, false})
			}
			// A known retry window may block subsequent sends, so exercise it last.
			cases = append(cases, testCase{"rate limited", "application/json", `{"error":{"message":"` + matrixPrivate + fixtureKey + `"}}`, 429, false})
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					var calls atomic.Int32
					fake := matrixTransport(func(r *http.Request) (*http.Response, error) {
						calls.Add(1)
						if r.Method != http.MethodPost || r.URL.String() != provider.url || r.Header.Get("Accept") != wire.media || r.Header.Get("Content-Type") != "application/json" {
							t.Error("request did not use the selected provider endpoint and protocol")
						}
						auth, apiKey := "", ""
						if provider.name == "anthropic" {
							apiKey = key
							if r.Header.Get("anthropic-version") != messagesVersion {
								t.Error("missing Anthropic version")
							}
						} else if key != "" {
							auth = "Bearer " + key
						}
						if r.Header.Get("Authorization") != auth || r.Header.Get("x-api-key") != apiKey || r.Header.Get("x-goog-api-key") != "" || r.Header.Get("Cookie") != "" {
							t.Error("request used incorrect credentials")
						}
						var request struct {
							Model           string
							Stream          bool
							Input, Messages []chatTurn
						}
						if json.NewDecoder(r.Body).Decode(&request) != nil || request.Model != model.Model {
							t.Error("wrong provider request model or structure")
						}
						turns := request.Messages
						if provider.protocol == "responses" {
							turns = request.Input
						}
						if request.Stream != (provider.protocol == "responses") || len(turns) != 1 || turns[0] != (chatTurn{"user", matrixPrompt}) {
							t.Error("request conversation did not match the chosen protocol")
						}
						if tc.status == 0 {
							return nil, errors.New(matrixPrivate + fixtureKey)
						}
						h := http.Header{}
						if tc.media != "" {
							h.Set("Content-Type", tc.media)
						}
						if tc.status == 302 {
							h.Set("Location", "https://redirect.invalid/"+matrixPrivate)
						}
						if tc.status == 429 {
							h.Set("Retry-After", "60")
						}
						return &http.Response{Request: r, StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
					})
					f.hosted.Transport, f.local.Transport = fake, fake
					// Bind fixture assertions to the current subtest.
					current := *f
					current.t = t
					before, err := f.store.receipts()
					if err != nil {
						t.Fatal(err)
					}
					in := object{"id": model.ID, "revision": model.Revision, "messages": []chatTurn{{"user", matrixPrompt}}}
					status := 502
					if tc.ok {
						status = 200
					}
					raw := current.send(wsPath+"/send", "", in, status, "Origin", f.base)
					var out struct {
						Text, Model string
						Error       struct{ Code, Message string }
					}
					if json.Unmarshal([]byte(raw), &out) != nil || calls.Load() != 1 {
						t.Fatalf("invalid send response or attempt count %d", calls.Load())
					}
					if tc.ok {
						if out.Text != matrixReply || out.Model != model.Model || out.Error.Code != "" {
							t.Fatal("valid reply was not returned intact")
						}
					} else if out.Text != "" || out.Error.Code == "" || out.Error.Message == "" || strings.Contains(raw, matrixReply) {
						t.Fatal("failed send exposed a partial reply or lacked a safe error")
					}
					assertMatrixPrivate(t, raw, false)
					assertMatrixPrivate(t, current.send(wsPath, "", nil, 200), true)
					receipts, err := f.store.receipts()
					f.store.mu.RLock()
					pinned := f.store.cfg.Pinned
					f.store.mu.RUnlock()
					if err != nil || pinned != "demo" || len(receipts) != len(before)+1 {
						t.Fatal("unexpected Activity receipt count or global pin changed")
					}
					serialized, err := json.Marshal(receipts)
					if err != nil {
						t.Fatal(err)
					}
					assertMatrixPrivate(t, string(serialized), true)
					rec := receipts[0]
					if rec.Attempts != 1 || rec.ModelID != model.ID || rec.ModelRevision != model.Revision || rec.Protocol != model.Protocol || rec.Scope != "workspace" || (rec.Status == "completed") != tc.ok {
						t.Fatal("Activity did not describe the selected model and one attempt accurately")
					}
				})
			}
			// All matrix receipts fit within the Activity history. Check the
			// rendered API projection without repeated system status lookups.
			assertMatrixPrivate(t, f.send("/admin/state", "", nil, 200), true)
		})
	}
}

func assertMatrixPrivate(t *testing.T, raw string, includeReply bool) {
	t.Helper()
	for _, marker := range []string{matrixPrompt, matrixPrivate, fixtureKey} {
		if strings.Contains(raw, marker) {
			t.Fatal("private data escaped the provider boundary")
		}
	}
	if includeReply && strings.Contains(raw, matrixReply) {
		t.Fatal("private reply appeared in persisted metadata")
	}
}
