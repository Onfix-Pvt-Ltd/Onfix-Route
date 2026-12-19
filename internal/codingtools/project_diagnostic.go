package codingtools

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The event is discarded after classification. Never retain arguments,
// output, arbitrary error text, workspace paths or model-generated IDs.
type projectEventError struct {
	message string
	details string
}

func (e *projectEventError) Error() string { return e.message }

// ProjectDiagnostic is empty for errors without a classified CLI event.
func ProjectDiagnostic(err error) string {
	var issue *projectEventError
	if errors.As(err, &issue) {
		return issue.details
	}
	return ""
}

var eventIdentifier = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}(?:\.[a-z][a-z0-9_]{0,15})?$`)

func diagnosticName(name string) string {
	if name == "" {
		return "(none)"
	}
	if !eventIdentifier.MatchString(name) || !groupSafeText(name) ||
		strings.Contains(name, "__") || strings.HasPrefix(name, "sk_") ||
		strings.HasPrefix(name, "ghp_") || strings.HasPrefix(name, "llmr_") ||
		strings.Contains(name, "token") || strings.Contains(name, "secret") || strings.Contains(name, "password") {
		return "(redacted)"
	}
	return name
}

func projectEventFailure(reason string, e groupEvent, line int, edit bool) error {
	scope := "read-only"
	if edit {
		scope = "workspace-write"
	}
	var message string
	switch reason {
	case "unrecognized_tool", "namespaced_tool":
		message = "LLMR couldn’t verify a Codex tool in project-only mode. No report was shared. Copy the diagnostic details to check compatibility."
	case "write_in_read_only":
		message = "Codex reported a write during a read-only step. No report was shared. Check saved changes before continuing."
	case "external_tool":
		message = "Codex reported a connected tool during a project-only step. LLMR stopped before sharing its report."
	case "missing_code_host":
		message = "Codex couldn’t start its local Code Mode host. Check that the Codex installation includes codex-code-mode-host."
	case "invalid_event":
		message = "Codex returned an invalid event. LLMR could not verify the handoff. Check your CLI version."
	default:
		message = "Codex returned an unexpected project event. Check your Codex CLI version and review any saved changes."
	}
	details := fmt.Sprintf("Codex · %s · %s\nEvent %d · %s · %s\nTool %s · Namespace %s", scope, reason, line, diagnosticName(e.Type), diagnosticName(e.Item.Type), diagnosticName(e.Item.Tool), diagnosticName(e.Item.Namespace))
	return &projectEventError{message: message, details: details}
}
