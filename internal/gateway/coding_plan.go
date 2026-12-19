package gateway

import (
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/collab"
	"llmr.local/internal/strictjson"
	"llmr.local/pkg/route"
)

// Membership comes from the open group. No plan may implicitly grow when a
// provider refreshes its catalog, a favorite changes or a credential rotates.
type codingMember struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Role     string `json:"role"`
}
type codingRequest struct {
	ID       string         `json:"id"`
	Strategy string         `json:"strategy"`
	Members  []codingMember `json:"members"`
	Seconds  int            `json:"seconds"`
	Budget   *float64       `json:"budget"`
	Context  collab.Context `json:"context"`
	Vision   *collab.Vision `json:"vision,omitempty"`
}
type codingStep struct {
	codingMember
	Stage       string   `json:"stage"`
	Label       string   `json:"label"`
	Model       string   `json:"model"`
	Destination string   `json:"destination"`
	Local       bool     `json:"local"`
	Pixels      int      `json:"pixels,omitempty"`
	Cost        *float64 `json:"cost_usd"`
	// No credentials, clients, absolute paths or other live connection state.
	bound    *int64
	group    string
	protocol string
}
type codingTask struct {
	vision  *collab.Vision
	input   collab.Context
	seconds int
	steps   []codingStep
}
type codingChoice struct {
	rank                 collab.Candidate
	first, review, final codingStep
	canLead              bool
}

