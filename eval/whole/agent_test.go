package whole

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"llmr.local/eval/code"
	"llmr.local/eval/extract"
	"llmr.local/eval/fixture"
	"llmr.local/internal/chat"
)

func agentTool(name, id, args string) chat.Result {
	return chat.Result{Trace: chat.Trace{Done: true, Finish: "tool_calls"}, ToolName: name, ToolID: id, ToolArgs: args}
}

func agentText(text string) chat.Result {
	return chat.Result{Trace: chat.Trace{Done: true, Finish: "stop"}, Text: text}
}

func checkAgentBody(t *testing.T, raw []byte) request {
	t.Helper()
	var got request
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("invalid request: %v", err)
	}
	if got.Model != "agent-model" || got.MaxTokens != 97 || !got.Stream || !got.StreamOptions["include_usage"] {
		t.Fatal("request does not preserve model, output limit and streaming settings")
	}
	return got
}

func checkForcedTool(t *testing.T, got request, name string) {
	t.Helper()
	if name == "" {
		if len(got.Tools) != 0 || got.ToolChoice != nil {
			t.Fatal("tools were available outside a forced tool turn")
		}
		return
	}
	wantChoice := map[string]any{"type": "function", "function": map[string]any{"name": name}}
	if len(got.Tools) != 1 || got.Tools[0].Type != "function" || got.Tools[0].Function.Name != name || !reflect.DeepEqual(got.ToolChoice, wantChoice) {
		t.Fatalf("wrong forced tool for %s", name)
	}
	schema := got.Tools[0].Function.Parameters
	if schema.Type != "object" || schema.AdditionalProperties {
		t.Fatal("tool should accept only its documented fields")
	}
	if name == "read_file" {
		if len(schema.Properties) != 0 || len(schema.Required) != 0 {
			t.Fatal("read_file accepts unexpected arguments")
		}
	} else if len(schema.Properties) != 1 || schema.Properties["replacement"].Type != "string" || !reflect.DeepEqual(schema.Required, []string{"replacement"}) {
		t.Fatal("replace_return arguments are not a single required string")
	}
}

func TestAgentCodeHistoryAndGrade(t *testing.T) {
	for _, task := range code.Tasks() {
		t.Run(task.ID, func(t *testing.T) {
			path, source, issue := code.Source(task.ID)
			initial := []message{textMessage("system", codeInstruction), textMessage("user", fmt.Sprintf("Issue: %s\n\nFile: %s", issue, path))}
			read := agentTool("read_file", "read_123", "{ }\n")
			edit := agentTool("replace_return", "edit_456", task.Example)
			history := initial
			calls := 0
			grades := 0
			original := task.Grade
			task.Grade = func(raw string) error {
				grades++
				if calls != 3 || raw != task.Example {
					t.Fatal("grader saw an unacknowledged or different edit")
				}
				return original(raw)
			}
			status, edits := play(task, "agent-model", 97, func(action string, raw []byte) chat.Result {
				got := checkAgentBody(t, raw)
				if !reflect.DeepEqual(got.Messages, history) {
					t.Fatalf("history changed before %s: %+v", action, got.Messages)
				}
				if grades != 0 {
					t.Fatal("graded before final acknowledgement")
				}
				calls++
				switch calls {
				case 1:
					if action != "read" || strings.Contains(*got.Messages[1].Content, source) {
						t.Fatal("read should start with issue and path only")
					}
					checkForcedTool(t, got, "read_file")
					history = append(history,
						message{Role: "assistant", ToolCalls: []toolCall{{ID: "read_123", Type: "function", Function: callFunction{Name: "read_file", Arguments: "{ }\n"}}}},
						message{Role: "tool", ToolCallID: "read_123", Content: &source},
					)
					return read
				case 2:
					if action != "edit" {
						t.Fatal("unexpected action after reading the virtual file")
					}
					checkForcedTool(t, got, "replace_return")
					success := "Edit applied."
					history = append(history,
						message{Role: "assistant", ToolCalls: []toolCall{{ID: "edit_456", Type: "function", Function: callFunction{Name: "replace_return", Arguments: task.Example}}}},
						message{Role: "tool", ToolCallID: "edit_456", Content: &success},
					)
					return edit
				case 3:
					if action != "finish" {
						t.Fatal("unexpected action after editing")
					}
					checkForcedTool(t, got, "")
					return agentText("Fixed.")
				default:
					t.Fatal("agent exceeded three calls")
					return chat.Result{}
				}
			})
			if status != "passed" || edits != 1 || calls != 3 || grades != 1 {
				t.Fatalf("status=%s edits=%d calls=%d grades=%d", status, edits, calls, grades)
			}
		})
	}
}

