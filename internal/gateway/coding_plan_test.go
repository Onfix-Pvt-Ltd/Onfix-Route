package gateway

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/collab"
)

func codingCatalog(s *studioFixture, provider string, entries ...entry) []codingMember {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s.t.Cleanup(cancel)
	a := &account{Provider: provider, Revision: "fixture-" + provider, Catalog: entries, credential: credential{Key: fixtureKey}, ctx: ctx, cancel: cancel}
	s.store.mu.Lock()
	s.store.space.Accounts[provider] = a
	s.store.mu.Unlock()
	var members []codingMember
	for _, e := range entries {
		members = append(members, codingMember{a.id(e), a.Revision, "general"})
	}
	return members
}

func TestCodingQuotaAndBudgetChangeLead(t *testing.T) {
	s := setupStudio(t)
	s.send("/admin/policy", s.admin, object{"local_only": false}, 200)
	local := codingCatalog(s, "ollama", entry{Model: "a", Protocol: "chat"})
	hosted := codingCatalog(s, "gemini", entry{Model: "b", Protocol: "chat"})
	hosted[0].Role = "ui"
	members := append(hosted, local...)
	input := codingRequest{Seconds: 30, Strategy: "auto", Members: members, Context: collab.Context{Mode: "ask", Prompt: "Improve this UI"}}
	assertLead := func(want string) {
		t.Helper()
		plan, _, err := s.planCodingTask(input)
		if err != nil || plan.steps[0].ID != want {
			t.Fatal("lead", plan, err)
		}
	}
	assertLead(hosted[0].ID)
	input.Budget = new(float64)
	assertLead(local[0].ID)
	input.Budget = nil
	input.Strategy = "team"
	assertLead(hosted[0].ID)
	// One call left covers peer review but cannot cover draft and final.
	h := http.Header{}
	h.Set("X-RateLimit-Remaining-Requests", "1")
	h.Set("X-RateLimit-Reset-Requests", "30s")
	s.quotas.observe(hosted[0].ID, hosted[0].Revision, 200, h, time.Now())
	assertLead(local[0].ID)
	input.Strategy = "auto"
	assertLead(hosted[0].ID)
	s.send("/admin/policy", s.admin, object{"local_only": true}, 200)
	assertLead(local[0].ID)
	input.Strategy = "team"
	if _, _, err := s.planCodingTask(input); err == nil {
		t.Fatal("local-only team silently shrank")
	}
}
func codingBody(strategy string, members []codingMember) object {
	return object{"strategy": strategy, "members": members, "seconds": 30, "context": collab.Context{Mode: "ask", Prompt: "Explain the approved function."}}
}
func TestCodingApproval(t *testing.T) {
	s := setupStudio(t)
	s.send("/admin/policy", s.admin, object{"local_only": false}, 200)
	members := codingCatalog(s, "gemini", entry{Model: "approved", Protocol: "chat"})
	var calls atomic.Int32
	s.hosted.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		calls.Add(1)
		var body struct {
			Model    string
			Messages []chatTurn
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "approved" || len(body.Messages) != 1 || !strings.Contains(body.Messages[0].Content, "Explain the approved function.") || strings.Contains(body.Messages[0].Content, fixtureKey) {
			t.Errorf("unexpected approved request: %v", err)
		}
		return 200, `{"choices":[{"index":0,"message":{"role":"assistant","content":"Approved answer"},"finish_reason":"stop"}]}`
	})
	body := codingBody("auto", members)
	body["id"] = s.project.ID
	s.send("/admin/studio/plan", s.admin, body, 403)
	raw := s.post("plan", body, 200)
	var preview struct {
		Token string
		Calls int
		Steps []codingStep
	}
	if json.Unmarshal([]byte(raw), &preview) != nil || preview.Calls != 1 || len(preview.Steps) != 1 || preview.Steps[0].ID != members[0].ID || strings.Contains(raw, fixtureKey) || preview.Token == "" {
		t.Fatal("incorrect preview")
	}
	k := preview.Token
	s.post("collaborate", object{"token": k, "members": members}, 400)
	old := s.c.Jar
	s.c.Jar, _ = cookiejar.New(nil)
	s.send("/admin/login", "", object{"token": s.admin}, 200)
	s.post("collaborate", object{"token": k}, 409)
	s.c.Jar = old
	if calls.Load() != 0 {
		t.Fatal("traffic before approval")
	}
	raw = s.post("collaborate", object{"token": k}, 200)
	if !strings.Contains(raw, "Approved answer") || strings.Contains(raw, fixtureKey) || !strings.Contains(raw, `"done":true`) {
		t.Fatal(raw)
	}
	s.post("collaborate", object{"token": k}, 409)
	k = s.review("plan", body)
	s.store.mu.Lock()
	s.store.space.Accounts["gemini"].Revision = "rotated"
	s.store.mu.Unlock()
	s.post("collaborate", object{"token": k}, 409)
	s.post("plan", body, 409)
	if calls.Load() != 1 || s.state().Pinned != "demo" {
		t.Fatal("approval caused extra traffic or changed pin")
	}
}

