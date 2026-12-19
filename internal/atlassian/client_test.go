package atlassian

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func reply(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func testClient(t *testing.T, handler roundTripFunc) *Client {
	t.Helper()
	c, err := New("Team-42.atlassian.net", "user@example.test", "fake-token")
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = handler
	return c
}

func checkAuth(t *testing.T, request *http.Request) {
	t.Helper()
	email, token, ok := request.BasicAuth()
	if !ok || email != "user@example.test" || token != "fake-token" {
		t.Fatal("request did not use the test account's basic authentication")
	}
	if request.Method != http.MethodGet || request.Header.Get("Accept") != "application/json" {
		t.Fatal("expected a read-only JSON request")
	}
}

func TestNewValidatesSite(t *testing.T) {
	for _, accepted := range []string{"team-42", "Team-42.atlassian.net", "https://team-42.atlassian.net/"} {
		c, err := New(accepted, "u@example.test", "fake-token")
		if err != nil || c.site != "https://team-42.atlassian.net" {
			t.Errorf("valid site rejected: %q", accepted)
			continue
		}
		if c.http.Transport.(*http.Transport).Proxy != nil || c.http.CheckRedirect == nil {
			t.Error("expected network proxies and redirects to be disabled")
		}
		if strings.Contains(fmt.Sprintf("%#v %v", c, c), "fake-token") {
			t.Error("client formatting revealed token")
		}
	}
	for _, rejected := range []string{
		"", "http://team.atlassian.net", "https://team.atlassian.net:443",
		"team.atlassian.net.other.test", "https://any@team.atlassian.net",
		"a.b.atlassian.net", "-team.atlassian.net", "team-.atlassian.net",
		"team.atlassian.net.", "team.atlassian.net/wiki", "team.atlassian.net/?",
		"team.atlassian.net/#", "192.168.1.1", "https://api.atlassian.com",
		"https://team.atlassian.net%2f.evil.test",
	} {
		if _, err := New(rejected, "u@example.test", "fake-token"); err == nil {
			t.Errorf("invalid site accepted: %q", rejected)
		}
	}
	if _, err := New("team", "u:test@example.test", "fake-token"); err == nil {
		t.Error("invalid email accepted")
	}
	if _, err := New("team", "u@example.test", "fake\ntoken"); err == nil {
		t.Error("invalid token accepted")
	}
}

func TestJiraClassicToken(t *testing.T) {
	queries := []string{}
	issue := `{"key":"DEV-123","fields":{"summary":"Fix startup","status":{"name":"In Progress"},
		"description":{"type":"doc","content":[
		{"type":"paragraph","content":[{"type":"text","text":"Fix "},{"type":"text","text":"startup"}]},
		{"type":"paragraph","content":[{"type":"text","text":"Test café"}]}]}}}`
	c := testClient(t, func(request *http.Request) (*http.Response, error) {
		checkAuth(t, request)
		if request.URL.Host != "team-42.atlassian.net" || request.URL.Scheme != "https" {
			t.Fatalf("unexpected request destination %s", request.URL)
		}
		switch request.URL.Path {
		case "/rest/api/3/myself":
			return reply(200, `{"accountId":"account-test","displayName":"Example User"}`), nil
		case "/rest/api/3/search/jql":
			queries = append(queries, request.URL.Query().Get("jql"))
			if request.URL.Query().Get("fields") != "summary,status,description" || request.URL.Query().Get("maxResults") != "20" {
				t.Error("wrong search parameters")
			}
			return reply(200, `{"issues":[`+issue+`]}`), nil
		case "/rest/api/3/issue/DEV-123":
			return reply(200, issue), nil
		default:
			t.Errorf("unexpected endpoint %s", request.URL.Path)
			return reply(404, ""), nil
		}
	})
	ctx := context.Background()
	if _, err := c.Search(ctx, "jira", ""); err == nil {
		t.Fatal("search should require Connect")
	}
	account, err := c.Connect(ctx)
	if err != nil || account != (Account{Site: "https://team-42.atlassian.net", Name: "Example User"}) {
		t.Fatalf("connect failed: %+v, %v", account, err)
	}
	items, err := c.Search(ctx, "jira", "")
	if err != nil || len(items) != 1 {
		t.Fatalf("assigned search failed: %+v, %v", items, err)
	}
	expected := Item{"jira", "DEV-123", "Fix startup", "https://team-42.atlassian.net/browse/DEV-123", "In Progress", "Fix startup\nTest café"}
	if items[0] != expected {
		t.Errorf("unexpected issue data: %+v", items[0])
	}
	if _, err := c.Search(ctx, "jira", `a" OR project = X \ test`); err != nil {
		t.Fatal(err)
	}
	wantQueries := []string{
		"assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC",
		`text ~ "a\" OR project = X \\ test" ORDER BY updated DESC`,
	}
	if !reflect.DeepEqual(queries, wantQueries) {
		t.Errorf("JQL escaping incorrect: %q", queries)
	}
	for _, id := range []string{"dev-123", "https://team-42.atlassian.net/browse/DEV-123?source=link"} {
		got, err := c.Read(ctx, "jira", id)
		if err != nil || got != expected {
			t.Errorf("issue lookup failed: %+v, %v", got, err)
		}
	}
	for _, id := range []string{
		"https://other.atlassian.net/browse/DEV-123",
		"https://user@team-42.atlassian.net/browse/DEV-123",
		"https://team-42.atlassian.net:443/browse/DEV-123",
		"DEV-123/other", "DEV-0",
	} {
		if _, err := c.Read(ctx, "jira", id); err == nil {
			t.Errorf("expected invalid issue ID %s to be rejected", id)
		}
	}
}

func TestConfluenceScopedToken(t *testing.T) {
	const cloud = "b838e301-4661-4b15-b201-67a7fb5c00e8"
	const root = "/ex/confluence/" + cloud
	document, _ := json.Marshal(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Operating guide"}]}]}`)
	c := testClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/_edge/tenant_info" {
			checkAuth(t, request)
		}
		switch request.URL.Path {
		case "/rest/api/3/myself", "/wiki/rest/api/user/current":
			return reply(401, "fake-token hidden response"), nil
		case "/_edge/tenant_info":
			if request.Header.Get("Authorization") != "" {
				t.Error("tenant discovery leaked credentials")
			}
			return reply(200, `{"cloudId":"`+cloud+`"}`), nil
		case "/ex/jira/" + cloud + "/rest/api/3/myself":
			return reply(403, ""), nil
		case root + "/wiki/rest/api/user/current":
			if request.URL.Host != "api.atlassian.com" {
				t.Fatal("incorrect API gateway host")
			}
			return reply(200, `{"accountId":"account-test","displayName":"Scoped User","type":"known"}`), nil
		case root + "/wiki/rest/api/search":
			if request.URL.Query().Get("cql") != `type = page AND text ~ "doc\" test" ORDER BY lastmodified DESC` {
				t.Errorf("unexpected CQL: %s", request.URL.Query().Get("cql"))
			}
			return reply(200, `{"results":[{"content":{"id":"123","type":"page","title":"Guide","status":"current"},"url":"https://evil.invalid","excerpt":"<b>@@@hl@@@Read@@@endhl@@@</b> &amp; learn"}]}`), nil
		case root + "/wiki/api/v2/pages/123":
			if request.URL.Query().Get("body-format") != "atlas_doc_format" {
				t.Error("ADF body format was not requested")
			}
			return reply(200, `{"id":"123","title":"Guide","status":"current","_links":{"base":"https://evil.invalid"},"body":{"atlas_doc_format":{"value":`+string(document)+`}}}`), nil
		default:
			t.Errorf("unexpected request: %s", request.URL)
			return reply(404, ""), nil
		}
	})
	ctx := context.Background()
	account, err := c.Connect(ctx)
	if err != nil || account.Name != "Scoped User" {
		t.Fatalf("connect failed: %+v, %v", account, err)
	}
	items, err := c.Search(ctx, "confluence", `doc" test`)
	if err != nil || len(items) != 1 {
		t.Fatalf("Confluence search failed: %+v, %v", items, err)
	}
	expectedURL := "https://team-42.atlassian.net/wiki/pages/viewpage.action?pageId=123"
	if items[0].URL != expectedURL || items[0].Description != "Read & learn" {
		t.Errorf("incorrect normalized search result: %+v", items[0])
	}
	for _, id := range []string{"123", expectedURL, "https://team-42.atlassian.net/wiki/spaces/DEV/pages/123/Guide"} {
		got, err := c.Read(ctx, "confluence", id)
		if err != nil || got.Description != "Operating guide" || got.URL != expectedURL {
			t.Errorf("page lookup failed: %+v, %v", got, err)
		}
	}
}

