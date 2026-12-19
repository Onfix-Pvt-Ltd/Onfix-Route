package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"llmr.local/eval/extract"
	evalfixture "llmr.local/eval/fixture"
	"llmr.local/eval/pilot"
	"llmr.local/pkg/lab"
)

func invoiceCheck(t evalfixture.Task, reply string) *bool {
	if t.Family != "invoice" || len(t.Messages) != 1 {
		return nil
	}
	doc, ok := strings.CutPrefix(t.Messages[0].Content, pilot.InvoicePrompt(""))
	if !ok {
		return nil
	}
	supported, accepted := extract.CheckInvoice(doc, reply)
	if !supported {
		return nil
	}
	return &accepted
}

// Coarse, capped counters only. Never persist input text, tokens, embeddings,
// or a hash that would allow matching prompts between studies.
func taskShape(t evalfixture.Task) [6]uint8 {
	var n, digits, lines, foreign, punct int
	for _, m := range t.Messages {
		content := strings.TrimPrefix(m.Content, pilot.InvoicePrompt(""))
		for _, ch := range content {
			n++
			if unicode.IsDigit(ch) {
				digits++
			}
			if ch == '\n' {
				lines++
			}
			if ch > 127 {
				foreign++
			}
			if unicode.IsPunct(ch) {
				punct++
			}
		}
	}
	return [6]uint8{uint8(min(n/64, 16)), uint8(min(digits/4, 16)), uint8(min(lines, 16)), uint8(min(foreign/2, 16)), uint8(min(punct/3, 16)), uint8(min(len(t.Messages)-1, 16))}
}

func labSource(r Run) lab.Source {
	s := lab.Source{ID: r.ID, Suite: r.Suite, CreatedAt: &r.Created, FirstMS: r.First, TotalMS: r.Total, Illustrative: r.Suite == "demo"}
	for _, m := range r.Models {
		s.Models = append(s.Models, lab.Model{ID: m.ID, Label: m.Label})
	}
	s.Tasks = r.Calls / max(1, len(s.Models))
	for _, score := range r.Scores {
		if score.Family != "" && score.Family != "all" && !slices.Contains(s.Families, score.Family) {
			s.Families = append(s.Families, score.Family)
		}
	}
	switch {
	case s.Suite == "holdout":
		s.Blocked = "Qualification holdouts are sealed against replay."
	case r.Status != "complete" || r.Done != r.Calls:
		s.Blocked = "Finish a complete comparison before replay."
	case !slices.Contains([]string{"demo", "screen", "pilot", "study"}, s.Suite):
		s.Blocked = "Unsupported comparison suite."
	case s.Tasks < 2 || s.Suite == "study" && r.Groups < 2:
		s.Blocked = "Include at least two independent groups."
	}
	return s
}
func (g *Gateway) labSources(w http.ResponseWriter, r *http.Request) {
	runs, err := g.lab.recent()
	if err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	sources := []lab.Source{lab.ExampleSource()}
	for _, run := range runs {
		sources = append(sources, labSource(run))
	}
	respond(w, object{"sources": sources})
}

func (g *Gateway) labAnalysis(w http.ResponseWriter, r *http.Request) {
	var req lab.MatchRequest
	if r.URL.Path == "/admin/lab/match" {
		// The string contains the original worksheet, including duplicate
		// keys if present. The Lab checks its own 1 MiB decoded limit.
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 3<<20))
		d.DisallowUnknownFields()
		if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
			problem(w, 400, "invalid_match", "Check the comparison fields and choose a worksheet up to 1 MiB.")
			return
		}
	} else if !bind(w, r, &req.Scenario) {
		return
	}
	scenario := req.Scenario
	if scenario.ID == "" {
		problem(w, 400, "missing_source", "Choose a saved comparison or the built-in sample.")
		return
	}
	// Replay is CPU work. Bound concurrent analyses without holding the serving
	// lock, quota ledger, or any DB connection while we fit or resample.
	if !g.lab.replay.TryLock() {
		problem(w, 429, "busy", "Another replay is running. Try again in a moment.")
		return
	}
	defer g.lab.replay.Unlock()
	src, data, ok := g.labMatrix(w, scenario.ID)
	if !ok {
		return
	}
	var result any
	var err error
	switch r.URL.Path {
	case "/admin/lab/template":
		result, err = lab.MatchTemplate(src, scenario, data)
	case "/admin/lab/match":
		result, err = lab.Match(r.Context(), src, req, data)
	default:
		result, err = lab.Replay(r.Context(), src, scenario, data)
	}
	if err != nil {
		problem(w, 400, "invalid_replay", err.Error())
		return
	}
	respond(w, result)
}

