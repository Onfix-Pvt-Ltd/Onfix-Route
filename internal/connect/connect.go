package connect

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const maxFileSize = 1 << 20

var safeValue = regexp.MustCompile(`^[A-Za-z0-9._:/\[\]-]+$`)

type edit struct {
	Name    string `json:"name"`
	Existed bool   `json:"existed"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after"`
}

type journal struct {
	Version      int    `json:"version"`
	Path         string `json:"path"`
	OriginalLast string `json:"original_last,omitempty"`
	JoinedLast   bool   `json:"joined_last"`
	FileExisted  bool   `json:"file_existed"`
	Edits        []edit `json:"edits"`
}

type snapshot struct {
	data   []byte
	mode   os.FileMode
	exists bool
}

func settings(baseURL, key string) (map[string]string, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.Path != "/v1" || !safeValue.MatchString(baseURL) {
		return nil, errors.New("connection requires a loopback HTTP base URL ending in /v1")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	port, portErr := strconv.Atoi(u.Port())
	if portErr != nil || port < 1 || port > 65535 || (host != "localhost" && (ip == nil || !ip.IsLoopback())) {
		return nil, errors.New("connection requires an explicit loopback host and port")
	}
	if len(key) > 512 || !safeValue.MatchString(key) {
		return nil, errors.New("inference key contains unsupported characters")
	}
	return map[string]string{fields[0]: baseURL, fields[1]: key, fields[2]: "auto"}, nil
}

// Preview reports field changes without modifying the file or the state directory.
func Preview(stateDir, path, baseURL, key string) (string, error) {
	values, err := settings(baseURL, key)
	if err != nil {
		return "", err
	}
	path, err = dotenvPath(path)
	if err != nil {
		return "", err
	}
	before, err := readSnapshot(path)
	if err != nil {
		return "", err
	}
	if saved, err := readJournalAt(stateDir, path); err != nil {
		return "", err
	} else if saved != nil {
		return existingConnection(*saved, before, values)
	}
	_, j, err := prepare(path, before, values)
	if err != nil {
		return "", err
	}
	return describe(j, values), nil
}

// Apply persists the restoration journal before any change to the app's .env.
// A process crash between the writes leaves sufficient state for Undo.
func Apply(stateDir, path, baseURL, key string) (string, error) {
	values, err := settings(baseURL, key)
	if err != nil {
		return "", err
	}
	path, err = dotenvPath(path)
	if err != nil {
		return "", err
	}
	location, unlock, err := lockJournal(stateDir, path)
	if err != nil {
		return "", err
	}
	defer unlock()
	before, err := readSnapshot(path)
	if err != nil {
		return "", err
	}
	saved, err := loadJournal(location, path)
	if err != nil {
		return "", err
	}
	if saved != nil {
		return existingConnection(*saved, before, values)
	}
	after, j, err := prepare(path, before, values)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(j)
	if err != nil {
		return "", errors.New("could not serialize restoration journal")
	}
	if err := writeAtomic(location, data, 0600, snapshot{}); err != nil {
		return "", fmt.Errorf("save restoration journal: %w", err)
	}
	if !bytes.Equal(before.data, after) || !before.exists {
		if err := writeAtomic(path, after, before.mode, before); err != nil {
			// Leave the journal for Undo even when the second write failed.
			return "", fmt.Errorf("apply connection (restoration journal retained): %w", err)
		}
	}
	return describe(j, values), nil
}

func prepare(path string, before snapshot, values map[string]string) ([]byte, journal, error) {
	j := journal{Version: 1, Path: path, FileExisted: before.exists}
	d, err := parse(before.data)
	if err != nil {
		return nil, j, err
	}
	ending := d.newline()
	originalCount := len(d.lines)
	for _, name := range fields {
		indices := d.positions(name)
		if len(indices) > 1 {
			return nil, j, fmt.Errorf("duplicate %s assignments; resolve them before connecting", name)
		}
		e := edit{Name: name}
		if len(indices) == 1 {
			l := &d.lines[indices[0]]
			if len(l.text) > 16384 {
				return nil, j, fmt.Errorf("%s assignment is too large to back up safely", name)
			}
			e.Existed, e.Before = true, l.text
			e.After = l.prefix + values[name] + l.suffix
			l.text = e.After
		} else {
			e.After = name + "=" + values[name]
		}
		j.Edits = append(j.Edits, e)
	}
	// Append after existing lines so their positions and endings stay intact.
	for _, e := range j.Edits {
		if e.Existed {
			continue
		}
		if len(d.lines) == originalCount && originalCount > 0 && d.lines[originalCount-1].end == "" {
			last := &d.lines[originalCount-1]
			j.JoinedLast = true
			originalLast := last.text
			for _, restore := range j.Edits {
				if restore.Existed && last.name == restore.Name {
					originalLast = restore.Before
				}
			}
			j.OriginalLast = fmt.Sprintf("%x", sha256.Sum256([]byte(originalLast)))
			last.end = ending
		}
		d.lines = append(d.lines, line{text: e.After, name: e.Name, end: ending})
	}
	return d.bytes(), j, nil
}

func describe(j journal, values map[string]string) string {
	var lines []string
	if !j.FileExisted {
		lines = append(lines, "+ Create dotenv file")
	}
	for _, e := range j.Edits {
		value := values[e.Name]
		if e.Name == fields[1] {
			value = "[redacted]"
		}
		op := "+"
		if e.Existed {
			op = "~"
			if e.Before == e.After {
				op = "="
			}
		}
		lines = append(lines, fmt.Sprintf("%s %s=%s", op, e.Name, value))
	}
	return strings.Join(lines, "\n")
}

func existingConnection(saved journal, before snapshot, values map[string]string) (string, error) {
	if len(saved.Edits) != len(fields) {
		return "", errors.New("connection has unresolved conflicts; disconnect first")
	}
	d, err := parse(before.data)
	if err != nil {
		return "", err
	}
	for _, e := range saved.Edits {
		pos := d.positions(e.Name)
		if len(pos) != 1 || d.lines[pos[0]].text != e.After {
			return "", errors.New("existing connection has changed or was interrupted; disconnect first")
		}
		l := d.lines[pos[0]]
		if l.prefix+values[e.Name]+l.suffix != e.After {
			return "", errors.New("a different connection is already recorded; disconnect first")
		}
	}
	return "Already connected. No settings changed.", nil
}

// Undo restores assignments whose complete line still matches the installed
// value. Changes to other fields and conflicted assignments are preserved.
func Undo(stateDir, path string) (string, error) {
	path, err := dotenvPath(path)
	if err != nil {
		return "", err
	}
	location, unlock, err := lockJournal(stateDir, path)
	if err != nil {
		return "", err
	}
	defer unlock()
	j, err := loadJournal(location, path)
	if err != nil {
		return "", err
	}
	if j == nil {
		return "No recorded connection. No settings changed.", nil
	}
	before, err := readSnapshot(path)
	if err != nil {
		return "", err
	}
	if !before.exists && j.FileExisted {
		return "", errors.New("dotenv file was removed; restoration journal retained")
	}
	d, err := parse(before.data)
	if err != nil {
		return "", err
	}
	var conflicts []string
	var restored []string
	var remaining []edit
	var deleted = make(map[int]bool)
	joinedTailRemoved := false
	for _, e := range j.Edits {
		if e.Existed && e.Before == e.After {
			// No edit was needed, so this field has never been owned.
			continue
		}
		pos := d.positions(e.Name)
		if len(pos) == 0 && !e.Existed {
			continue
		}
		if len(pos) != 1 {
			conflicts = append(conflicts, e.Name)
			remaining = append(remaining, e)
			continue
		}
		index := pos[0]
		l := &d.lines[index]
		if e.Existed && l.text == e.Before {
			continue
		}
		if l.text != e.After {
			conflicts = append(conflicts, e.Name)
			remaining = append(remaining, e)
			continue
		}
		if e.Existed {
			l.text = e.Before
		} else {
			deleted[index] = true
			joinedTailRemoved = true
		}
		restored = append(restored, e.Name)
	}
	kept := make([]line, 0, len(d.lines))
	for i, l := range d.lines {
		if !deleted[i] {
			kept = append(kept, l)
		}
	}
	d.lines = kept
	if j.JoinedLast && joinedTailRemoved && len(remaining) == 0 && len(d.lines) > 0 {
		last := &d.lines[len(d.lines)-1]
		if fmt.Sprintf("%x", sha256.Sum256([]byte(last.text))) == j.OriginalLast {
			last.end = ""
		}
	}
	after := d.bytes()
	if before.exists && !bytes.Equal(before.data, after) {
		if !j.FileExisted && len(after) == 0 {
			// We created this file and no unrelated content remains.
			if err := verifySnapshot(path, before); err != nil {
				return "", err
			}
			if err := os.Remove(path); err != nil {
				return "", fmt.Errorf("remove empty created dotenv: %w", err)
			}
		} else if err := writeAtomic(path, after, before.mode, before); err != nil {
			return "", fmt.Errorf("restore dotenv: %w", err)
		}
	}
	sort.Strings(restored)
	sort.Strings(conflicts)
	var messages []string
	if len(restored) > 0 {
		messages = append(messages, "Restored: "+strings.Join(restored, ", "))
	}
	if len(conflicts) > 0 {
		// Relinquish fields already restored. Retain only conflicts so later
		// edits to restored settings cannot be reclaimed during another undo.
		current, err := readSnapshot(location)
		if err != nil {
			return strings.Join(messages, "\n"), err
		}
		j.Edits = remaining
		data, err := json.Marshal(j)
		if err != nil {
			return strings.Join(messages, "\n"), errors.New("could not update restoration journal")
		}
		if err := writeAtomic(location, data, 0600, current); err != nil {
			return strings.Join(messages, "\n"), fmt.Errorf("update restoration journal: %w", err)
		}
		messages = append(messages, "Left changed fields untouched: "+strings.Join(conflicts, ", ")+". Restoration journal retained.")
		return strings.Join(messages, "\n"), errors.New("some connection fields changed after setup")
	}
	if err := os.Remove(location); err != nil && !errors.Is(err, os.ErrNotExist) {
		return strings.Join(messages, "\n"), fmt.Errorf("remove restoration journal: %w", err)
	}
	messages = append(messages, "Disconnected. Unrelated settings preserved.")
	return strings.Join(messages, "\n"), nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func dotenvPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("provide the app's .env file path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", errors.New("invalid dotenv path")
	}
	base := strings.ToLower(filepath.Base(absolute))
	if base != ".env" && !strings.HasPrefix(base, ".env.") {
		return "", errors.New("choose a file named .env or .env.*")
	}
	if err := checkPath(absolute); err != nil {
		return "", err
	}
	return absolute, nil
}

// Refuse symlinked paths, junctions and aliases resolving elsewhere. A missing
// final component is allowed when all parent directories already exist.
func checkPath(path string) error {
	parent := filepath.Dir(path)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return fmt.Errorf("parent directory unavailable: %w", err)
	}
	if !samePath(filepath.Clean(resolved), filepath.Clean(parent)) {
		return errors.New("symlinked parent directory is unsupported")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected a regular file")
	}
	resolved, err = filepath.EvalSymlinks(path)
	if err != nil || !samePath(filepath.Clean(resolved), filepath.Clean(path)) {
		return errors.New("symlinked file is unsupported")
	}
	return nil
}