func TestErrorsAndRedirectsAreRedacted(t *testing.T) {
	var calls int
	c := testClient(t, func(request *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return reply(200, `{"accountId":"test","displayName":"Example"}`), nil
		}
		if calls == 2 {
			response := reply(302, "fake-token private query")
			response.Header.Set("Location", "https://evil.invalid")
			return response, nil
		}
		return reply(429, "fake-token private query"), nil
	})
	ctx := context.Background()
	if _, err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_, err := c.Search(ctx, "jira", "private query")
		if err == nil || strings.Contains(err.Error(), "fake-token") || strings.Contains(err.Error(), "private query") {
			t.Errorf("unsafe error response: %v", err)
		}
	}
	if calls != 3 {
		t.Fatalf("unexpected request count; redirect may have been followed: %d", calls)
	}
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("transport problem fake-token private query")
	})
	_, err := c.Search(ctx, "jira", "private query")
	if err == nil || strings.Contains(err.Error(), "fake-token") || strings.Contains(err.Error(), "private query") {
		t.Errorf("unsafe transport response: %v", err)
	}
}

func TestPlainTextBoundsUnicode(t *testing.T) {
	if got := plainText("  café\n世界\u0000 xx", 8); got != "café 世界" {
		t.Errorf("unexpected normalized text: %q", got)
	}
}