func TestAgentWrongCodeEditsStillRequireFinalAcknowledgement(t *testing.T) {
	for _, task := range code.Tasks() {
		t.Run(task.ID, func(t *testing.T) {
			responses := []chat.Result{
				agentTool("read_file", "call-read", "{}"),
				agentTool("replace_return", "call-edit", task.Wrong),
				agentText("Fixed."),
			}
			calls := 0
			status, edits := play(task, "agent-model", 97, func(_ string, _ []byte) chat.Result {
				if calls >= len(responses) {
					t.Fatal("made another call after acknowledgement")
				}
				response := responses[calls]
				calls++
				return response
			})
			if status != "incorrect" || edits != 1 || calls != 3 {
				t.Fatalf("status=%s edits=%d calls=%d", status, edits, calls)
			}
		})
	}
}

func TestAgentInvoices(t *testing.T) {
	for _, task := range extract.Tasks()[:12] {
		t.Run(task.ID, func(t *testing.T) {
			for _, entry := range []struct {
				answer, want string
			}{{task.Example, "passed"}, {task.Wrong, "incorrect"}} {
				calls := 0
				status, edits := play(task, "agent-model", 97, func(action string, raw []byte) chat.Result {
					calls++
					got := checkAgentBody(t, raw)
					checkForcedTool(t, got, "")
					if action != "invoice" || len(got.Messages) != len(task.Messages) {
						t.Fatal("invoice task changed messages")
					}
					for i, msg := range task.Messages {
						if !reflect.DeepEqual(textMessage(msg.Role, msg.Content), got.Messages[i]) {
							t.Fatal("invoice task changed a message")
						}
					}
					return agentText(entry.answer)
				})
				if status != entry.want || edits != 0 || calls != 1 {
					t.Fatalf("status=%s edits=%d calls=%d", status, edits, calls)
				}
			}
		})
	}
}

