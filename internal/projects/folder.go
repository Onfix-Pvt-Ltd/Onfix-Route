package projects

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

func cleanText(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) })
}

func folder(path string) (*os.File, string, error) {
	if !filepath.IsAbs(path) || !cleanText(path) || !localPath(path) {
		return nil, "", errFolder
	}
	// Check each component before descending. On Windows even resolving a link
	// can initiate a connection to a remote share.
	clean := filepath.Clean(path)
	base := filepath.VolumeName(clean) + string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(clean, base), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		base = filepath.Join(base, part)
		fi, e := os.Lstat(base)
		if e != nil || !fi.IsDir() || isLink(fi) {
			return nil, "", errFolder
		}
	}
	f, e := os.Open(clean)
	if e != nil {
		return nil, "", errFolder
	}
	id, e := fileIdentity(f)
	if e != nil {
		f.Close()
		return nil, "", errFolder
	}
	return f, id, nil
}

func sameFolder(path string, f *os.File) bool {
	current, _, e := folder(path)
	if e != nil {
		return false
	}
	defer current.Close()
	return sameFile(f, current)
}

func sameFile(a, b *os.File) bool {
	x, e := a.Stat()
	y, ee := b.Stat()
	return e == nil && ee == nil && os.SameFile(x, y)
}

// A portable single component also makes the clone destination unambiguous.
func childName(s string) bool {
	return s != "" && len(s) <= 200 && filepath.IsLocal(s) && s != "." && s != ".." &&
		!strings.ContainsAny(s, "/\\:<>\"|?*") && cleanText(s) && strings.TrimSpace(s) == s && !strings.HasSuffix(s, ".")
}

func createFolder(parent, name string) (string, *os.File, string, error) {
	if !childName(name) {
		return "", nil, "", errors.New("choose a single valid folder name")
	}
	dir, _, e := folder(parent)
	if e != nil {
		return "", nil, "", e
	}
	defer dir.Close()
	root, e := os.OpenRoot(filepath.Clean(parent))
	if e != nil {
		return "", nil, "", errFolder
	}
	defer root.Close()
	fi, e := root.Stat(".")
	parentInfo, ee := dir.Stat()
	if e != nil || ee != nil || !os.SameFile(fi, parentInfo) {
		return "", nil, "", errFolder
	}
	if root.Mkdir(name, 0700) != nil {
		return "", nil, "", errCreate
	}
	child, e := root.Open(name)
	if e != nil {
		return "", nil, "", errCreate
	}
	path := filepath.Join(parent, name)
	id, e := fileIdentity(child)
	if e != nil || !sameFolder(path, child) {
		child.Close()
		return "", nil, "", errChanged
	}
	return path, child, id, nil
}

func (s *Store) Create(parent, name string) (Project, error) {
	path, f, id, e := createFolder(parent, name)
	if e != nil {
		return Project{}, e
	}
	defer f.Close()
	return s.register(path, id, "", f)
}

var refName = regexp.MustCompile("^[a-zA-Z0-9_./-]{1,200}$")

func branch(path string, f *os.File) string {
	root, e := os.OpenRoot(path)
	if e != nil {
		return ""
	}
	defer root.Close()
	fi, e := root.Stat(".")
	original, ee := f.Stat()
	if e != nil || ee != nil || !os.SameFile(fi, original) {
		return ""
	}
	git, e := root.Lstat(".git")
	if e != nil || !git.IsDir() || isLink(git) {
		return ""
	}
	head := filepath.Join(".git", "HEAD")
	fi, e = root.Lstat(head)
	if e != nil || !fi.Mode().IsRegular() || isLink(fi) || fi.Size() > 256 {
		return ""
	}
	h, e := root.Open(head)
	if e != nil {
		return ""
	}
	defer h.Close()
	actual, e := h.Stat()
	if e != nil || !os.SameFile(actual, fi) {
		return ""
	}
	b, e := io.ReadAll(io.LimitReader(h, 257))
	if e != nil || len(b) > 256 {
		return ""
	}
	ref, ok := strings.CutPrefix(strings.TrimRight(string(b), "\r\n"), "ref: refs/heads/")
	if ok && refName.MatchString(ref) {
		return ref
	}
	return ""
}

func visible(name string) bool {
	n := strings.ToLower(name)
	if !cleanText(n) || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "id_") {
		return false
	}
	for _, word := range []string{"secret", "credential", "password", "passwd", "private", "token", "api_key", "apikey", "api-key", "api key", "keychain", "keystore"} {
		if strings.Contains(n, word) {
			return false
		}
	}
	switch n {
	case "node_modules", "env", "ssh", "netrc", "keys", "keys.json", "auth.json", "control.json", "gateway.sqlite", "projects.sqlite":
		return false
	}
	switch filepath.Ext(n) {
	case ".pem", ".key", ".env", ".p12", ".pfx", ".kdbx", ".jks", ".ppk":
		return false
	}
	return true
}

func (s *Store) Entries(id string) ([]Entry, error) {
	r, e := s.lookup(id)
	if e != nil {
		return nil, e
	}
	f, e := r.open()
	if e != nil {
		return nil, e
	}
	defer f.Close()
	// Bound both directory I/O and response size, including dotfile-heavy folders.
	raw, e := f.ReadDir(512)
	if e != nil && e != io.EOF {
		return nil, errors.New("could not list the project folder")
	}
	out := []Entry{}
	for _, item := range raw {
		if !visible(item.Name()) || item.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, e := item.Info()
		if e != nil || isLink(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
			continue
		}
		out = append(out, Entry{Name: item.Name(), Dir: info.IsDir()})
		if len(out) == 100 {
			break
		}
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
	return out, nil
}