func readSnapshot(path string) (snapshot, error) {
	if err := checkPath(path); err != nil {
		return snapshot{}, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return snapshot{mode: 0600}, nil
	}
	if err != nil {
		return snapshot{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return snapshot{}, errors.New("expected a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return snapshot{}, err
	}
	if len(data) > maxFileSize {
		return snapshot{}, errors.New("dotenv or restoration journal exceeds size limit")
	}
	return snapshot{data: data, mode: info.Mode().Perm(), exists: true}, nil
}

func verifySnapshot(path string, expected snapshot) error {
	actual, err := readSnapshot(path)
	if err != nil {
		return err
	}
	if expected.exists != actual.exists || (expected.exists && (expected.mode != actual.mode || !bytes.Equal(expected.data, actual.data))) {
		return errors.New("file changed during operation; retry")
	}
	return nil
}

func writeAtomic(path string, data []byte, mode os.FileMode, expected snapshot) error {
	if err := verifySnapshot(path, expected); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".llmr-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = verifySnapshot(path, expected); err != nil {
		return err
	}
	if !expected.exists {
		// Install the final name atomically and fail if a concurrent
		// writer already created it. The temporary name is always removed.
		return InstallNew(tmp, path)
	}
	return os.Rename(tmp, path)
}

func journalDirectory(stateDir string) (string, error) {
	if stateDir == "" {
		return "", errors.New("provide an LLMR state directory")
	}
	abs, err := filepath.Abs(stateDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(abs, "connections"), nil
}

func journalLocation(dir, path string) string {
	name := path
	if runtime.GOOS == "windows" {
		name = strings.ToLower(name)
	}
	return filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(name))))
}