func (g *Gateway) previewCodingTask(w http.ResponseWriter, r *http.Request, owner string) {
	var in codingRequest
	maxBody := int64(440 << 10)
	if r.PathValue("action") == "team-plan" {
		maxBody = 11 << 20
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || strictjson.Decode(raw, &in) != nil || len(in.ID) > 128 {
		problem(w, 400, "coding_input", "Check the selected group and task details.")
		return
	}
	// A discussion has no folder authority. Bind it to its own action, even
	// when the same participant list is also used in an open editor.
	review := &studioReview{action: "collaborate", project: in.ID, owner: owner}
	if r.PathValue("action") == "team-plan" {
		if in.ID != "" || in.Context.Mode != "discuss" {
			problem(w, 400, "discussion_input", "Team chat accepts text and an optional attachment only.")
			return
		}
		review.action = "team-send"
	} else {
		if in.Vision != nil || len(in.Context.Files) > 0 {
			problem(w, 400, "coding_input", "Use Team chat for multiple attachments and images.")
			return
		}
		p, err := g.projects.folders.Get(in.ID)
		if err != nil {
			studioFail(w, err)
			return
		}
		review.path = p.Path
	}
	plan, summary, err := g.planCodingTask(in)
	if err != nil {
		studioFail(w, err)
		return
	}
	review.task = plan
	g.sendReview(w, review, summary)
}

func dollars(n *int64) *float64 {
	if n == nil {
		return nil
	}
	v := float64(*n) / 1e9
	return &v
}

// The bound uses the same per-byte reservation convention as the gateway.
// A later handoff contains JSON embedded in one Chat string. Its at-most-64 KiB
// UTF-8 payload may double on quoting; check the actual request again at send.
func codingCost(m route.Model, bodyBytes int) *int64 {
	if m.InputRate == nil || m.OutputRate == nil {
		if m.Local {
			return new(int64)
		}
		return nil
	}
	m.BudgetUSD = 1 // enable the pure estimate even if no per-model cap is set
	if m.OutputLimit <= 0 {
		m.OutputLimit = 2048
	}
	n, ok := route.ChargeBound(m, bodyBytes+len(m.Model)+1024, min(m.OutputLimit, 2048), 1)
	if !ok {
		return nil
	}
	return &n
}
func withinBudget(cost *int64, budget *float64) bool {
	return budget == nil || cost != nil && float64(*cost)/1e9 <= *budget
}
func sumCodingSteps(steps []codingStep) *int64 {
	var n int64
	for _, s := range steps {
		if s.bound == nil {
			return nil
		}
		n += *s.bound
	}
	return &n
}

func codingSteps(pool []codingChoice, lead int, team bool) []codingStep {
	steps := []codingStep{pool[lead].first}
	if team {
		for i, c := range pool {
			if i != lead {
				steps = append(steps, c.review)
			}
		}
		steps = append(steps, pool[lead].final)
	}
	return steps
}

// A lead needs two requests for Team. A peer with just one remaining
// request can still review. The quota book never debits a preview.
func (g *Gateway) codingAvailability(m route.Model, body []byte, team bool) (available, canLead bool) {
	if g.quotas.check(m.ID, m.Revision, 0, 1, false) != nil {
		return false, false
	}
	sel := selection{model: m, Decision: route.Decision{ID: m.ID, Model: m.Model}}
	if g.checkWindow(sel, body, true) != nil {
		return team, false
	}
	return true, !team || g.quotas.check(m.ID, m.Revision, 0, 2, false) == nil
}

func (g *Gateway) planCodingTask(in codingRequest) (*codingTask, object, error) {
	team := in.Strategy == "team"
	if !team && in.Strategy != "auto" || len(in.Members) < 1 || len(in.Members) > 4 || team && len(in.Members) < 2 {
		return nil, nil, errors.New("Choose one to four models for Auto or two to four for Team.")
	}
	if in.Seconds < 15 || in.Seconds > 300 || in.Budget != nil && (*in.Budget < 0 || *in.Budget > 1e6 || math.IsNaN(*in.Budget)) {
		return nil, nil, errors.New("Choose a time limit from 15 to 300 seconds and a nonnegative API budget.")
	}
	if err := in.Context.Validate(); err != nil {
		return nil, nil, err
	}
	var ids []string
	for _, member := range in.Members {
		ids = append(ids, member.ID)
	}
	if err := in.Vision.Validate(in.Context, ids); err != nil {
		return nil, nil, err
	}
	if team {
		// Reserve useful space for a draft and critiques before spending anything.
		basic, err := in.Context.Build("draft", "architecture", studioShell(), "", nil)
		if err != nil || len(basic) > 56<<10 {
			return nil, nil, errors.New("Shorten the task, start a new group or detach the file to leave room for peer reviews.")
		}
	}
	g.store.mu.RLock()
	catalog := g.store.workspaceItems()
	cfg := g.store.snapshot()
	g.store.mu.RUnlock()
	items := map[string]workspaceItem{}
	for _, item := range catalog {
		items[item.ID] = item
	}
	saved := map[string]route.Model{}
	for _, m := range cfg.Models {
		saved[m.ID] = m
	}
	// Saved deployments have no catalog health entry. A recent, successful
	// text exchange on this revision can break a tie. Never use probe timings
	// from an earlier configuration or score correctness from a reply time.
	var receipts []Receipt
	if len(in.Members) > 1 {
		for _, member := range in.Members {
			if _, ok := saved[member.ID]; ok {
				receipts, _ = g.store.receipts()
				break
			}
		}
	}
	seen := map[string]bool{}
	var pool []codingChoice
	for _, member := range in.Members {
		item, exists := items[member.ID]
		if member.ID == "" || !collab.ValidRole(member.Role) || !exists || item.Revision != member.Revision {
			return nil, nil, errors.New("A group connection changed. Create a group with the current models and roles.")
		}
		if item.Provider == "demo" || item.Provider == "chatgpt" {
			return nil, nil, errors.New("Auto and Team require API or local models. Choose Manual for ChatGPT plan or demo access.")
		}
		identity := strings.ToLower(item.Destination) + "\x00" + item.Model
		if seen[identity] {
			return nil, nil, errors.New("Choose distinct models. Two selections point to the same model and destination.")
		}
		seen[identity] = true
		blocked := item.Status != "ready" && item.Status != "discovered" || cfg.LocalOnly && !item.Local ||
			item.Health != nil && item.Health.State == "issue"
		if blocked {
			if team {
				return nil, nil, errors.New("A team member is unavailable or blocked by policy. Check its reply in Providers or choose another group.")
			}
			continue
		}
		m := saved[item.ID]
		if item.Provider != "saved" {
			m = route.Model{ID: item.ID, Revision: item.Revision, Local: item.Local, Kind: item.Provider, Protocol: item.Protocol, Model: item.Model}
		}
		firstStage := "solo"
		if team {
			firstStage = "draft"
		}
		prompt, err := in.Context.Build(firstStage, member.Role, studioShell(), "", nil)
		if err != nil {
			return nil, nil, err
		}
		pictures := in.Vision.For(member.ID)
		if len(pictures) > 0 && !m.Local && (in.Budget != nil || m.BudgetUSD > 0) {
			return nil, nil, errors.New("Image pricing cannot be bounded for this API model. Use descriptions or a local vision model.")
		}
		body := teamBody(m, []chatTurn{{Role: "user", Content: prompt}}, pictures)
		available, canLead := g.codingAvailability(m, body, team)
		if !available {
			if team {
				return nil, nil, errRateWait
			}
			continue
		}
		makeStep := func(stage string, bodyBytes int) codingStep {
			bound := codingCost(m, bodyBytes)
			if len(pictures) > 0 && !m.Local {
				bound = nil
			}
			return codingStep{codingMember: member, Pixels: len(pictures), Stage: stage, Label: item.Label, Model: item.Model, Destination: item.Destination, Local: item.Local, Cost: dollars(bound), bound: bound, group: strings.ToLower(m.GPUGroup), protocol: item.Protocol}
		}
		c := codingChoice{first: makeStep(firstStage, len(body)), canLead: canLead}
		if team {
			maxSize := 2*(64<<10) + 512
			if len(pictures) > 0 {
				maxSize += len(body)
			}
			c.review = makeStep("review", maxSize)
			c.final = makeStep("final", maxSize)
		}
		c.rank = collab.Candidate{ID: item.ID, Role: member.Role, Ready: item.Status == "ready", Favorite: item.Favorite, CostNano: c.first.bound}
		if item.Health != nil && item.Health.State == "ready" {
			c.rank.LatencyMS = item.Health.LatencyMS
		} else if item.Provider == "saved" {
			for _, rec := range receipts {
				if rec.ModelID == item.ID && rec.ModelRevision == item.Revision && rec.Scope == "workspace" && rec.Status == "completed" && time.Since(rec.At) < replyFreshness {
					c.rank.LatencyMS = rec.TotalMS
					break
				}
			}
		}
		pool = append(pool, c)
	}
	if len(pool) == 0 {
		return nil, nil, errors.New("None of the selected models are available. Check provider health and Local only.")
	}
	// Compare complete plans so a budget can rule out an expensive lead
	// without blocking a cheaper eligible assignment.
	var candidates []collab.Candidate
	var options [][]codingStep
	hasLead := false
	for i, c := range pool {
		if !c.canLead {
			continue
		}
		hasLead = true
		steps := codingSteps(pool, i, team)
		c.rank.CostNano = sumCodingSteps(steps)
		if !withinBudget(c.rank.CostNano, in.Budget) {
			continue
		}
		fits := true
		for _, s := range steps {
			if cap := saved[s.ID].BudgetUSD; cap > 0 && !withinBudget(s.bound, &cap) {
				fits = false
			}
		}
		if !fits {
			continue
		}
		candidates = append(candidates, c.rank)
		options = append(options, steps)
	}
	if len(candidates) == 0 {
		if !hasLead {
			return nil, nil, errRateWait
		}
		return nil, nil, errors.New("No assignment fits the budget with known prices. Check the task limit and each saved model’s rates and cap.")
	}
	path := ""
	if f := in.Context.Document; f != nil {
		path = f.Path
	} else if len(in.Context.Files) > 0 {
		path = in.Context.Files[0].Path
	}
	decision, err := collab.Select(in.Context.Prompt, path, candidates)
	if err != nil {
		return nil, nil, err
	}
	if len(candidates) != len(in.Members) {
		if len(candidates) == 1 {
			decision.Reason = "Only this lead fits the current availability and spending limits."
		} else {
			decision.Reason += " Unavailable or over-budget options were skipped."
		}
	}
	steps := options[decision.Lead]
	task := &codingTask{input: in.Context, seconds: in.Seconds, steps: steps, vision: in.Vision}
	return task, object{"strategy": in.Strategy, "task": decision.Task, "reason": decision.Reason, "steps": steps, "calls": len(steps), "cost_usd": dollars(sumCodingSteps(steps)), "seconds": in.Seconds}, nil
}
