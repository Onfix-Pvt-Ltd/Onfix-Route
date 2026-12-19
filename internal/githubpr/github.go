// Package githubpr publishes a reviewed pull request on GitHub.com. It never
// reads a repository's config or runs Git or project commands.
package githubpr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Pull struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Draft bool   `json:"draft"`
}

var originRE = regexp.MustCompile(`^https://github\.com/([a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,99})\.git$`)
var shaRE = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func validText(s string, multiline bool) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t'))
	})
}

func ValidBranch(s string) bool {
	if s == "" || len(s) > 180 || strings.HasPrefix(s, "-") || s == "HEAD" || s == "@" || !validText(s, false) || strings.ContainsAny(s, " ~^:?*[\\") || strings.Contains(s, "..") || strings.Contains(s, "@{") || strings.HasSuffix(s, ".") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func (p Pull) Validate(origin, sha string) error {
	if !originRE.MatchString(origin) || !shaRE.MatchString(sha) {
		return errors.New("Push a commit to a GitHub HTTPS origin first.")
	}
	if !ValidBranch(p.Head) || !ValidBranch(p.Base) || p.Base == p.Head {
		return errors.New("Choose a valid base branch different from the current branch.")
	}
	if !validText(p.Title, false) || strings.TrimSpace(p.Title) == "" || utf8.RuneCountInString(p.Title) > 200 || !validText(p.Body, true) || utf8.RuneCountInString(p.Body) > 6000 {
		return errors.New("Use a title of up to 200 characters and a description of up to 6,000 characters.")
	}
	return nil
}

type Client struct {
	// Test seam for an offline RoundTripper. The destination is never configurable.
	Transport http.RoundTripper
}

var uncertain = errors.New("GitHub didn’t confirm the result. Check the repository’s pull requests before trying again.")

// Create checks the published head before making exactly one write. An
// interrupted POST is ambiguous, so the client never retries it automatically.
func (c Client) Create(ctx context.Context, origin, sha string, p Pull, credential string) (string, error) {
	if err := p.Validate(origin, sha); err != nil {
		return "", err
	}
	if len(credential) == 0 || len(credential) > 1024 || strings.IndexFunc(credential, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return "", errors.New("Use a valid GitHub token or sign in with Git Credential Manager.")
	}
	repo := originRE.FindStringSubmatch(origin)[1]
	tr := c.Transport
	if tr == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		transport.DisableKeepAlives = true
		tr = transport
	}
	httpClient := http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(method, path string, body io.Reader, out any) error {
		req, err := http.NewRequestWithContext(ctx, method, "https://api.github.com/repos/"+repo+path, body)
		if err != nil {
			return errors.New("Check the GitHub repository and branch name.")
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("User-Agent", "LLMR-Projects")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := httpClient.Do(req)
		write := method == http.MethodPost
		if err != nil {
			if write {
				return uncertain
			}
			return errors.New("Couldn’t check the branch on GitHub. Check your connection and try again.")
		}
		defer res.Body.Close()
		switch res.StatusCode {
		case http.StatusUnauthorized:
			return errors.New("GitHub declined this sign-in. Sign in again or use a current GitHub token.")
		case http.StatusForbidden, http.StatusTooManyRequests:
			return errors.New("Check your GitHub rate limit and repository permissions. The token needs Contents read and Pull requests write.")
		case http.StatusNotFound:
			return errors.New("GitHub couldn’t find the repository or published branch. Check your access and push the branch first.")
		case http.StatusUnprocessableEntity:
			return errors.New("Check that the base branch exists, there are new commits and this pull request isn’t already open.")
		}
		if write && res.StatusCode != http.StatusCreated || !write && res.StatusCode != http.StatusOK {
			if write && (res.StatusCode >= 500 || res.StatusCode < 300) {
				return uncertain
			}
			return fmt.Errorf("GitHub returned HTTP %d. Check the repository and your access.", res.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if err != nil || json.Unmarshal(data, out) != nil {
			if write {
				return uncertain
			}
			return errors.New("GitHub returned an unreadable branch response.")
		}
		return nil
	}
	var branch struct{ Commit struct{ SHA string } }
	if err := call(http.MethodGet, "/branches/"+url.PathEscape(p.Head), nil, &branch); err != nil {
		return "", err
	}
	if branch.Commit.SHA != sha {
		return "", errors.New("The GitHub branch differs from your local commit. Reconcile or push your branch before creating a pull request.")
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return "", errors.New("Check your pull request details.")
	}
	var result struct {
		Number int
		Head   struct{ SHA string }
	}
	if err := call(http.MethodPost, "/pulls", bytes.NewReader(payload), &result); err != nil {
		return "", err
	}
	if result.Number <= 0 {
		return "", uncertain
	}
	link := "https://github.com/" + repo + "/pull/" + strconv.Itoa(result.Number)
	if result.Head.SHA != "" && result.Head.SHA != sha {
		return link, errors.New("Pull request created, but the remote branch moved. Check the commits on GitHub.")
	}
	return link, nil
}
