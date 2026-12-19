package projects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var errGitLayout = errors.New("this repository uses a Git layout or configuration that LLMR cannot safely manage")
var errGitCommand = errors.New("Git could not complete the operation. Refresh source control and check the repository")

type gitWorkspace struct {
	store       *Store
	r           record
	root        *os.File
	home        string
	install     gitInstall
	initialized bool
	config      map[string]string
	configBytes string
	capturePath string
	captured    diskDocument
	fileMode    string
}

func (g *gitWorkspace) close() { g.root.Close(); os.Remove(g.home) }

func openGit(ctx context.Context, s *Store, id string) (*gitWorkspace, error) {
	r, e := s.lookup(id)
	if e != nil {
		return nil, e
	}
	f, e := r.open()
	if e != nil {
		return nil, e
	}
	home, e := os.MkdirTemp("", "llmr-source-*")
	if e != nil {
		f.Close()
		return nil, e
	}
	g := &gitWorkspace{store: s, r: r, root: f, home: home, install: signedInstall(), config: map[string]string{}}
	fail := func(e error) (*gitWorkspace, error) { g.close(); return nil, e }
	if g.install.git == "" {
		git, e := exec.LookPath("git")
		if e != nil || !filepath.IsAbs(git) || runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(git), ".exe") {
			return fail(errors.New("install Git to use source control"))
		}
		g.install = gitInstall{git: git, searchPath: filepath.Dir(git)}
	}
	gd := filepath.Join(r.Path, ".git")
	info, e := os.Lstat(gd)
	if os.IsNotExist(e) {
		return g, nil
	}
	if e != nil || !info.IsDir() || isLink(info) {
		return fail(errGitLayout)
	}
	count := 0
	e = filepath.WalkDir(gd, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		count++
		if count > 200000 {
			return errGitLayout
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		fi, e := d.Info()
		if e != nil || isLink(fi) || (!fi.IsDir() && !fi.Mode().IsRegular()) {
			return errGitLayout
		}
		// Git appends directly to reflogs. A linked log could otherwise
		// cause a reviewed operation to append to an unrelated file.
		if fi.Mode().IsRegular() && strings.HasPrefix(p, filepath.Join(gd, "logs")+string(os.PathSeparator)) {
			f, e := os.Open(p)
			if e != nil {
				return errGitLayout
			}
			ok := singleLink(f, fi)
			f.Close()
			if !ok {
				return errGitLayout
			}
		}
		return nil
	})
	if e != nil {
		return fail(errGitLayout)
	}
	// These files allow redirection outside the registered checkout or imply
	// an in-progress operation that could silently alter a reviewed commit.
	for _, p := range []string{"commondir", "gitdir", "objects/info/alternates", "objects/info/http-alternates", "config.worktree", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer", "BISECT_START", "info/sparse-checkout", "modules", "remotes", "branches", "refs/replace"} {
		fi, e := os.Lstat(filepath.Join(gd, p))
		if os.IsNotExist(e) {
			continue
		}
		if p == "branches" && e == nil && fi.IsDir() && !isLink(fi) {
			x, e := os.ReadDir(filepath.Join(gd, p))
			if e == nil && len(x) == 0 {
				continue
			}
		}
		return fail(errGitLayout)
	}
	data, e := g.run(ctx, false, false, 128<<10, "config", "--null", "--no-includes", "--file", filepath.Join(gd, "config"), "--list")
	if e != nil {
		return fail(errGitLayout)
	}
	for _, item := range strings.Split(strings.TrimSuffix(data, "\x00"), "\x00") {
		k, v, ok := strings.Cut(item, "\n")
		if !ok || !safeConfig(k, v) {
			return fail(errGitLayout)
		}
		if _, dup := g.config[k]; dup {
			return fail(errGitLayout)
		}
		g.config[k] = v
	}
	g.configBytes = data
	g.initialized = true
	return g, nil
}

func safeConfig(k, v string) bool {
	if !cleanText(v) {
		return false
	}
	switch k {
	case "core.repositoryformatversion":
		return v == "0"
	case "core.bare":
		return v == "false"
	case "core.filemode", "core.logallrefupdates", "core.ignorecase", "core.precomposeunicode", "core.symlinks", "core.autocrlf", "core.eol", "core.safecrlf", "core.protectntfs", "core.protecthfs", "user.name", "user.email", "remote.origin.url":
		return true
	case "remote.origin.fetch":
		return v == "+refs/heads/*:refs/remotes/origin/*"
	}
	if strings.HasPrefix(k, "branch.") {
		attr := k[strings.LastIndex(k, ".")+1:]
		return (attr == "remote" || attr == "merge" || attr == "vscode-merge-base" || attr == "description")
	}
	return false
}

