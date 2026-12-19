package projects

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type GitFile struct {
	Path    string `json:"path"`
	Staged  bool   `json:"staged"`
	Kind    string `json:"kind"`
	Blocked string `json:"blocked,omitempty"`
}
type GitCommit struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
}
type GitStatus struct {
	Initialized bool        `json:"initialized"`
	Branch      string      `json:"branch"`
	Head        string      `json:"head"`
	Upstream    string      `json:"upstream"`
	Origin      string      `json:"origin"`
	HasOrigin   bool        `json:"has_origin"`
	Branches    []string    `json:"branches"`
	Files       []GitFile   `json:"files"`
	Recent      []GitCommit `json:"recent"`
	Ahead       int         `json:"ahead"`
	Behind      int         `json:"behind"`
	Author      string      `json:"author"`
	Email       string      `json:"email"`
	Partial     bool        `json:"partial"`
	Version     string      `json:"version"`
}
type GitOperation struct {
	Action  string `json:"action"`
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Message string `json:"message"`
	Author  string `json:"author"`
	Email   string `json:"email"`
	Origin  string `json:"origin"`
	Version string `json:"version"`
}

var gitWrites sync.Mutex

func (s *Store) GitStatus(ctx context.Context, id string) (GitStatus, error) {
	g, e := openGit(ctx, s, id)
	if e != nil {
		return GitStatus{}, e
	}
	defer g.close()
	st, _, e := g.status(ctx)
	return st, e
}

type gitSides struct{ old, new string }
type gitKey struct {
	path   string
	staged bool
}

const worktreeSide = "worktree"

func (g *gitWorkspace) workingFile(p string) (diskDocument, error) {
	root, e := g.store.fileParent(g.r.ID, p)
	if e != nil {
		return diskDocument{}, e
	}
	defer root.Close()
	return loadDocument(root, p, false)
}

func (g *gitWorkspace) side(ctx context.Context, p, oid string) (string, error) {
	if oid == "" || strings.Trim(oid, "0") == "" {
		return "", nil
	}
	if oid == worktreeSide {
		d, e := g.workingFile(p)
		return d.raw, e
	}
	if !validOID(oid) {
		return "", errGitLayout
	}
	raw, e := g.run(ctx, true, false, MaxDocumentBytes, "cat-file", "blob", oid)
	if e != nil || !validText(raw) {
		return "", errDocument
	}
	return raw, nil
}
func validOID(v string) bool {
	if len(v) != 40 && len(v) != 64 {
		return false
	}
	return strings.Trim(v, "0123456789abcdef") == ""
}
func gitKind(c byte) string {
	switch c {
	case 'A', '?':
		return "added"
	case 'M', 'T':
		return "modified"
	case 'D':
		return "deleted"
	default:
		return "conflict"
	}
}

