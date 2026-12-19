package lab

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const matchSchema = "llmr.match.v1"
const MaxMatchFile = 1 << 20

type matchInput struct {
	scenario Scenario
	models   []string
	cases    []Case
	bill     *float64
	folds    map[string]int
	sheet    MatchFile
}

// Freeze the applied scenario, retained pool and evidence behind one opaque
// identifier. A digest detects accidental cross-run imports. It is not proof
// that a submitted router ran blind or that its overhead was measured.
func prepareMatch(src Source, s Scenario, data []Case) (matchInput, error) {
	models, rows, cost, err := prepare(src, &s, data)
	if err != nil {
		return matchInput{}, err
	}
	folds, k := split(rows)
	if k < 2 {
		return matchInput{}, errors.New("Choose a workload with at least two independent groups.")
	}
	s.Omit = slices.Clone(s.Omit)
	slices.Sort(s.Omit)
	h := sha256.New()
	enc := json.NewEncoder(h)
	// prepare sorted the cases, and encoding/json sorts map keys.
	for _, value := range []any{matchSchema, src.ID, src.Suite, s, models, cost, rows} {
		if err := enc.Encode(value); err != nil {
			return matchInput{}, badMatrix
		}
	}
	sheet := MatchFile{Schema: matchSchema, MatrixID: hex.EncodeToString(h.Sum(nil)), Models: models, Mode: "default"}
	for _, c := range rows {
		sheet.Decisions = append(sheet.Decisions, MatchChoice{Task: c.Task, Family: c.Family})
	}
	return matchInput{scenario: s, models: models, cases: rows, bill: cost, folds: folds, sheet: sheet}, nil
}

// MatchTemplate returns a selection worksheet without prompts or outcomes.
func MatchTemplate(src Source, s Scenario, data []Case) (MatchFile, error) {
	input, err := prepareMatch(src, s, data)
	return input.sheet, err
}

var (
	matchLabel   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)
	invalidSheet = errors.New("Use the downloaded worksheet with exactly its original field names, no duplicate keys and no extra fields.")
)

// Verify names and presence before decoding typed values. Standard struct
// decoding alone accepts duplicate fields, case variants and null scalars.
func exactFields(raw []byte, fields ...string) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return invalidSheet
	}
	var seen uint64
	for d.More() {
		t, e := d.Token()
		name, ok := t.(string)
		i := slices.Index(fields, name)
		if e != nil || !ok || i < 0 || seen&(1<<i) != 0 {
			return invalidSheet
		}
		seen |= 1 << i
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) {
			return invalidSheet
		}
	}
	if t, e := d.Token(); e != nil || t != json.Delim('}') || d.Decode(new(any)) != io.EOF || seen != (1<<len(fields))-1 {
		return invalidSheet
	}
	return nil
}

func (input matchInput) parseFile(text string) (MatchFile, error) {
	var sheet MatchFile
	if len(text) == 0 || len(text) > MaxMatchFile || !utf8.ValidString(text) {
		return sheet, errors.New("Choose a completed UTF-8 router worksheet up to 1 MiB.")
	}
	raw := []byte(strings.TrimPrefix(text, "\uFEFF"))
	if err := exactFields(raw, "schema", "matrix_id", "router", "version", "mode", "models", "decisions"); err != nil {
		return sheet, err
	}
	var doc struct {
		Decisions []json.RawMessage `json:"decisions"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Decisions) != len(input.cases) {
		return sheet, errors.New("Include exactly one decision for every assigned task. Mark unsupported tasks explicitly.")
	}
	if json.Unmarshal(raw, &sheet) != nil {
		return sheet, invalidSheet
	}
	if sheet.Schema != matchSchema || sheet.MatrixID != input.sheet.MatrixID || !slices.Equal(sheet.Models, input.models) {
		return sheet, errors.New("The worksheet belongs to a different source, scenario or model pool. Restore those settings or download a new worksheet.")
	}
	for _, label := range []string{sheet.Router, sheet.Version} {
		if !matchLabel.MatchString(label) || strings.TrimSpace(label) != label {
			return sheet, errors.New("Fill in the router and version. Use up to 64 letters, digits, spaces, dots, underscores or hyphens, starting with a letter or digit.")
		}
	}
	if sheet.Mode != "default" && sheet.Mode != "tuned" {
		return sheet, errors.New("Choose default or tuned for the router configuration.")
	}
	// Reorder by the source's task identity. File order can never determine
	// which tasks are attempted under a spending cap.
	byTask := make(map[string]int, len(input.cases))
	for i, c := range input.cases {
		byTask[c.Task] = i
	}
	ordered := make([]MatchChoice, len(input.cases))
	supported := 0
	for i, choice := range sheet.Decisions {
		if err := exactFields(doc.Decisions[i], "task", "family", "status", "model", "decision_ms", "decision_usd", "extra_calls"); err != nil {
			return sheet, fmt.Errorf("Decision %d needs all seven original fields. Supply explicit costs, time and calls, using zero where appropriate.", i+1)
		}
		pos, ok := byTask[choice.Task]
		if !ok || input.cases[pos].Family != choice.Family {
			return sheet, fmt.Errorf("Decision %d has an unknown or repeated task or a changed workload.", i+1)
		}
		delete(byTask, choice.Task)
		if choice.DecisionUSD == nil || choice.DecisionMS == nil || choice.ExtraCalls == nil ||
			!bounded(*choice.DecisionUSD, 1e6) || !bounded(*choice.DecisionMS, 120000) || *choice.ExtraCalls < 0 || *choice.ExtraCalls > 1000 {
			return sheet, fmt.Errorf("Check the routing charge, time and extra calls at decision %d.", i+1)
		}
		switch choice.Status {
		case "routed":
			if !slices.Contains(input.models, choice.Model) {
				return sheet, fmt.Errorf("Choose a model ID from this pool at decision %d.", i+1)
			}
		case "failed":
			if choice.Model != "" {
				return sheet, fmt.Errorf("Leave the model empty for router failure at decision %d.", i+1)
			}
		case "unsupported":
			if choice.Model != "" || *choice.DecisionMS != 0 || *choice.DecisionUSD != 0 || *choice.ExtraCalls != 0 {
				return sheet, fmt.Errorf("Unsupported decision %d requires an empty model and zero overhead. Record attempted routing as failed instead.", i+1)
			}
		default:
			return sheet, fmt.Errorf("Use routed, failed or unsupported at decision %d.", i+1)
		}
		if choice.Status != "unsupported" {
			supported++
		}
		ordered[pos] = choice
	}
	if supported == 0 {
		return sheet, errors.New("No matched tasks. Select a router that supports at least one assigned task.")
	}
	sheet.Decisions = ordered
	return sheet, nil
}
