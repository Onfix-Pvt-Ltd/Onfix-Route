package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type planReplyTransport struct {
	status      int
	media, body string
	calls       atomic.Int32
}

func (tr *planReplyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	tr.calls.Add(1)
	h := http.Header{}
	if tr.media != "" {
		h.Set("Content-Type", tr.media)
	}
	return &http.Response{Request: r, StatusCode: tr.status, Header: h, Body: io.NopCloser(strings.NewReader(tr.body))}, nil
}

func TestWorkspacePlanReply(t *testing.T) {
	f := setup(t, t.TempDir())
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	f.send("/admin/policy", "", object{"local_only": false}, 200)
	a := &account{
		Provider: "chatgpt", Revision: "test-connection",
		credential: credential{Key: fixtureKey, Expires: time.Now().Add(time.Hour), Subject: "fixture", Client: "fixture-client"},
		Catalog:    []entry{{Model: "example", Label: "Example", Protocol: "responses"}},
	}
	f.store.mu.Lock()
	err := f.store.saveAccount("chatgpt", a)
	f.store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	model := catalogFor(t, f, "chatgpt")[0]
	const delta = "data: " + `{"type":"response.output_text.delta","delta":"OK"}` + "\r\n\r\n"
	const done = "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}` + "\n\n"
	const final = "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}]}}` + "\n\n"
	const failed = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"subscription_sharing_usage_limit_exceeded","message":"private upstream data"}}}` + "\n\n"
	const tool = "event: response.output_item.added\ndata: " + `{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","name":"blocked","call_id":"call_1"}}` + "\n\n"
	for _, tc := range []struct {
		name, media, body string
		status            int
		code, detail      string
	}{
		{"normal", "text/event-stream", delta + final, 200, "", ""},
		{"missing type", "", final, 200, "", ""},
		{"bare CR", "text/plain", strings.ReplaceAll(final, "\n", "\r"), 200, "", ""},
		{"octet stream", "application/octet-stream", delta + done, 200, "", ""},
		{"invalid header", "text/event-stream, text/event-stream", ": ping\n\n" + delta + final, 200, "", ""},
		{"bom", "text/plain", "\ufeff\r\n" + delta + done, 200, "", ""},
		{"failed first", "", failed, 200, "subscription_sharing_usage_limit_exceeded", "usage limit"},
		{"failed after text", "text/event-stream", delta + failed, 200, "subscription_sharing_usage_limit_exceeded", "usage limit"},
		{"error event", "text/event-stream", "data: " + `{"type":"error","code":"subscription_sharing_usage_unavailable","message":"private upstream data"}` + "\n\n", 200, "subscription_sharing_usage_unavailable", "couldn’t check"},
		{"truncated", "", delta, 200, "provider_error", "complete ChatGPT reply"},
		{"tool blocked", "text/plain", delta + tool + final, 200, "provider_error", "tool"},
		{"plain json", "", `{"status":"completed","output":[]}`, 200, "provider_error", "JSON"},
		{"nonstream", "text/html", "<html>private upstream data</html>", 200, "provider_error", "unexpected response format"},
		{"503", "application/json", `{"detail":"private upstream data"}`, 503, "provider_error", "HTTP 503"},
		{"forbidden", "application/json", `{"error":{"code":"subscription_sharing_user_not_eligible"}}`, 403, "subscription_sharing_user_not_eligible", "unavailable for this account"},
		{"status must win", "text/event-stream", final, 403, "provider_error", "HTTP 403"},
		{"unsafe code", "text/event-stream", "event: error\ndata: " + `{"type":"error","code":"private upstream data"}` + "\n\n", 200, "provider_error", "reply failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &planReplyTransport{status: tc.status, media: tc.media, body: tc.body}
			f.hosted.Transport = tr
			expected := 200
			if tc.code != "" {
				expected = 502
			}
			raw := f.send(wsPath+"/send", "", askItem(model), expected, "Origin", f.base)
			var out struct {
				Text  string
				Error struct{ Code, Message string }
			}
			if json.Unmarshal([]byte(raw), &out) != nil || out.Error.Code != tc.code || !strings.Contains(out.Error.Message, tc.detail) || strings.Contains(raw, "private upstream data") || tr.calls.Load() != 1 {
				t.Fatalf("unexpected response %s", raw)
			}
			if (tc.code == "" && out.Text != "OK") || (tc.code != "" && out.Text != "") {
				t.Fatalf("wrong text %q", out.Text)
			}
			rec := f.state().Receipts[0]
			if rec.Attempts != 1 || (rec.Status == "completed") != (tc.code == "") || rec.Detail != out.Error.Message {
				t.Fatal("wrong receipt", rec.Status, rec.Detail)
			}
		})
	}
}