func (g *gitWorkspace) status(ctx context.Context) (GitStatus, map[gitKey]gitSides, error) {
	st := GitStatus{Initialized: g.initialized, Files: []GitFile{}, Branches: []string{}, Recent: []GitCommit{}, Author: g.configAuthor(ctx, "user.name"), Email: g.configAuthor(ctx, "user.email")}
	sides := map[gitKey]gitSides{}
	h := sha256.New()
	fmt.Fprintln(h, g.r.identity, g.configBytes)
	if g.initialized {
		raw, e := g.run(ctx, true, false, 4<<20, "diff", "--cached", "--raw", "--no-renames", "--ignore-submodules=none", "--no-ext-diff", "-z", "--")
		if e != nil {
			return st, nil, e
		}
		// Porcelain status suppresses staged gitlinks with --ignore-submodules=all.
		// Refuse these commits without entering a nested repository.
		records := strings.Split(raw, "\x00")
		for i := 0; i+1 < len(records); i += 2 {
			m := strings.Fields(records[i])
			if len(m) < 2 || m[0] == ":160000" || m[1] == "160000" {
				st.Partial = true
			}
		}
		raw, e = g.run(ctx, true, false, 4<<20, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all", "--no-renames", "--ignore-submodules=all")
		if e != nil {
			return st, nil, e
		}
		fmt.Fprint(h, raw)
		blobCache, e := g.checkStatusBlobs(ctx, raw)
		if e != nil {
			return st, nil, e
		}
		add := func(p string, staged bool, kind, old, new, mode string, safe bool) {
			if len(st.Files) >= 200 {
				st.Partial = true
				return
			}
			row := GitFile{Path: p, Staged: staged, Kind: kind}
			if !editorPath(p, false) || !safe || kind == "conflict" {
				row.Blocked = "Review this path directly in Git"
			} else {
				for _, ref := range []string{old, new} {
					if allowed, ok := blobCache[ref]; ref != worktreeSide && ok {
						if !allowed {
							row.Blocked = "Requires direct Git review"
						}
						continue
					}
					var raw string
					var e error
					if ref == worktreeSide && p == g.capturePath {
						var d diskDocument
						d, e = g.workingFile(p)
						if e == nil {
							raw = d.raw
							g.captured = d
							g.fileMode = mode
						}
					} else {
						raw, e = g.side(ctx, p, ref)
					}
					if e != nil {
						row.Blocked = "Requires direct Git review"
					}
					if ref == worktreeSide {
						fmt.Fprintf(h, "%x", sha256.Sum256([]byte(raw)))
					} else {
						blobCache[ref] = e == nil
					}
				}
			}
			st.Files = append(st.Files, row)
			sides[gitKey{p, staged}] = gitSides{old, new}
		}
		for _, rec := range strings.Split(raw, "\x00") {
			if rec == "" {
				continue
			}
			if strings.HasPrefix(rec, "# ") {
				key, val, _ := strings.Cut(rec[2:], " ")
				switch key {
				case "branch.head":
					if val != "(detached)" {
						st.Branch = val
					}
				case "branch.oid":
					if validOID(val) {
						st.Head = val
					}
				case "branch.upstream":
					st.Upstream = val
				case "branch.ab":
					a, b, _ := strings.Cut(val, " ")
					st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(a, "+"))
					st.Behind, _ = strconv.Atoi(strings.TrimPrefix(b, "-"))
				}
				continue
			}
			if strings.HasPrefix(rec, "? ") {
				add(rec[2:], false, "added", "", worktreeSide, "", true)
				continue
			}
			if strings.HasPrefix(rec, "u ") {
				f := strings.SplitN(rec, " ", 11)
				if len(f) != 11 {
					return st, nil, errGitLayout
				}
				add(f[10], true, "conflict", "", "", "", false)
				continue
			}
			f := strings.SplitN(rec, " ", 9)
			if len(f) != 9 || f[0] != "1" || len(f[1]) != 2 {
				return st, nil, errGitLayout
			}
			okMode := func(m string) bool { return m == "000000" || m == "100644" || m == "100755" }
			if x := f[1][0]; x != '.' {
				add(f[8], true, gitKind(x), f[6], f[7], "", okMode(f[3]) && okMode(f[4]))
			}
			if y := f[1][1]; y != '.' {
				after := worktreeSide
				if y == 'D' {
					after = ""
				}
				add(f[8], false, gitKind(y), f[7], after, f[5], okMode(f[4]) && okMode(f[5]))
			}
		}
		raw, e = g.run(ctx, true, false, 1<<20, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads", "refs/remotes")
		if e != nil {
			return st, nil, e
		}
		fmt.Fprint(h, raw)
		for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
			_, ref, _ := strings.Cut(line, " ")
			if br, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
				st.Branches = append(st.Branches, br)
			}
		}
		if st.Head != "" {
			log, e := g.run(ctx, true, false, 128<<10, "log", "--no-show-signature", "-12", "--format=%H%x00%s%x00", st.Head, "--")
			if e != nil {
				return st, nil, e
			}
			fields := strings.Split(log, "\x00")
			for i := 0; i+1 < len(fields); i += 2 {
				st.Recent = append(st.Recent, GitCommit{strings.TrimSpace(fields[i]), fields[i+1]})
			}
		}
		origin, present := g.config["remote.origin.url"]
		st.HasOrigin = present
		st.Origin, _, _ = repository(origin)
		index, e := g.rawIndex()
		if e != nil {
			return st, nil, e
		}
		fmt.Fprint(h, index)
	}
	b, _ := json.Marshal(st)
	h.Write(b)
	st.Version = fmt.Sprintf("%x", h.Sum(nil))
	return st, sides, nil
}

func (s *Store) GitDiff(ctx context.Context, id, p string, staged bool, version ...string) (string, string, error) {
	g, e := openGit(ctx, s, id)
	if e != nil {
		return "", "", e
	}
	defer g.close()
	g.capturePath = p
	st, sides, e := g.status(ctx)
	if e != nil {
		return "", "", e
	}
	if len(version) > 0 && version[0] != st.Version {
		return "", "", ErrRevision
	}
	for _, f := range st.Files {
		if f.Path == p && f.Staged == staged && f.Blocked == "" {
			v := sides[gitKey{p, staged}]
			before, e := g.side(ctx, p, v.old)
			if e != nil {
				return "", "", e
			}
			if v.new == worktreeSide {
				return documentFromBytes(p, before).Text, g.captured.Text, nil
			}
			after, e := g.side(ctx, p, v.new)
			return documentFromBytes(p, before).Text, documentFromBytes(p, after).Text, e
		}
	}
	return "", "", errors.New("select an eligible changed file")
}

