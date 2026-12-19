package projects

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const MaxDocumentBytes = 256 << 10

var (
	ErrRevision   = errors.New("the file or its folder changed on disk. Reopen the file or start a new preview")
	errEditorPath = errors.New("choose a visible file or folder within the project")
	errDocument   = errors.New("the editor supports UTF-8 text files up to 256 KiB")
	errSave       = errors.New("could not save the file with its existing permissions")
	editorWrites  sync.Mutex
)

type Document struct {
	Path     string `json:"path"`
	Text     string `json:"text"`
	Revision string `json:"revision"`
}

func editorName(s string) bool {
	if !utf8.ValidString(s) || !childName(s) || !visible(s) {
		return false
	}
	stem, _, _ := strings.Cut(strings.ToUpper(s), ".")
	stem = strings.TrimRight(stem, " ")
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$":
		return false
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if suffix, ok := strings.CutPrefix(stem, prefix); ok && utf8.RuneCountInString(suffix) == 1 && strings.Contains("0123456789¹²³", suffix) {
			return false
		}
	}
	return true
}

func editorPath(p string, allowRoot bool) bool {
	if p == "" {
		return allowRoot
	}
	if len(p) > 4096 {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if !editorName(part) {
			return false
		}
	}
	return true
}

// Walk one checked component at a time. Each Root pins the selected directory,
// and SameFile checks the handle against the entry observed before opening it.
func (s *Store) editorDir(id, p string) (*os.Root, error) {
	r, err := s.lookup(id)
	if err != nil {
		return nil, err
	}
	f, err := r.open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	root, err := os.OpenRoot(r.Path)
	if err != nil {
		return nil, errChanged
	}
	fi, err := f.Stat()
	actual, statErr := root.Stat(".")
	if err != nil || statErr != nil || !os.SameFile(fi, actual) {
		root.Close()
		return nil, errChanged
	}
	if p == "" {
		return root, nil
	}
	for _, name := range strings.Split(p, "/") {
		child, err := editorChild(root, name)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = child
	}
	return root, nil
}

func editorChild(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() || !editorVisible(info) {
		return nil, errEditorPath
	}
	child, err := root.OpenRoot(name)
	if err != nil {
		return nil, errEditorPath
	}
	d, err := child.Open(".")
	if err != nil {
		child.Close()
		return nil, errEditorPath
	}
	actual, err := d.Stat()
	matches := err == nil && os.SameFile(info, actual) && editorNamed(d, name)
	d.Close()
	if !matches {
		child.Close()
		return nil, errEditorPath
	}
	return child, nil
}

