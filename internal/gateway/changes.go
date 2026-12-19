package gateway

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"llmr.local/internal/projects"
)

// The gateway keeps a short-lived, private comparison for each dashboard
// session and project. No project content is persisted or sent to a model.
type changeKey struct{ owner, project string }
type changeBook struct {
	mu    sync.Mutex
	slots map[changeKey]*changeSlot
}
type changeSlot struct {
	// Only hold the per-project lock across filesystem operations.
	mu     sync.Mutex
	editor *projects.Snapshot
	task   *taskCapture
	// Protected by changeBook.mu, including during logout and eviction.
	touched time.Time
	expiry  *time.Timer
	pinned  bool
	view    *fileComparison
}
type taskCapture struct {
	before, after *projects.Snapshot
	finished      bool
}
type fileComparison struct {
	version, reference string
	files              map[string]filePair
}
type filePair struct{ before, after string }
type fileChange struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Revision string `json:"revision,omitempty"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Reason   string `json:"reason,omitempty"`
}

const changeLifetime = time.Hour

func (b *changeBook) touch(k changeKey, s *changeSlot) {
	if s.expiry != nil {
		s.expiry.Stop()
	}
	s.touched = time.Now()
	s.expiry = time.AfterFunc(changeLifetime, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.slots[k] == s && !s.pinned && time.Since(s.touched) >= changeLifetime {
			delete(b.slots, k)
		}
	})
}

func (b *changeBook) slot(k changeKey, pin bool) *changeSlot {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.slots == nil {
		b.slots = make(map[changeKey]*changeSlot)
	}
	s := b.slots[k]
	if s == nil {
		if len(b.slots) >= 6 {
			var oldest changeKey
			for key, it := range b.slots {
				if !it.pinned && (b.slots[oldest] == nil || it.touched.Before(b.slots[oldest].touched)) {
					oldest = key
				}
			}
			if victim := b.slots[oldest]; victim != nil {
				victim.expiry.Stop()
				delete(b.slots, oldest)
			} else {
				return nil
			}
		}
		s = &changeSlot{}
		b.slots[k] = s
	}
	if pin {
		s.pinned = true
	}
	b.touch(k, s)
	return s
}

func (b *changeBook) revoke(owner, project string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, s := range b.slots {
		if owner != "" && k.owner != owner {
			continue
		}
		if project == "" || project == k.project {
			s.expiry.Stop()
			delete(b.slots, k)
		} else if s.view != nil && s.view.reference == project {
			s.view = nil
		}
	}
}

// Take the baseline after approval, before handing control to the tools.
// Freeze the end state when the worker has exited, including on cancel.
// Failure to collect a comparison must never launch, block or replay a task.
func (g *Gateway) trackTask(ctx context.Context, a *studioReview) func() {
	b := &g.studio.changes
	k := changeKey{a.owner, a.project}
	s := b.slot(k, true)
	if s == nil {
		return func() {}
	}
	s.mu.Lock()
	before, _ := g.projects.folders.Snapshot(ctx, k.project)
	task := &taskCapture{before: before}
	s.task = task
	if s.editor == nil {
		s.editor = before
	}
	s.mu.Unlock()
	b.mu.Lock()
	s.view = nil
	b.mu.Unlock()
	return sync.OnceFunc(func() {
		b.mu.Lock()
		current := b.slots[k] == s
		b.mu.Unlock()
		if !current {
			return
		}
		s.mu.Lock()
		if before != nil && g.sessionActive(k.owner) {
			// The HTTP client might already have gone away during Stop.
			task.after, _ = g.projects.folders.Snapshot(context.Background(), k.project)
		}
		task.finished = true
		s.mu.Unlock()
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.slots[k] == s {
			s.pinned = false
			b.touch(k, s)
		}
	})
}

func compareSnapshots(ctx context.Context, before, after *projects.Snapshot) ([]fileChange, map[string]filePair, error) {
	files := []fileChange{}
	pairs := make(map[string]filePair)
	appendFile := func(path, kind string, a, b projects.Document) {
		f := fileChange{Path: path, Kind: kind, Revision: b.Revision}
		if a.Text == b.Text && kind == "modified" {
			f.Reason = "Only the line endings or UTF-8 byte order mark changed."
		} else if counts, err := compareLines(a.Text, b.Text, false); err != nil {
			f.Reason = "Too many lines to display. Compare this file in an external editor."
		} else {
			f.Added = counts["added"].(int)
			f.Removed = counts["removed"].(int)
			pairs[path] = filePair{a.Text, b.Text}
		}
		files = append(files, f)
	}
	for p, a := range before.Files {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if b, ok := after.Files[p]; ok {
			if a.Revision != b.Revision {
				appendFile(p, "modified", a, b)
			}
		} else if after.Missing(p) {
			appendFile(p, "deleted", a, projects.Document{})
		}
	}
	for p, b := range after.Files {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if before.Missing(p) {
			appendFile(p, "added", projects.Document{}, b)
		}
	}
	slices.SortFunc(files, func(a, b fileChange) int { return strings.Compare(a.Path, b.Path) })
	return files, pairs, nil
}

var errStaleComparison = errors.New("This comparison has expired. Refresh Changes to see the latest saved files.")

func (g *Gateway) changeRequest(w http.ResponseWriter, r *http.Request, owner, op string) {
	b := &g.studio.changes
	folders := g.projects.folders
	if op == "change-diff" {
		var in struct{ ID, Version, Path string }
		if !projectFields(w, r, &in) {
			return
		}
		k := changeKey{owner, in.ID}
		b.mu.Lock()
		s := b.slots[k]
		var pair filePair
		var ref string
		var ok bool
		if s != nil && s.view != nil && s.view.version == in.Version {
			pair, ok = s.view.files[in.Path]
			ref = s.view.reference
		}
		b.mu.Unlock()
		if !ok {
			studioFail(w, errStaleComparison)
			return
		}
		if _, err := folders.Get(in.ID); err != nil {
			studioFail(w, err)
			return
		}
		if ref != "" {
			if _, err := folders.Get(ref); err != nil {
				studioFail(w, err)
				return
			}
		}
		result, err := reviewDiff(pair.before, pair.after)
		if err != nil {
			studioFail(w, err)
			return
		}
		respond(w, result)
		return
	}

	var in struct{ ID, Scope, Reference string }
	if !projectFields(w, r, &in) {
		return
	}
	if (in.Scope != "" && in.Scope != "editor" && in.Scope != "task" && in.Scope != "folder") || (in.Scope == "folder") != (in.Reference != "") || in.Reference == in.ID {
		problem(w, 400, "change_input", "Choose a comparison and a different original folder when comparing projects.")
		return
	}
	if _, err := folders.Get(in.ID); err != nil {
		studioFail(w, err)
		return
	}
	k := changeKey{owner, in.ID}
	s := b.slot(k, false)
	if s == nil {
		studioFail(w, errActive)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := r.Context()
	if ctx.Err() != nil {
		return
	}
	scope := in.Scope
	if scope == "" {
		scope = "editor"
		if s.task != nil {
			scope = "task"
		}
	}
	var before, after *projects.Snapshot
	var err error
	switch scope {
	case "task":
		if s.task != nil {
			before, after = s.task.before, s.task.after
			if !s.task.finished {
				after, err = folders.Snapshot(ctx, k.project)
			}
		}
	case "editor":
		after, err = folders.Snapshot(ctx, k.project)
		if s.editor == nil {
			s.editor = after
		}
		before = s.editor
	case "folder":
		before, err = folders.Snapshot(ctx, in.Reference)
		if err == nil {
			after, err = folders.Snapshot(ctx, k.project)
		}
	}
	if err != nil {
		studioFail(w, err)
		return
	}
	if before == nil || after == nil {
		problem(w, 409, "comparison_missing", "No saved comparison is available for this task. Choose another comparison or start a new task.")
		return
	}
	files, pairs, err := compareSnapshots(ctx, before, after)
	if err != nil {
		return
	}
	v := &fileComparison{version: token("diff_"), reference: in.Reference, files: pairs}
	b.mu.Lock()
	current := b.slots[k] == s
	if current {
		s.view = v
	}
	b.mu.Unlock()
	if !current || !g.sessionActive(owner) {
		studioFail(w, errStaleComparison)
		return
	}
	if in.Reference != "" {
		if _, err = folders.Get(in.Reference); err != nil {
			b.revoke("", in.Reference)
			studioFail(w, err)
			return
		}
	}
	respond(w, object{"files": files, "version": v.version, "scope": scope, "partial": before.Partial() || after.Partial(), "has_task": s.task != nil, "running": s.task != nil && !s.task.finished})
}
