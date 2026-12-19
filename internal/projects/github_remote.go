package projects

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
)

// NormalizeGitHubRemote rejects embedded credentials, alternate hosts, URL
// parameters and paths other than a single owner/repository pair.
func NormalizeGitHubRemote(raw string) (string, error) {
	canonical, _, err := repository(raw)
	return canonical, err
}

// GitHubCredential asks only the Git for Windows installation's bundled
// credential manager. Never evaluate helpers or redirects from a project.
// Called only on confirmation of a GitHub API action without an explicit PAT.
func GitHubCredential(ctx context.Context) (string, error) {
	install := signedInstall()
	if install.helper == "" {
		return "", errors.New("Enter a GitHub token for this request or install Git for Windows with Git Credential Manager.")
	}
	home, err := os.MkdirTemp("", "llmr-credential-*")
	if err != nil {
		return "", errors.New("Could not prepare GitHub sign-in.")
	}
	defer os.Remove(home)
	cmd := isolatedGitCommand(ctx, install, home, "credential", "fill")
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\n\n")
	result, err := cmd.Output()
	defer clear(result)
	if err == nil && len(result) <= 16384 {
		for _, line := range bytes.Split(result, []byte{'\n'}) {
			if raw, ok := bytes.CutPrefix(line, []byte("password=")); ok && len(raw) > 0 {
				return string(bytes.TrimSuffix(raw, []byte{'\r'})), nil
			}
		}
	}
	return "", errors.New("GitHub sign-in didn’t finish. Try again or enter a GitHub token with access to this repository.")
}