func (s *Store) Browse(id, p string) ([]Entry, error) {
	if !editorPath(p, true) {
		return nil, errEditorPath
	}
	root, err := s.editorDir(id, p)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, errEditorPath
	}
	defer dir.Close()
	raw, err := dir.ReadDir(512)
	if err != nil && err != io.EOF {
		return nil, errEditorPath
	}
	out := []Entry{}
	for _, entry := range raw {
		name := entry.Name()
		if !editorName(name) {
			continue
		}
		info, err := root.Lstat(name)
		if err != nil || !editorVisible(info) {
			continue
		}
		if !info.IsDir() {
			f, err := openEditorFile(root, name, info)
			if err != nil {
				continue
			}
			f.Close()
		}
		out = append(out, Entry{Name: name, Dir: info.IsDir()})
	}
	slices.SortFunc(out, func(a, b Entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	if len(out) > 100 {
		out = out[:100]
	}
	return out, nil
}

func openEditorFile(root *os.Root, name string, info os.FileInfo) (*os.File, error) {
	if !editorVisible(info) || !info.Mode().IsRegular() {
		return nil, errEditorPath
	}
	f, err := root.OpenFile(name, os.O_RDONLY|editorReadFlags, 0)
	if err != nil {
		return nil, errEditorPath
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !singleLink(f, actual) || !editorNamed(f, name) {
		f.Close()
		return nil, errEditorPath
	}
	return f, nil
}

type diskDocument struct {
	Document
	raw  string
	info os.FileInfo
}

func validText(s string) bool {
	return len(s) <= MaxDocumentBytes && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t' })
}

func normalizedLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func documentFromBytes(p, raw string) Document {
	return Document{
		Path:     p,
		Text:     normalizedLines(strings.TrimPrefix(raw, "\uFEFF")),
		Revision: fmt.Sprintf("%x", sha256.Sum256([]byte(raw))),
	}
}

func loadDocument(root *os.Root, p string, allowMissing bool) (diskDocument, error) {
	name := path.Base(p)
	fi, err := root.Lstat(name)
	if allowMissing && errors.Is(err, os.ErrNotExist) {
		return diskDocument{Document: Document{Path: p}}, nil
	}
	if err != nil {
		return diskDocument{}, errEditorPath
	}
	f, err := openEditorFile(root, name, fi)
	if err != nil {
		return diskDocument{}, err
	}
	defer f.Close()
	if fi.Size() > MaxDocumentBytes {
		return diskDocument{}, errDocument
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxDocumentBytes+1))
	if err != nil {
		return diskDocument{}, errEditorPath
	}
	raw := string(data)
	if !validText(raw) {
		return diskDocument{}, errDocument
	}
	return diskDocument{documentFromBytes(p, raw), raw, fi}, nil
}

// Retain the original newline style at each newline position. Additional
// lines inherit the last observed style. New documents default to LF.
func (d diskDocument) encode(text string) (string, error) {
	if !validText(text) {
		return "", errDocument
	}
	text = normalizedLines(text)
	var b strings.Builder
	if strings.HasPrefix(d.raw, "\uFEFF") {
		b.WriteRune('\uFEFF')
	}
	previous := d.raw
	eol := "\n"
	for {
		line, rest, found := strings.Cut(text, "\n")
		b.WriteString(line)
		if !found {
			break
		}
		if i := strings.IndexAny(previous, "\r\n"); i >= 0 {
			previous = previous[i:]
			end := 1
			if strings.HasPrefix(previous, "\r\n") {
				end = 2
			}
			eol = previous[:end]
			previous = previous[end:]
		} else {
			previous = ""
		}
		b.WriteString(eol)
		text = rest
	}
	if b.Len() > MaxDocumentBytes {
		return "", errDocument
	}
	return b.String(), nil
}

func (s *Store) fileParent(id, p string) (*os.Root, error) {
	if !editorPath(p, false) {
		return nil, errEditorPath
	}
	parent := path.Dir(p)
	if parent == "." {
		parent = ""
	}
	return s.editorDir(id, parent)
}

func (s *Store) ReadFile(id, p string) (Document, error) {
	root, err := s.fileParent(id, p)
	if err != nil {
		return Document{}, err
	}
	defer root.Close()
	d, err := loadDocument(root, p, false)
	return d.Document, err
}

func editBase(root *os.Root, p, revision string) (diskDocument, error) {
	d, err := loadDocument(root, p, true)
	if err == nil && d.Revision != revision {
		err = ErrRevision
	}
	if err == nil && d.info != nil {
		if d.info.Mode().Perm()&0222 == 0 {
			return diskDocument{}, errSave
		}
		// Opening without truncation checks the current caller's file write access.
		f, e := root.OpenFile(path.Base(p), os.O_WRONLY|editorReadFlags, 0)
		if e != nil {
			return diskDocument{}, errSave
		}
		actual, e := f.Stat()
		f.Close()
		if e != nil || !os.SameFile(actual, d.info) {
			return diskDocument{}, ErrRevision
		}
	}

	return d, err
}

func (s *Store) CheckEdit(id, p, revision, text string) (Document, error) {
	root, err := s.fileParent(id, p)
	if err != nil {
		return Document{}, err
	}
	defer root.Close()
	base, err := editBase(root, p, revision)
	if err != nil {
		return Document{}, err
	}
	if _, err = base.encode(text); err != nil {
		return Document{}, err
	}
	return base.Document, nil
}

func (s *Store) EditParentIdentity(id, p string) (string, error) {
	root, err := s.fileParent(id, p)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return "", errEditorPath
	}
	defer dir.Close()
	return fileIdentity(dir)
}

func (s *Store) SaveFile(id, p, revision, text string) (Document, error) {
	return s.saveFile(id, p, revision, text, "")
}

func (s *Store) SaveReviewed(id, p, revision, text, parentIdentity string) (Document, error) {
	if parentIdentity == "" {
		return Document{}, ErrRevision
	}
	return s.saveFile(id, p, revision, text, parentIdentity)
}

func (s *Store) saveFile(id, p, revision, text, parentIdentity string) (Document, error) {
	editorWrites.Lock()
	defer editorWrites.Unlock()
	root, err := s.fileParent(id, p)
	if err != nil {
		return Document{}, err
	}
	defer root.Close()
	base, err := editBase(root, p, revision)
	if err != nil {
		return Document{}, err
	}
	encoded, err := base.encode(text)
	if err != nil {
		return Document{}, err
	}
	parent, err := root.Open(".")
	if err != nil {
		return Document{}, errEditorPath
	}
	defer parent.Close()
	if parentIdentity != "" {
		actual, err := fileIdentity(parent)
		if err != nil || actual != parentIdentity {
			return Document{}, ErrRevision
		}
	}
	name := path.Base(p)
	temp := ".llmr-edit-" + rand.Text()
	staged, err := stageDocument(root, parent, temp, name, base.info)
	if err != nil {
		return Document{}, errSave
	}
	published := false
	defer func() {
		staged.Close()
		if !published {
			_ = root.Remove(temp)
		}
	}()
	if _, err = staged.WriteString(encoded); err != nil {
		return Document{}, errSave
	}
	if err = staged.Sync(); err != nil {
		return Document{}, errSave
	}
	// Reopen from the registry so moved or replaced parent directories cannot
	// redirect a pending edit to a different project location.
	current, err := s.fileParent(id, p)
	if err != nil {
		return Document{}, err
	}
	defer current.Close()
	actual, err := current.Stat(".")
	pinned, e := parent.Stat()
	if err != nil || e != nil || !os.SameFile(actual, pinned) {
		return Document{}, errChanged
	}
	now, err := editBase(current, p, revision)
	if err != nil {
		return Document{}, err
	}
	if base.info != nil && (!os.SameFile(base.info, now.info) || base.info.Mode() != now.info.Mode()) {
		return Document{}, ErrRevision
	}
	if err = publishDocument(parent, staged, temp, name, base.info != nil); err != nil {
		return Document{}, errSave
	}
	published = true
	return documentFromBytes(p, encoded), nil
}