func TestCodingGroupPolicy(t *testing.T) {
	s := setupStudio(t)
	members := codingCatalog(s, "gemini", entry{Model: "alpha", Protocol: "chat"}, entry{Model: "gone", Protocol: "chat", Missing: true})
	s.post("plan", codingBody("auto", members), 409)
	s.send("/admin/policy", s.admin, object{"local_only": false}, 200)
	s.post("plan", codingBody("team", members), 409)
	s.post("plan", codingBody("auto", members), 200)
	budgeted := codingBody("auto", members[:1])
	budgeted["budget"] = 10
	s.post("plan", budgeted, 409)
	plan := codingCatalog(s, "chatgpt", entry{Model: "plan", Protocol: "responses"})
	demo := catalogFor(t, s.fixture, "demo")[0]
	for _, m := range []codingMember{plan[0], {demo.ID, demo.Revision, "general"}, members[0]} {
		s.post("plan", codingBody("team", []codingMember{members[0], m}), 409)
	}
}

func TestCodingWholeTeamCost(t *testing.T) {
	s := setupStudio(t)
	rate := 1.0
	var members []codingMember
	for _, name := range []string{"first", "other"} {
		id := s.add(ModelInput{Kind: "custom", Protocol: "chat", BaseURL: "http://127.0.0.1:18887/v1", Model: name, InputRate: &rate, OutputRate: &rate, OutputLimit: 64})
		markResponseReady(t, s.fixture, id)
		for _, m := range catalogFor(t, s.fixture, "saved") {
			if m.ID == id {
				members = append(members, codingMember{m.ID, m.Revision, "general"})
			}
		}
	}
	body := codingBody("team", members)
	raw := s.post("plan", body, 200)
	var v struct {
		Steps []codingStep
		Cost  float64 `json:"cost_usd"`
	}
	if json.Unmarshal([]byte(raw), &v) != nil || len(v.Steps) != 3 {
		t.Fatal(raw)
	}
	var sum, largest float64
	for _, step := range v.Steps {
		if step.Cost == nil {
			t.Fatal("unknown charge")
		}
		sum += *step.Cost
		largest = max(largest, *step.Cost)
		if step.Stage == "review" || step.Stage == "final" {
			want := float64(2*(64<<10)+512+len(step.Model)+1024+64) / 1e6
			if math.Abs(*step.Cost-want) > 1e-9 {
				t.Errorf("step bound %g, want %g", *step.Cost, want)
			}
		}
	}
	if math.Abs(v.Cost-sum) > 1e-9 || sum <= largest {
		t.Fatal("incorrect total")
	}
	body["budget"] = largest + 0.00001
	s.post("plan", body, 409)
	body["budget"] = sum + 0.00001
	s.post("plan", body, 200)
}

func TestCodingPerCallLimit(t *testing.T) {
	s := setupStudio(t)
	var members []codingMember
	rate := 1.0
	for _, name := range []string{"alpha", "bravo"} {
		id := s.add(ModelInput{Kind: "custom", Protocol: "chat", BaseURL: "http://127.0.0.1:18887/v1", Model: name, InputRate: &rate, OutputRate: &rate, OutputLimit: 64, BudgetUSD: 0.02})
		markResponseReady(t, s.fixture, id)
		for _, m := range catalogFor(t, s.fixture, "saved") {
			if m.ID == id {
				members = append(members, codingMember{id, m.Revision, "general"})
			}
		}
	}
	// The short first call fits either saved cap. Each bounded review and final exceeds it.
	s.post("plan", codingBody("auto", members), 200)
	body := codingBody("team", members)
	body["budget"] = 10
	s.post("plan", body, 409)
}
