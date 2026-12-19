package gateway

import (
	"encoding/json"
	"llmr.local/internal/collab"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFolderlessTeamChat(t *testing.T) {
	s := setupStudio(t)
	s.send("/admin/policy", s.admin, object{"local_only": false}, 200)
	members := codingCatalog(s, "gemini", entry{Model: "lead", Protocol: "chat"}, entry{Model: "a", Protocol: "chat"}, entry{Model: "b", Protocol: "chat"}, entry{Model: "c", Protocol: "chat"})
	for i, role := range []string{"ui", "review", "performance", "tests"} {
		members[i].Role = role
	}
	var count atomic.Int32
	s.hosted.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		count.Add(1)
		var body struct {
			Model    string
			Messages []chatTurn
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 1 {
			t.Error("invalid request")
			return 400, ""
		}
		text := body.Messages[0].Content
		if !strings.Contains(text, "sample attachment") || !strings.Contains(text, "earlier answer") || strings.Contains(text, s.project.Path) {
			t.Error("context mismatch")
		}
		reply := "draft proposal"
		if body.Model != "lead" {
			if !strings.Contains(text, "draft proposal") || strings.Contains(text, "peer-feedback") {
				t.Error("reviewer isolation")
			}
			reply = "peer-feedback-" + body.Model
		} else if strings.Contains(text, "draft proposal") {
			for _, id := range []string{"a", "b", "c"} {
				if !strings.Contains(text, "peer-feedback-"+id) {
					t.Error("missing handoff")
				}
			}
			reply = "revised decision"
		}
		return 200, `{"choices":[{"index":0,"message":{"role":"assistant","content":"` + reply + `"},"finish_reason":"stop"}]}`
	})
	in := codingBody("team", members)
	in["id"] = ""
	s.post("team-plan", in, 400)
	in["context"] = collab.Context{Mode: "discuss", Prompt: "Improve the UI for the reservation form", History: []collab.Pair{{Question: "prior", Answer: "earlier answer"}}, Document: &collab.File{Path: "sample.txt", Text: "sample attachment"}}
	in["id"] = s.project.ID
	s.post("team-plan", in, 400)
	in["id"] = ""
	s.send("/admin/studio/team-plan", s.admin, in, 403)
	k := s.review("team-plan", in)
	ticket := object{"id": "", "token": k}
	s.post("run", ticket, 409)
	s.post("collaborate", ticket, 409)
	s.post("apply", ticket, 409)
	if count.Load() != 0 {
		t.Fatal("sent before approval")
	}
	raw := s.post("team-send", ticket, 200)
	if count.Load() != 5 || !strings.Contains(raw, "revised decision") || !strings.Contains(raw, `"done":true`) {
		t.Fatal(raw)
	}
	s.post("team-send", ticket, 409)
	k = s.review("team-plan", in)
	s.post("reject", object{"id": "", "token": k}, 200)
	s.post("team-send", object{"id": "", "token": k}, 409)
	if count.Load() != 5 {
		t.Fatal("replayed approval")
	}
}