func TestAgentRejectsIncompleteUnsafeAndRepeatedTools(t *testing.T) {
	task := code.Tasks()[0]
	read := agentTool("read_file", "call-read", "{}")
	edit := agentTool("replace_return", "call-edit", task.Example)
	ack := agentText("Done.")
	wrongEdit := agentTool("replace_return", "call-edit", task.Wrong)
	textTool := read
	textTool.Text = "Reading now."
	interruptedEdit := edit
	interruptedEdit.Done = false
	interruptedEdit.Err = io.ErrUnexpectedEOF
	interruptedFinish := ack
	interruptedFinish.Done = false
	interruptedFinish.Err = io.ErrUnexpectedEOF
	cases := []struct {
		name      string
		responses []chat.Result
		status    string
		edits     int
		grades    int
	}{
		{"unexpected first tool", []chat.Result{edit}, "invalid", 0, 0},
		{"extra read field", []chat.Result{agentTool("read_file", "call-read", `{"path":"../outside"}`)}, "invalid", 0, 0},
		{"null read arguments", []chat.Result{agentTool("read_file", "call-read", `null`)}, "invalid", 0, 0},
		{"trailing object", []chat.Result{agentTool("read_file", "call-read", `{}{}`)}, "invalid", 0, 0},
		{"mixed read content", []chat.Result{textTool}, "invalid", 0, 0},
		{"unsafe call ID", []chat.Result{agentTool("read_file", "a\nforged", "{}")}, "invalid", 0, 0},
		{"empty call ID", []chat.Result{agentTool("read_file", "", "{}")}, "invalid", 0, 0},
		{"upstream error", []chat.Result{{Err: chat.HTTPError(500)}}, "failed", 0, 0},
		{"multiple choices", []chat.Result{{Err: errors.New("unexpected stream choice")}}, "invalid", 0, 0},
		{"second read", []chat.Result{read, read}, "invalid", 0, 0},
		{"reused call ID", []chat.Result{read, agentTool("replace_return", "call-read", task.Example)}, "invalid", 0, 0},
		{"duplicated replacement", []chat.Result{read, agentTool("replace_return", "call-edit", `{"replacement":"true","replacement":"false"}`)}, "invalid", 0, 0},
		{"unsafe expression", []chat.Result{read, agentTool("replace_return", "call-edit", `{"replacement":"panic(\"x\")"}`)}, "invalid", 0, 0},
		{"wrong return type", []chat.Result{read, agentTool("replace_return", "call-edit", `{"replacement":"total"}`)}, "invalid", 0, 0},
		{"interrupted edit", []chat.Result{read, interruptedEdit}, "interrupted", 0, 0},
		{"interrupted finish", []chat.Result{read, edit, interruptedFinish}, "interrupted", 1, 0},
		{"partial error after edit", []chat.Result{read, edit, {Text: "Fixed", Err: errors.New("invalid or failed stream")}}, "interrupted", 1, 0},
		{"http error after edit", []chat.Result{read, edit, {Err: chat.HTTPError(500)}}, "interrupted", 1, 0},
		{"duplicate edit", []chat.Result{read, edit, agentTool("replace_return", "call-repeat", task.Example)}, "duplicate", 1, 0},
		{"unavailable final read", []chat.Result{read, edit, read}, "invalid", 1, 0},
		{"empty acknowledgement", []chat.Result{read, edit, agentText("  \n")}, "invalid", 1, 0},
		{"incorrect edit", []chat.Result{read, wrongEdit, ack}, "incorrect", 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls, grades := 0, 0
			check := task
			check.Grade = func(raw string) error {
				grades++
				return task.Grade(raw)
			}
			status, edits := play(check, "agent-model", 97, func(_ string, _ []byte) chat.Result {
				if calls >= len(tc.responses) {
					t.Fatal("agent retried or made an extra call")
				}
				r := tc.responses[calls]
				calls++
				return r
			})
			if status != tc.status || edits != tc.edits || calls != len(tc.responses) || grades != tc.grades {
				t.Fatalf("status=%s edits=%d calls=%d grades=%d", status, edits, calls, grades)
			}
		})
	}
}

func TestAgentInvoiceRequiresCleanCompletion(t *testing.T) {
	task := extract.Tasks()[0]
	task.Grade = func(string) error { t.Fatal("graded an incomplete invoice"); return nil }
	partial := agentText(task.Example)
	partial.Done = false
	cases := []struct {
		response chat.Result
		want     string
	}{
		{partial, "interrupted"},
		{agentTool("read_file", "call-read", "{}"), "invalid"},
		{agentText(""), "invalid"},
		{chat.Result{Trace: chat.Trace{Done: true, Finish: "length"}, Text: task.Example}, "invalid"},
	}
	for _, tc := range cases {
		calls := 0
		status, edits := play(task, "agent-model", 97, func(_ string, _ []byte) chat.Result {
			calls++
			return tc.response
		})
		if status != tc.want || edits != 0 || calls != 1 {
			t.Fatalf("status=%s edits=%d calls=%d", status, edits, calls)
		}
	}
}

func TestAgentUnknownFixture(t *testing.T) {
	task := fixture.Task{ID: "unknown", Family: "code", Grade: func(string) error { return nil }}
	status, edits := play(task, "agent-model", 97, func(_ string, _ []byte) chat.Result {
		t.Fatal("made an upstream call for an unknown fixture")
		return chat.Result{}
	})
	if status != "invalid" || edits != 0 {
		t.Fatalf("status=%s edits=%d", status, edits)
	}
}