type gitOutput struct {
	buf   bytes.Buffer
	limit int
}

func (b *gitOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		return 0, errors.New("Git output exceeds limit")
	}
	return b.buf.Write(p)
}
func (g *gitWorkspace) run(ctx context.Context, repo, push bool, limit int, args ...string) (string, error) {
	return g.runInput(ctx, repo, push, limit, "", args...)
}
func (g *gitWorkspace) runInput(ctx context.Context, repo, push bool, limit int, input string, args ...string) (string, error) {
	if !sameFolder(g.r.Path, g.root) {
		return "", errChanged
	}
	timeout := 30 * time.Second
	if push {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Reuse the clone environment, credential isolation, and fixed GCM executable.
	cmd := isolatedGitCommand(ctx, g.install, g.home)
	cmd.Args = append(cmd.Args, "--no-pager", "--literal-pathspecs", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.protectNTFS=true", "-c", "core.protectHFS=true", "-c", "core.symlinks=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "submodule.recurse=false", "-c", "push.followTags=false")
	if repo {
		cmd.Args = append(cmd.Args, "--git-dir="+filepath.Join(g.r.Path, ".git"), "--work-tree="+g.r.Path)
		cmd.Dir = g.r.Path
	}
	cmd.Args = append(cmd.Args, args...)
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	var out gitOutput
	out.limit = limit
	cmd.Stdout = &out
	cmd.Stdin = strings.NewReader(input)
	if !push {
		cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=")
	}
	var diagnostics gitOutput
	if push {
		diagnostics.limit = 64 << 10
		cmd.Stderr = &diagnostics
	}
	if e := cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if push {
			return "", gitPushError(out.buf.String() + " " + diagnostics.buf.String())
		}
		return "", errGitCommand
	}
	return out.buf.String(), nil
}

func (g *gitWorkspace) configAuthor(ctx context.Context, key string) string {
	if v := g.config[key]; v != "" {
		return v
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return ""
	}
	for _, file := range []string{filepath.Join(home, ".gitconfig"), filepath.Join(home, ".config", "git", "config")} {
		fi, e := os.Lstat(file)
		if e != nil || !fi.Mode().IsRegular() || isLink(fi) || fi.Size() > 1<<20 {
			continue
		}
		v, e := g.run(ctx, false, false, 512, "config", "--no-includes", "--file", file, "--get", key)
		v = strings.TrimSpace(v)
		if e == nil && cleanText(v) {
			return v
		}
	}
	return ""
}

func (g *gitWorkspace) rawIndex() (string, error) {
	f, e := os.Open(filepath.Join(g.r.Path, ".git", "index"))
	if os.IsNotExist(e) {
		return "", nil
	}
	if e != nil {
		return "", errGitLayout
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, 64<<20+1))
	if e != nil || n > 64<<20 {
		return "", errGitLayout
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func gitPushError(raw string) error {
	msg := strings.ToLower(raw)
	switch {
	case strings.Contains(msg, "non-fast-forward"), strings.Contains(msg, "fetch first"):
		return errors.New("GitHub has newer commits on this branch. Integrate them in Git before pushing")
	case strings.Contains(msg, "authentication failed"), strings.Contains(msg, "could not read username"), strings.Contains(msg, "repository not found"), strings.Contains(msg, "permission"), strings.Contains(msg, "403"):
		return errors.New("GitHub did not grant write access. Check the origin and sign in with an account that can push")
	case strings.Contains(msg, "could not resolve"), strings.Contains(msg, "failed to connect"), strings.Contains(msg, "timed out"), strings.Contains(msg, "certificate"):
		return errors.New("Git could not connect securely to GitHub. Check the network connection and retry")
	case strings.Contains(msg, "protected branch"), strings.Contains(msg, "repository rule"), strings.Contains(msg, "pre-receive hook declined"):
		return errors.New("GitHub branch rules rejected the push. Review the repository rules and try a feature branch")
	default:
		return errors.New("Git could not push this branch to GitHub. Check repository access, connectivity, and branch rules")
	}
}