func validBranch(v string) bool {
	if !refName.MatchString(v) || strings.HasPrefix(v, "-") || strings.HasSuffix(v, ".") || strings.Contains(v, "..") || strings.EqualFold(v, "HEAD") {
		return false
	}
	for _, part := range strings.Split(v, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}
func (s *Store) GitApply(ctx context.Context, id string, op GitOperation) error {
	gitWrites.Lock()
	defer gitWrites.Unlock()
	// The gateway reserves the target project during publication. A slow
	// credential prompt must not block editor saves in unrelated projects.
	if op.Action != "push" {
		editorWrites.Lock()
		defer editorWrites.Unlock()
	}
	g, e := openGit(ctx, s, id)
	if e != nil {
		return e
	}
	defer g.close()
	if op.Action == "stage" {
		g.capturePath = op.Path
	}
	st, _, e := g.status(ctx)
	if e != nil {
		return e
	}
	if op.Version == "" || op.Version != st.Version {
		return ErrRevision
	}
	if !st.Initialized && op.Action != "init" {
		return errors.New("initialize this repository first")
	}
	if st.Partial {
		return errors.New("review the full change set directly in Git")
	}
	var args []string
	switch op.Action {
	case "init":
		if st.Initialized {
			return errors.New("repository is already initialized")
		}
		br := op.Branch
		if br == "" {
			br = "main"
		}
		if !validBranch(br) {
			return errors.New("choose a valid initial branch name")
		}
		args = []string{"init", "--initial-branch=" + br, "--template="}
	case "stage", "unstage":
		staged := op.Action == "unstage"
		ok := false
		for _, f := range st.Files {
			if f.Path == op.Path && staged == f.Staged && f.Blocked == "" {
				ok = true
			}
		}
		if !ok {
			return errEditorPath
		}
		if !staged {
			// Stage exactly the bytes examined during version verification. A file
			// replaced with a directory must never expand into a recursive add.
			if g.captured.info == nil {
				args = []string{"update-index", "--force-remove", "--", op.Path}
			} else {
				oid, e := g.runInput(ctx, true, false, 100, g.captured.raw, "hash-object", "-w", "--stdin", "--path="+op.Path)
				if e != nil {
					return e
				}
				oid = strings.TrimSpace(oid)
				if !validOID(oid) {
					return errGitCommand
				}
				mode := g.fileMode
				if mode == "" {
					mode = "100644"
					if g.captured.info.Mode().Perm()&0111 != 0 {
						mode = "100755"
					}
				}
				args = []string{"update-index", "--add", "--cacheinfo", mode, oid, op.Path}
			}
		} else if st.Head == "" {
			args = []string{"rm", "--cached", "-f", "--", op.Path}
		} else {
			args = []string{"restore", "--staged", "--", op.Path}
		}
	case "branch", "switch":
		if !validBranch(op.Branch) || st.Head == "" {
			return errors.New("branch changes require a valid branch and an initial commit")
		}
		if op.Action == "switch" && len(st.Files) > 0 {
			return errors.New("commit or set aside existing changes before switching to a different branch")
		}
		if op.Action == "switch" && !slices.Contains(st.Branches, op.Branch) {
			return errors.New("choose an existing local branch")
		}
		args = []string{"switch", "--no-overwrite-ignore", "--no-guess"}
		if op.Action == "branch" {
			args = append(args, "-c")
		}
		args = append(args, op.Branch)
	case "commit":
		staged := false
		for _, f := range st.Files {
			if f.Staged {
				if f.Blocked != "" {
					return errors.New("review the staged files directly in Git")
				}
				staged = true
			}
		}
		if !validBranch(st.Branch) || !staged || strings.TrimSpace(op.Message) == "" || len(op.Message) > 8192 || !validText(op.Message) {
			return errors.New("a named branch, staged files, and a commit message are required")
		}
		name, email := op.Author, op.Email
		if name == "" {
			name = st.Author
		}
		if email == "" {
			email = st.Email
		}
		if strings.TrimSpace(name) == "" || !strings.Contains(email, "@") || !cleanText(name+email) || strings.ContainsAny(name+email, "<>") || len(name) > 200 || len(email) > 254 {
			return errors.New("enter a Git author name and email")
		}
		_, e = g.runInput(ctx, true, false, 1<<20, op.Message, "-c", "user.name="+name, "-c", "user.email="+email, "commit", "--no-gpg-sign", "--file=-")
		return e
	case "origin":
		url, _, e := repository(op.Origin)
		if e != nil {
			return e
		}
		if st.HasOrigin {
			return errors.New("origin already exists")
		}
		args = []string{"remote", "add", "origin", url}
	case "push":
		if g.install.helper == "" || !validBranch(st.Branch) || st.Head == "" || st.Origin == "" {
			return errors.New("push requires Git Credential Manager, a GitHub HTTPS origin, and a committed branch")
		}
		args = append([]string{"-c", "url." + st.Origin + ".insteadOf=" + g.config["remote.origin.url"]}, gitPushArgs(st.Branch, st.Head)...)
	default:
		return errors.New("unknown Git action")
	}
	_, e = g.run(ctx, true, op.Action == "push", 1<<20, args...)
	if e == nil && op.Action == "push" {
		_, e = g.run(ctx, true, false, 4096, gitTrackArgs(st.Branch)...)
		if e != nil {
			return errors.New("GitHub accepted the push. Set the upstream in Git before your next push")
		}
	}
	return e
}

func gitPushArgs(branch, reviewed string) []string {
	// Another editor may advance the local branch during sign-in. Publish
	// only the immutable commit in the user's review, without a force flag.
	return []string{"push", "--porcelain", "--recurse-submodules=no", "--no-verify", "origin", reviewed + ":refs/heads/" + branch}
}

func gitTrackArgs(branch string) []string {
	return []string{"branch", "--set-upstream-to=refs/remotes/origin/" + branch, "--", branch}
}
