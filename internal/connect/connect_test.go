package connect

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const baseURL = "http://127.0.0.1:8787/v1"
const inferenceKey = "llmr-secret-for-tests"

func fixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	return filepath.Join(root, "state"), filepath.Join(root, ".env")
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func checkRedacted(t *testing.T, message string, err error) {
	t.Helper()
	text := message
	if err != nil {
		text += err.Error()
	}
	for _, secret := range []string{inferenceKey, "original-secret", "user-secret"} {
		if strings.Contains(text, secret) {
			t.Fatal("secret exposed in output")
		}
	}
}

func TestPreviewAndReversibleRoundTrip(t *testing.T) {
	for _, original := range []string{
		"# Original comment\r\nexport OPENAI_API_KEY = \"original-secret\" # provider\r\nUNRELATED='value#literal'\r\n",
		"# includes BOM and no trailing newline\r\nOPENAI_BASE_URL=https://example.invalid/v1\r\nUNRELATED=keep",
		"\xef\xbb\xbfOPENAI_MODEL=\"original\"\nOPENAI_API_KEY='original-secret'\nOPENAI_BASE_URL=https://example.invalid/v1",
		"",
		"OPENAI_MODEL=custom # comment\nOPENAI_BASE_URL= # no value\nOPENAI_API_KEY=\"original-secret\"\n",
	} {
		t.Run(original[:min(len(original), 20)], func(t *testing.T) {
			state, path := fixture(t)
			write(t, path, original)
			message, err := Preview(state, path, baseURL, inferenceKey)
			if err != nil {
				t.Fatal(err)
			}
			checkRedacted(t, message, err)
			if !strings.Contains(message, "OPENAI_API_KEY=[redacted]") || read(t, path) != original {
				t.Fatal("preview incomplete or modified file")
			}
			if _, err := os.Stat(state); !os.IsNotExist(err) {
				t.Fatal("preview created state directory")
			}
			message, err = Apply(state, path, baseURL, inferenceKey)
			if err != nil {
				t.Fatal(err)
			}
			checkRedacted(t, message, err)
			installed := read(t, path)
			doc, err := parse([]byte(installed))
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range fields {
				pos := doc.positions(name)
				if len(pos) != 1 {
					t.Fatal("managed field missing or duplicated")
				}
			}
			if !strings.Contains(installed, inferenceKey) || !strings.Contains(installed, baseURL) {
				t.Fatal("connection not installed")
			}
			if strings.Contains(original, "\r\n") && bytes.Contains([]byte(strings.ReplaceAll(installed, "\r\n", "")), []byte("\n")) {
				t.Fatal("mixed line endings introduced")
			}
			if strings.Contains(original, "# provider") && !strings.Contains(installed, "# provider") {
				t.Fatal("inline comment lost")
			}
			dir, _ := journalDirectory(state)
			journalPath := journalLocation(dir, path)
			if runtime.GOOS != "windows" {
				info, err := os.Stat(journalPath)
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatal("journal permissions")
				}
			}
			message, err = Apply(state, path, baseURL, inferenceKey)
			if err != nil || read(t, path) != installed || !strings.Contains(message, "Already connected") {
				t.Fatal("repeated apply failed", err)
			}
			if _, err := Apply(state, path, baseURL, "different-key"); err == nil || read(t, path) != installed {
				t.Fatal("replacement connection was allowed")
			}
			message, err = Undo(state, path)
			if err != nil || read(t, path) != original {
				t.Fatal("exact undo failed", err)
			}
			checkRedacted(t, message, err)
			if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
				t.Fatal("journal not removed")
			}
			if _, err := Undo(state, path); err != nil {
				t.Fatal("undo not idempotent", err)
			}
		})
	}
}

func TestMissingDotenv(t *testing.T) {
	for _, addContent := range []bool{false, true} {
		state, path := fixture(t)
		if message, err := Preview(state, path, baseURL, inferenceKey); err != nil || !strings.Contains(message, "Create dotenv file") {
			t.Fatal(err, message)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("preview created missing file")
		}
		if _, err := Apply(state, path, baseURL, inferenceKey); err != nil {
			t.Fatal(err)
		}
		if addContent {
			write(t, path, read(t, path)+"EXTERNAL_SETTING=keep\n")
		}
		if _, err := Undo(state, path); err != nil {
			t.Fatal(err)
		}
		if addContent {
			if read(t, path) != "EXTERNAL_SETTING=keep\n" {
				t.Fatal("new user content lost")
			}
		} else if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("empty created file not removed")
		}
	}
}

func TestConflictPreservesAllUserChanges(t *testing.T) {
	state, path := fixture(t)
	write(t, path, "OPENAI_API_KEY=original-secret\nKEEP=before\n")
	if _, err := Apply(state, path, baseURL, inferenceKey); err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(read(t, path), inferenceKey, "user-secret", 1)
	changed = strings.Replace(changed, "KEEP=before", "KEEP=after", 1) + "NEW=1\n"
	write(t, path, changed)
	msg, err := Undo(state, path)
	if err == nil || !strings.Contains(msg, "OPENAI_API_KEY") || read(t, path) != "OPENAI_API_KEY=user-secret\nKEEP=after\nNEW=1\n" {
		t.Fatal("undo mismanaged conflicting or external settings", err)
	}
	checkRedacted(t, msg, err)
	// Only the conflicting field is still in the journal. User edits to
	// the previously removed URL/model must survive the next disconnect.
	write(t, path, "OPENAI_API_KEY="+inferenceKey+"\nKEEP=after\nNEW=1\nOPENAI_BASE_URL="+baseURL+"\nOPENAI_MODEL=auto\n")
	msg, err = Undo(state, path)
	if err != nil || read(t, path) != "OPENAI_API_KEY=original-secret\nKEEP=after\nNEW=1\nOPENAI_BASE_URL="+baseURL+"\nOPENAI_MODEL=auto\n" {
		t.Fatal("retry restored previously relinquished fields", err)
	}
	checkRedacted(t, msg, err)
}

