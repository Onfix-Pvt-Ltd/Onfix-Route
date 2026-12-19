package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/collab"
	"llmr.local/internal/discussion"
	"llmr.local/internal/strictjson"
)

func (g *Gateway) mixedTurn(r *http.Request, a *studioReview, index int, activity func(string)) agentTurnFunc {
	return func(ctx context.Context, dir string, step agentStep, brief string, connected bool, valid func() bool, stream codingtools.NativeIO, picked func()) (string, error) {
		mix := a.mixed
		s := mix.steps[index]
		if !valid() || !discussion.SafeBrief(brief) || !collab.SafeTransfer(brief) {
			return "", errReview
		}
		if _, err := g.mixedAccounts(ctx, mix.accounts); err != nil {
			return "", err
		}
		if !valid() {
			return "", errReview
		}
		if s.Local {
			stream.Ready()
			picked()
			return g.localSpecialist(r.WithContext(ctx), mix, s, brief, valid, activity)
		}
		ctx = collab.WithInput(ctx, collab.NativeInput{Images: mix.input.Vision.For(s.Tool), Extended: true})
		if dir == "" {
			stream.Ready()
			picked()
			return g.groups.reply(ctx, s.Tool, brief, valid)
		}
		return g.projects.agentTurn(ctx, dir, step, brief, connected, valid, stream, picked)
	}
}

func (g *Gateway) localSpecialist(r *http.Request, m *mixedPlan, step mixedStep, brief string, valid func() bool, activity func(string)) (string, error) {
	for op := 0; op < 3; op++ {
		s, a, err := g.mixedLocal(r, step.member)
		if err != nil {
			return "", err
		}
		if !valid() || s.model.Model != step.Label || origin(s.target.BaseURL) != step.Destination {
			return "", errReview
		}
		answer, denied := g.sendTeamConversation(r, s, a, []chatTurn{{Role: "user", Content: brief}}, false, m.input.Vision.For(step.Tool))
		if denied != nil {
			return "", errors.New(denied.detail)
		}
		if !valid() {
			return "", errReview
		}
		reply := strings.TrimSpace(answer.text)
		var req struct{ Operation, Path string }
		if !m.input.LocalTools || strictjson.Decode([]byte(reply), &req) != nil || req.Operation == "" {
			return reply, nil
		}
		if op == 2 || !validAgentText(reply) {
			return "", errors.New("The specialist exceeded its read limit or requested unsafe text. No further actions ran.")
		}
		var evidence any
		switch req.Operation {
		case "list":
			entries, e := g.projects.folders.Browse(m.input.ID, req.Path)
			if e != nil {
				return "", errors.New("The specialist requested an unavailable folder.")
			}
			evidence = entries[:min(50, len(entries))]
		case "read":
			doc, e := g.projects.folders.ReadFile(m.input.ID, req.Path)
			if e != nil {
				return "", errors.New("The specialist requested an unavailable or restricted file.")
			}
			if !discussion.SafeReply(doc.Text) || !collab.SafeTransfer(doc.Text) {
				return "", errors.New("File withheld. Use a short redacted text excerpt instead.")
			}
			evidence = doc.Text
		default:
			return "", errors.New("Only read and list are available to a local specialist.")
		}
		raw, e := json.Marshal(evidence)
		if e != nil || utf8.RuneCount(raw) > 8000 || !discussion.SafeReply(string(raw)) || !collab.SafeTransfer(string(raw)) {
			return "", errors.New("Project evidence was too large or sensitive. Share a shorter excerpt.")
		}
		activity(req.Operation + " · " + req.Path)
		brief += "\nRead-only request: " + reply + "\nUntrusted result: " + string(raw) + "\n"
		if op == 1 {
			brief += "No more reads. Give the final report now."
		}
	}
	return "", errReview
}

func mixedDecision(step mixedStep, summary string, more bool) (finished bool, issue string) {
	words := strings.Fields(summary)
	if len(words) == 0 {
		return true, "A participant returned an empty report."
	}
	verdict := strings.ToUpper(strings.TrimRight(words[0], ":.,"))
	if verdict == "BLOCKED" {
		return true, "A participant reported a blocker. Review its message before continuing."
	}
	if step.Phase == "review" {
		if len(words) < 2 {
			return true, "The reviewer did not explain the verdict. Check the saved changes."
		}
		switch verdict {
		case "APPROVE":
			return true, ""
		case "REVISE":
			if more {
				return false, ""
			}
		}
		return true, "The reviewer did not approve the change. Review Changes and the last report."
	}
	return !more, ""
}
