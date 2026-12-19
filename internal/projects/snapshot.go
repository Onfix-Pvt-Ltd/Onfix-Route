package projects

import (
	"context"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

// Snapshot holds only editor-readable documents. An unseen path is not
// necessarily absent: coverage can end at a busy directory or an unsafe link.
type Snapshot struct {
	Files   map[string]Document
	unknown map[string]bool
}

func (s *Snapshot) Partial() bool { return len(s.unknown) > 0 }

// Missing is true only if the scan covered the path and found no document.
func (s *Snapshot) Missing(p string) bool {
	if _, ok := s.Files[p]; ok {
		return false
	}
	for p != "." {
		if s.unknown[p] {
			return false
		}
		p = path.Dir(p)
	}
	return !s.unknown[""]
}

const (
	snapshotSize    = 8 << 20
	snapshotEntries = 8192
	snapshotFiles   = 2048
)

type scanner struct {
	*Snapshot
	ctx         context.Context
	left, bytes int
	deadline    time.Time
}

// Snapshot is local, read only and independent of Git. Reuse the editor's
// pinned directory handles and file guards; never run project code or filters.
func (s *Store) Snapshot(ctx context.Context, id string) (*Snapshot, error) {
	root, err := s.editorDir(id, "")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	scan := scanner{
		Snapshot: &Snapshot{Files: make(map[string]Document), unknown: make(map[string]bool)},
		ctx:      ctx, left: snapshotEntries, bytes: snapshotSize, deadline: time.Now().Add(3 * time.Second),
	}
	scan.walk(root, "", 0)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The original handle can stay valid even if a project was replaced.
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	return scan.Snapshot, nil
}

func (s *scanner) walk(root *os.Root, dir string, depth int) {
	if depth > 20 || s.left == 0 || s.ctx.Err() != nil || time.Now().After(s.deadline) {
		s.unknown[dir] = true
		return
	}
	handle, err := root.Open(".")
	if err != nil {
		s.unknown[dir] = true
		return
	}
	rows, err := handle.ReadDir(s.left + 1)
	handle.Close()
	if err != nil && err != io.EOF {
		s.unknown[dir] = true
		return
	}
	if len(rows) > s.left {
		s.unknown[dir] = true
		rows = rows[:s.left]
	}
	s.left -= len(rows)
	// Stable ordering keeps the files covered by the budget predictable.
	slices.SortFunc(rows, func(a, b os.DirEntry) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Name(), b.Name())
	})
	for _, entry := range rows {
		if s.ctx.Err() != nil || time.Now().After(s.deadline) || len(s.Files) >= snapshotFiles {
			s.unknown[dir] = true
			return
		}
		name := entry.Name()
		if !editorName(name) {
			continue
		}
		p := path.Join(dir, name)
		if len(p) > 4096 {
			s.unknown[p] = true
			continue
		}
		if entry.IsDir() {
			child, err := editorChild(root, name)
			if err != nil {
				s.unknown[p] = true
				continue
			}
			s.walk(child, p, depth+1)
			child.Close()
			continue
		}
		fi, err := root.Lstat(name)
		if err != nil || fi.Size() > int64(s.bytes) || !fi.Mode().IsRegular() || !editorVisible(fi) {
			s.unknown[p] = true
			continue
		}
		doc, err := loadDocument(root, p, false)
		if err != nil || len(doc.raw) > s.bytes || !os.SameFile(fi, doc.info) {
			s.unknown[p] = true
			continue
		}
		s.bytes -= len(doc.raw)
		s.Files[p] = doc.Document
	}
}