func readJournalAt(stateDir, path string) (*journal, error) {
	dir, err := journalDirectory(stateDir)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return loadJournal(journalLocation(dir, path), path)
}

func lockJournal(stateDir, path string) (string, func(), error) {
	dir, err := journalDirectory(stateDir)
	if err != nil {
		return "", nil, err
	}
	if err = ensureDirectory(dir); err != nil {
		return "", nil, err
	}
	location := journalLocation(dir, path)
	if err := checkPath(location); err != nil {
		return "", nil, err
	}
	unlock, err := acquireLock(location + ".lock")
	return location, unlock, err
}

func ensureDirectory(dir string) error {
	// Resolve the nearest existing ancestor before creating any directories.
	for parent := dir; ; parent = filepath.Dir(parent) {
		info, err := os.Lstat(parent)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("state directory must be a real directory")
		}
		resolved, err := filepath.EvalSymlinks(parent)
		if err != nil || !samePath(filepath.Clean(resolved), filepath.Clean(parent)) {
			return errors.New("symlinked state directory is unsupported")
		}
		break
	}
	return os.MkdirAll(dir, 0700)
}

func loadJournal(location, path string) (*journal, error) {
	s, err := readSnapshot(location)
	if err != nil || !s.exists {
		return nil, err
	}
	var j journal
	if json.Unmarshal(s.data, &j) != nil || j.Version != 1 || !samePath(j.Path, path) || len(j.Edits) == 0 || len(j.Edits) > len(fields) {
		return nil, errors.New("invalid restoration journal")
	}
	seen := make(map[string]bool)
	for _, e := range j.Edits {
		valid := false
		for _, field := range fields {
			valid = valid || e.Name == field
		}
		if !valid || seen[e.Name] {
			return nil, errors.New("invalid restoration journal")
		}
		seen[e.Name] = true
		for _, raw := range []string{e.Before, e.After} {
			if raw == "" && !e.Existed && raw == e.Before {
				continue
			}
			line, err := parse([]byte(raw))
			if err != nil || len(line.lines) != 1 || line.lines[0].name != e.Name || line.lines[0].end != "" {
				return nil, errors.New("invalid restoration journal")
			}
		}
	}
	return &j, nil
}
