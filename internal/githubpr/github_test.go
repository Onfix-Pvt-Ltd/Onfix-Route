package githubpr

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(code int, s string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(s))}
}

const repo = "https://github.com/example/SmartServe.git"
const sha = "1111111111111111111111111111111111111111"

var request = Pull{Head: "feature/tables", Base: "main", Title: "Fix tables", Body: "Fixes SST-32", Draft: true}

func TestReviewedPull(t *testing.T) {
	calls := 0
	client := Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.github.com" || r.URL.Scheme != "https" || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-GitHub-Api-Version") == "" {
			t.Fatal("request host or authorization")
		}
		if calls == 1 {
			if r.Method != "GET" || r.URL.EscapedPath() != "/repos/example/SmartServe/branches/feature%2Ftables" {
				t.Fatal("head verification", r.URL)
			}
			return reply(200, `{"commit":{"sha":"`+sha+`"}}`), nil
		}
		var body Pull
		if calls != 2 || r.Method != "POST" || r.URL.Path != "/repos/example/SmartServe/pulls" || json.NewDecoder(r.Body).Decode(&body) != nil || body != request {
			t.Fatal("unexpected write")
		}
		return reply(201, `{"number":71,"html_url":"https://other.invalid"}`), nil
	})}
	got, err := client.Create(t.Context(), repo, sha, request, "fixture")
	if err != nil || got != "https://github.com/example/SmartServe/pull/71" || calls != 2 {
		t.Fatal(got, err)
	}
}

func TestPullSafeguards(t *testing.T) {
	for _, scenario := range []string{"origin", "credentials", "branch", "mismatch", "redirect", "denied", "unknown", "moved"} {
		t.Run(scenario, func(t *testing.T) {
			calls := 0
			client := Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					switch scenario {
					case "mismatch":
						return reply(200, `{"commit":{"sha":"different"}}`), nil
					case "denied":
						return reply(403, "provider-secret"), nil
					case "redirect":
						res := reply(302, "")
						res.Header.Set("Location", "https://other.invalid")
						return res, nil
					}
					return reply(200, `{"commit":{"sha":"`+sha+`"}}`), nil
				}
				if scenario == "moved" {
					return reply(201, `{"number":2,"head":{"sha":"different"}}`), nil
				}
				return nil, errors.New("provider-secret")
			})}
			p, url, credential, want := request, repo, "fixture", 1
			switch scenario {
			case "origin":
				url = "https://github.com.example.org/owner/repo.git"
				want = 0
			case "credentials":
				credential = "token\n"
				want = 0
			case "branch":
				p.Base = p.Head
				want = 0
			case "unknown", "moved":
				want = 2
			}
			link, err := client.Create(context.Background(), url, sha, p, credential)
			if err == nil || calls != want || strings.Contains(err.Error(), "provider-secret") || (link != "") != (scenario == "moved") {
				t.Fatal(link, err, calls)
			}
		})
	}
}