// All Lab views use the same source eligibility and holdout boundary.
func (g *Gateway) labMatrix(w http.ResponseWriter, id string) (lab.Source, []lab.Case, bool) {
	var src lab.Source
	var data []lab.Case
	if id == "sample" {
		src, data = lab.ExampleSource(), lab.Example()
	} else {
		report, err := g.lab.loadReport(id, true)
		if err != nil {
			problem(w, 404, "missing_source", "Choose a comparison from recent results.")
			return src, nil, false
		}
		src = labSource(report.Run)
		if src.Blocked != "" {
			problem(w, 409, "blocked_source", src.Blocked)
			return src, nil, false
		}
		data, err = developmentCases(report)
		if err != nil {
			problem(w, 409, "invalid_matrix", err.Error())
			return src, nil, false
		}
	}
	return src, data, true
}

var invalidMatrix = errors.New("This comparison lacks a complete, consistent development matrix. Choose another run.")

// Retain the template relationship between all rounds of the public pilot.
// These IDs match the documented order of the bundled v1 collections.
func publicGroup(n int) string {
	switch {
	case n < 28:
		return fmt.Sprintf("screen-%02d", n)
	case n < 196:
		return fmt.Sprintf("layout-%02d", (n-28)%12)
	default:
		return fmt.Sprintf("question-%02d", (n-196)%13)
	}
}

func developmentCases(r Report) ([]lab.Case, error) {
	if len(r.Rows) != r.Calls || len(r.Models) < 2 || len(r.Models) > 4 || r.Calls > 4800 {
		return nil, invalidMatrix
	}
	suite := r.Suite
	if suite == "demo" {
		suite = "screen"
	}
	var public []evalfixture.Task
	if suite != "study" {
		if suite != "screen" && suite != "pilot" {
			return nil, invalidMatrix
		}
		var err error
		public, err = pilot.Tasks(suite, nil)
		if err != nil || len(public)*len(r.Models) != r.Calls {
			return nil, invalidMatrix
		}
	}
	data := make([]lab.Case, r.Calls/len(r.Models))
	for _, v := range r.Rows {
		_, number, _ := strings.Cut(v.Task, "-")
		n, err := strconv.Atoi(number)
		if err != nil || n < 1 || n > len(data) || v.Task != fmt.Sprintf("%s-%04d", suite, n) {
			return nil, invalidMatrix
		}
		n--
		var shape [6]uint8
		var group string
		if suite == "study" {
			if v.Group < 1 || v.Group > len(data) || v.Shape == nil || v.Family != "invoice" {
				return nil, invalidMatrix
			}
			group = strconv.Itoa(v.Group)
			shape = *v.Shape
		} else {
			if public[n].Family != v.Family {
				return nil, invalidMatrix
			}
			group = publicGroup(n)
			shape = taskShape(public[n])
		}
		var x [6]float64
		for j, b := range shape {
			x[j] = float64(b) / 16
		}
		c := &data[n]
		if c.Results == nil {
			*c = lab.Case{Task: v.Task, Family: v.Family, Group: group, X: x, Checks: v.Checked != nil, Results: map[string]lab.Outcome{}}
		}
		if _, ok := c.Results[v.ID]; ok || group != c.Group || c.X != x || c.Checks != (v.Checked != nil) {
			return nil, invalidMatrix
		}
		// An incomplete stream stays incomplete even under a longer simulated deadline.
		complete := v.Failure == "incorrect" || v.Correct && (v.Failure == "" || v.Failure == "deadline")
		c.Results[v.ID] = lab.Outcome{Complete: complete, Correct: v.Correct, Accepted: v.Checked != nil && *v.Checked, FirstMS: v.FirstMS, TotalMS: v.TotalMS, USD: v.CostUSD}
	}
	return data, nil
}