func TestDuplicateAfterConnect(t *testing.T) {
	state, path := fixture(t)
	write(t, path, "OPENAI_API_KEY=original-secret\n")
	if _, err := Apply(state, path, baseURL, inferenceKey); err != nil {
		t.Fatal(err)
	}
	write(t, path, read(t, path)+"OPENAI_API_KEY=user-secret\n")
	if _, err := Undo(state, path); err == nil {
		t.Fatal("ambiguous managed field accepted")
	}
	if read(t, path) != "OPENAI_API_KEY="+inferenceKey+"\nOPENAI_API_KEY=user-secret\n" {
		t.Fatal("ambiguous fields were changed or other fields not restored")
	}
}

func TestUndoLeavesPreexistingMatchingField(t *testing.T) {
	state, path := fixture(t)
	write(t, path, "OPENAI_MODEL=auto\n")
	if _, err := Apply(state, path, baseURL, inferenceKey); err != nil {
		t.Fatal(err)
	}
	write(t, path, strings.Replace(read(t, path), "OPENAI_MODEL=auto", "OPENAI_MODEL=user-selected", 1))
	if _, err := Undo(state, path); err != nil || read(t, path) != "OPENAI_MODEL=user-selected\n" {
		t.Fatal("untouched field treated as owned", err)
	}
}

func TestRejectDuplicatesAndMalformedFiles(t *testing.T) {
	for _, input := range []string{
		"OPENAI_API_KEY=original-secret\nexport OPENAI_API_KEY=original-secret\n",
		"OPENAI_API_KEY=\"original-secret\nOPENAI_MODEL=x",
		"NO_EQUAL",
		"VAL=unfinished\\\nOPENAI_MODEL=x\n",
		"X=\"end\\\"",
		"X=\"closed\"invalid",
		"INVALID\x00=1",
		"INVALID=\xff",
	} {
		state, path := fixture(t)
		write(t, path, input)
		for _, fn := range []func(string, string, string, string) (string, error){Apply, Preview} {
			msg, err := fn(state, path, baseURL, inferenceKey)
			if err == nil || read(t, path) != input {
				t.Fatal("unsafe dotenv accepted")
			}
			checkRedacted(t, msg, err)
		}
	}
}

func TestPreserveMissingOrRenamedFile(t *testing.T) {
	state, path := fixture(t)
	write(t, path, "OTHER=one")
	if _, err := Apply(state, path, baseURL, inferenceKey); err != nil {
		t.Fatal(err)
	}
	renamed := path + ".moved"
	if err := os.Rename(path, renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(state, path); err == nil {
		t.Fatal("removed original file unreported")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("deleted file recreated")
	}
	if err := os.Rename(renamed, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(state, path); err != nil || read(t, path) != "OTHER=one" {
		t.Fatal("could not restore moved file after replacement", err)
	}
}

func TestSymlinkAndSettings(t *testing.T) {
	state, path := fixture(t)
	target := path + ".target"
	write(t, target, "KEEP=1")
	if err := os.Symlink(target, path); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err := Apply(state, path, baseURL, inferenceKey); err == nil || read(t, target) != "KEEP=1" {
		t.Fatal("symlink accepted")
	}
	parentLink := filepath.Join(filepath.Dir(path), "linked")
	dir := filepath.Join(filepath.Dir(path), "real")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, parentLink); err != nil {
		t.Skip("directory symlinks unavailable")
	}
	if _, err := Apply(state, filepath.Join(parentLink, ".env"), baseURL, inferenceKey); err == nil {
		t.Fatal("symlink parent accepted")
	}
}

func TestInvalidSettings(t *testing.T) {
	state, path := fixture(t)
	for _, bad := range []string{"https://remote.example/v1", "http://127.0.0.1:0/v1", "http://127.0.0.1:8787/v1?x=y", "http://secret@127.0.0.1:8787/v1", "http://127.0.0.1:8787/v1\nOPENAI_MODEL=bad"} {
		if _, err := Preview(state, path, bad, inferenceKey); err == nil {
			t.Fatal("invalid setting accepted")
		}
	}
	if _, err := Preview(state, path, baseURL, "bad\nVALUE=no"); err == nil {
		t.Fatal("key injection accepted")
	}
}

func TestLockAndCrashRecovery(t *testing.T) {
	state, path := fixture(t)
	write(t, path, "KEEP=1")
	location, unlock, err := lockJournal(state, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(state, path, baseURL, inferenceKey); err == nil {
		t.Fatal("concurrent connection accepted")
	}
	unlock()
	before, err := readSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	values, _ := settings(baseURL, inferenceKey)
	_, j, err := prepare(path, before, values)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a process that saved the journal and ended before touching
	// the target file.
	data, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(location, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(state, path); err != nil || read(t, path) != "KEEP=1" {
		t.Fatal("failed journal-first interruption recovery", err)
	}
}
