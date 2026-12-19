package projects

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Checkout describes the nearest working tree for native task approval,
// including a registered subfolder or a linked checkout. No Git subprocess
// runs during validation and no repository configuration is executed.
type Checkout struct {
	Label          string
	identity, head string
}

var detachedHead = regexp.MustCompile("^(?:[0-9a-f]{40}|[0-9a-f]{64})$")
var errCheckout = errors.New("Cannot verify the Git checkout for this folder. Check its local Git metadata and review the task again.")

func (p Project) Checkout() (Checkout, error) {
	if !p.Available || !filepath.IsAbs(p.Path) {
		return Checkout{}, errCheckout
	}
	for dir := p.Path; ; dir = filepath.Dir(dir) {
		meta := filepath.Join(dir, ".git")
		info, err := os.Lstat(meta)
		if errors.Is(err, os.ErrNotExist) {
			if filepath.Dir(dir) == dir {
				return Checkout{}, nil
			}
			continue
		}
		if err != nil || isLink(info) {
			return Checkout{}, errCheckout
		}
		if !info.IsDir() {
			link, err := checkoutLine(dir, ".git")
			path, ok := strings.CutPrefix(link, "gitdir: ")
			if err != nil || !ok || path == "" {
				return Checkout{}, errCheckout
			}
			if !filepath.IsAbs(path) {
				if filepath.VolumeName(path) != "" || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "\\") {
					return Checkout{}, errCheckout
				}
				path = filepath.Join(dir, path)
			}
			meta = filepath.Clean(path)
			// Require local Git metadata, never an arbitrary pointer to a file.
			if !strings.Contains(filepath.ToSlash(meta), "/.git/") {
				return Checkout{}, errCheckout
			}
		}
		root, identity, err := folder(meta)
		if err != nil {
			return Checkout{}, errCheckout
		}
		defer root.Close()
		head, err := checkoutLine(meta, "HEAD")
		if err != nil || !sameFolder(meta, root) {
			return Checkout{}, errCheckout
		}
		label, ok := strings.CutPrefix(head, "ref: refs/heads/")
		if !ok || !refName.MatchString(label) {
			if !detachedHead.MatchString(head) {
				return Checkout{}, errCheckout
			}
			label = "Detached · " + head[:12]
		}
		return Checkout{Label: label, identity: identity, head: head}, nil
	}
}

func checkoutLine(dir, name string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", errCheckout
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || isLink(info) || info.Size() > 4096 {
		return "", errCheckout
	}
	file, err := root.Open(name)
	if err != nil {
		return "", errCheckout
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return "", errCheckout
	}
	raw, err := io.ReadAll(io.LimitReader(file, 4097))
	s := strings.TrimRight(string(raw), "\r\n")
	if err != nil || len(raw) > 4096 || !cleanText(s) {
		return "", errCheckout
	}
	return s, nil
}
