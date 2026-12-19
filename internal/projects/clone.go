package projects

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

var (
	githubRepo = regexp.MustCompile("^https://github[.]com/([A-Za-z0-9][A-Za-z0-9-]{0,38})/([A-Za-z0-9_.-]{1,104})$")
	errRepo    = errors.New("enter a GitHub HTTPS repository URL with an owner and repository name")
)

func repository(raw string) (string, string, error) {
	m := githubRepo.FindStringSubmatch(strings.TrimSuffix(raw, "/"))
	if m == nil {
		return "", "", errRepo
	}
	name := strings.TrimSuffix(m[2], ".git")
	if !childName(name) || strings.HasPrefix(name, ".") || len(name) > 100 {
		return "", "", errRepo
	}
	return "https://github.com/" + m[1] + "/" + name + ".git", name, nil
}

type gitInstall struct{ git, helper, searchPath string }

// Run from an empty directory with an allowlisted environment. Never inherit
// credential helpers, URL rewrites, proxy settings, Git config injection,
// HTTP headers, askpass programs, or alternate template directories.
func cloneCommand(ctx context.Context, install gitInstall, home, repo, dest string) *exec.Cmd {
	return isolatedGitCommand(ctx, install, home, "clone", "--template=", "--no-recurse-submodules", "--", repo, dest)
}

func isolatedGitCommand(ctx context.Context, install gitInstall, home string, command ...string) *exec.Cmd {
	args := []string{"-c", "credential.helper=", "-c", "core.hooksPath=" + filepath.Join(home, "disabled-hooks"), "-c", "http.followRedirects=false"}
	if runtime.GOOS == "windows" {
		args = append(args, "-c", "http.sslBackend=schannel")
	}
	if install.helper != "" {
		// Git interprets credential helpers as shell commands. The executable
		// is the fixed installation path; quote it as a single shell word.
		helper := "!exec '" + strings.ReplaceAll(filepath.ToSlash(install.helper), "'", "'\\''") + "'"
		args = append(args, "-c", "credential.https://github.com.helper="+helper)
	}
	args = append(args, command...)
	cmd := exec.CommandContext(ctx, install.git, args...)
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + home,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(home)}
	cmd.Env = append(cmd.Env, "PATH="+install.searchPath)
	if install.helper != "" {
		cmd.Env = append(cmd.Env, "GCM_INTERACTIVE=true", "GCM_GITHUB_AUTHMODES=browser", "GCM_CREDENTIAL_STORE=wincredman", "GCM_PROVIDER=github", "GCM_GUI_PROMPT=true")
	}
	for _, k := range []string{"SystemRoot", "WINDIR", "TMP", "TEMP", "TMPDIR"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (s *Store) Clone(ctx context.Context, parent, raw string) (Project, error) {
	return s.clone(ctx, parent, raw, false)
}

func GitHubSignInAvailable() bool { return signedInstall().helper != "" }

func (s *Store) CloneSignedIn(ctx context.Context, parent, raw string) (Project, error) {
	return s.clone(ctx, parent, raw, true)
}

func (s *Store) clone(ctx context.Context, parent, raw string, signedIn bool) (Project, error) {
	repo, name, e := repository(raw)
	if e != nil {
		return Project{}, e
	}
	var install gitInstall
	if signedIn {
		install = signedInstall()
		if install.helper == "" {
			return Project{}, errors.New("GitHub sign-in requires Git for Windows with its bundled Git Credential Manager in Program Files")
		}
	} else {
		git, e := exec.LookPath("git")
		if e != nil || runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(git), ".exe") {
			return Project{}, errors.New("install Git to clone a GitHub repository")
		}
		install = gitInstall{git: git, searchPath: os.Getenv("PATH")}
	}
	home, e := os.MkdirTemp("", "llmr-git-*")
	if e != nil {
		return Project{}, errors.New("could not prepare a temporary Git directory")
	}
	defer os.Remove(home)
	path, f, id, e := createFolder(parent, name)
	if e != nil {
		return Project{}, e
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if cloneCommand(ctx, install, home, repo, path).Run() != nil {
		// A failed public attempt on a private repository should be retryable
		// with sign-in. Only remove our own empty reservation. Never walk or
		// delete a partial checkout, or a folder that has been replaced.
		if sameFolder(path, f) {
			f.Close()
			if syscall.Rmdir(path) == nil {
				return Project{}, errors.New("Git couldn’t clone this repository. Check the URL and your access, or open a local checkout")
			}
		}
		return Project{}, errors.New("Git couldn’t finish cloning. Inspect the destination folder before retrying")
	}
	if !sameFolder(path, f) {
		return Project{}, errChanged
	}
	return s.register(path, id, repo, f)
}
