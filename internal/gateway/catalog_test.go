package gateway

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCatalogProtocolsAndBilling(t *testing.T) {
	f := setup(t, t.TempDir())
	f.send("/admin/policy", f.admin, object{"local_only": false}, 200)
	f.hosted.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		switch r.URL.Host {
		case "api.openai.com":
			if r.Header.Get("Authorization") != "Bearer fixture-openai" || r.Header.Get("x-api-key") != "" {
				t.Error("wrong authorization")
			}
			if r.URL.Path == "/v1/models" {
				return 200, `{"data":[{"id":"gpt-test"},{"id":"text-embedding-3"},{"id":"gpt-image-2"},{"id":"gpt-test"}]}`
			}
			var body map[string]any
			if r.URL.Path != "/v1/responses" || json.NewDecoder(r.Body).Decode(&body) != nil || body["stream"] != true || body["store"] != false || body["max_output_tokens"] != float64(2048) {
				t.Error("wrong Responses request")
			}
			return 200, "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_api","status":"completed","output":[{"id":"msg_a","type":"message","role":"assistant","content":[{"type":"output_text","text":"test output"}]}]}}` + "\n\n"
		case "api.anthropic.com":
			if r.Header.Get("x-api-key") != "fixture-anthropic" || r.Header.Get("Authorization") != "" {
				t.Error("wrong authorization")
			}
			switch r.URL.Path {
			case "/v1/models":
				if r.URL.Query().Get("after_id") == "next" {
					return 200, `{"data":[{"id":"claude-y"}]}`
				}
				return 200, `{"data":[{"id":"claude-x"}],"has_more":true,"last_id":"next"}`
			case "/v1/messages/count_tokens":
				return 400, `{"error":{"message":"Your credit balance is too low. fixture-anthropic"}}`
			case "/v1/messages":
				return 200, `{"type":"message","id":"msg_a","role":"assistant","model":"claude-x","stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":2},"content":[{"type":"text","text":"test output"}]}`
			}
		}
		t.Error("unexpected request")
		return 400, ""
	})
	for _, name := range []string{"openai", "anthropic"} {
		f.send(wsPath+"/connect", f.admin, object{"provider": name, "secret": "fixture-" + name}, 200)
		rows := catalogFor(t, f, name)
		if name == "openai" && len(rows) != 1 || name == "anthropic" && len(rows) != 2 {
			t.Fatal(rows)
		}
		if !strings.Contains(f.send(wsPath+"/send", f.admin, askItem(rows[0]), 200), "test output") {
			t.Fatal("missing response")
		}
		if name == "anthropic" {
			f.send(wsPath+"/add", f.admin, object{"id": rows[0].ID, "revision": rows[0].Revision}, 200)
			saved := f.state().Models[1]
			result := f.send("/admin/verify", f.admin, object{"id": saved.ID}, 502)
			if !strings.Contains(result, "credits") || strings.Contains(result, "fixture-anthropic") || !strings.Contains(f.state().Receipts[0].Detail, "credits") {
				t.Fatal("missing safe billing advice")
			}
		}
	}
}

func TestWorkspaceProviderFailures(t *testing.T) {
	f := setup(t, t.TempDir())
	f.send("/admin/policy", f.admin, object{"local_only": false}, 200)
	cases := []struct {
		status       int
		body, expect string
	}{
		{400, `{"error":{"message":"API key not valid."}}`, "rejected"},
		{403, "", "permissions"}, {401, "", "Credential"}, {429, "", "quota"},
		{404, "", "unavailable"}, {503, "", "temporarily"}, {302, "", "redirect"},
		{200, `{"data":[] }`, "No compatible"},
		{200, `{"data":[{"id":"foo"}],"has_more":true,"last_id":"same"}`, "Incomplete"},
	}
	for _, c := range cases {
		f.hosted.Transport = workspaceTransport(func(r *http.Request) (int, string) { return c.status, c.body })
		raw := f.send(wsPath+"/connect", f.admin, object{"provider": "anthropic", "secret": fixtureKey}, 409)
		if !strings.Contains(raw, c.expect) {
			t.Fatal("diagnosis", c.status, raw)
		}
	}
}
