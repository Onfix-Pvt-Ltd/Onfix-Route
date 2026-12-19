// Package atlassian provides a read-only client for Jira and Confluence Cloud.
package atlassian

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxResponse = 8 << 20
	resultLimit = 20
)

var (
	siteNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	cloudIDPattern  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

type Account struct {
	Site string `json:"site"`
	Name string `json:"name"`
}

type Item struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Status      string `json:"status"`
	Description string `json:"description"`
}

type Client struct {
	site  string
	email string
	token string
	http  *http.Client

	mu        sync.RWMutex
	connected bool
	cloudID   string
}

func (*Client) String() string   { return "Atlassian Cloud client" }
func (*Client) GoString() string { return "Atlassian Cloud client" }

// New accepts a bare site name, a site hostname, or an HTTPS site origin.
// The client retains credentials in memory for the lifetime of the session.
func New(site, email, token string) (*Client, error) {
	site = strings.ToLower(strings.TrimSpace(site))
	if !strings.ContainsAny(site, ".:/?#@") {
		site += ".atlassian.net"
	}
	if !strings.Contains(site, "://") {
		site = "https://" + site
	}
	u, err := url.Parse(site)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		u.Host != u.Hostname() || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(site, "?#%") {
		return nil, errors.New("enter an HTTPS Atlassian Cloud site such as your-team.atlassian.net")
	}
	name, ok := strings.CutSuffix(u.Hostname(), ".atlassian.net")
	if !ok || !siteNamePattern.MatchString(name) {
		return nil, errors.New("enter an Atlassian Cloud site such as your-team.atlassian.net")
	}

	email, token = strings.TrimSpace(email), strings.TrimSpace(token)
	if len(email) > 320 || strings.Count(email, "@") != 1 ||
		strings.HasPrefix(email, "@") || strings.HasSuffix(email, "@") ||
		strings.ContainsRune(email, ':') || hasWhitespace(email) {
		return nil, errors.New("enter an Atlassian account email address")
	}
	if token == "" || len(token) > 4096 || hasWhitespace(token) {
		return nil, errors.New("enter an Atlassian Cloud API token")
	}
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout: 8 * time.Second,
		}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}
	return &Client{
		site: "https://" + u.Hostname(), email: email, token: token,
		http: &http.Client{
			Transport: transport,
			Timeout:   20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func hasWhitespace(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

type profile struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
	Type        string `json:"type"`
}

// Connect verifies credentials using either Jira or Confluence's current user
// endpoint. If site-level authentication fails, it discovers the Cloud ID and
// retries via Atlassian's API gateway, as required by scoped API tokens.
func (c *Client) Connect(ctx context.Context) (Account, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connected = false
	c.cloudID = ""
	probe := func(cloudID string) (Account, error) {
		var lastErr error
		for _, endpoint := range []struct{ kind, path string }{
			{"jira", "/rest/api/3/myself"},
			{"confluence", "/wiki/rest/api/user/current"},
		} {
			var user profile
			err := c.get(ctx, c.apiURL(endpoint.kind, endpoint.path, cloudID), nil, true, &user)
			if err == nil && user.AccountID != "" && !strings.EqualFold(user.AccountID, "anonymous") && !strings.EqualFold(user.Type, "anonymous") {
				name := plainText(user.DisplayName, 200)
				if name == "" {
					name = "Atlassian account"
				}
				return Account{Site: c.site, Name: name}, nil
			}
			if err == nil {
				err = &apiError{status: http.StatusUnauthorized}
			}
			if !canTryOtherEndpoint(err) {
				return Account{}, err
			}
			lastErr = err
		}
		return Account{}, lastErr
	}

	account, err := probe("")
	if err == nil {
		c.connected = true
		return account, nil
	}
	if !canTryOtherEndpoint(err) {
		return Account{}, err
	}
	var tenant struct {
		CloudID string `json:"cloudId"`
	}
	// Tenant discovery is public and must not receive credentials.
	if err := c.get(ctx, c.site+"/_edge/tenant_info", nil, false, &tenant); err != nil {
		return Account{}, err
	}
	if !cloudIDPattern.MatchString(tenant.CloudID) {
		return Account{}, errors.New("Atlassian Cloud returned an invalid site identifier")
	}
	account, err = probe(tenant.CloudID)
	if err != nil {
		return Account{}, err
	}
	c.connected = true
	c.cloudID = tenant.CloudID
	return account, nil
}

func (c *Client) apiURL(kind, path, cloudID string) string {
	if cloudID == "" {
		return c.site + path
	}
	return "https://api.atlassian.com/ex/" + kind + "/" + cloudID + path
}

func (c *Client) endpoint(kind, path string) (string, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.connected {
		return "", errors.New("connect to Atlassian Cloud first")
	}
	return c.apiURL(kind, path, c.cloudID), nil
}

type apiError struct {
	status int
}

func (e *apiError) Error() string {
	switch e.status {
	case http.StatusBadRequest:
		return "Atlassian Cloud could not process the request"
	case http.StatusUnauthorized:
		return "Atlassian Cloud authentication failed. Check the email and API token"
	case http.StatusForbidden:
		return "Atlassian Cloud denied access. Check your product permissions and token scopes"
	case http.StatusNotFound:
		return "Atlassian resource was not found or is inaccessible"
	case http.StatusTooManyRequests:
		return "Atlassian Cloud rate limit reached. Try again shortly"
	default:
		return fmt.Sprintf("Atlassian Cloud returned HTTP %d", e.status)
	}
}

func canTryOtherEndpoint(err error) bool {
	var apiErr *apiError
	return errors.As(err, &apiErr) &&
		(apiErr.status == http.StatusUnauthorized ||
			apiErr.status == http.StatusForbidden ||
			apiErr.status == http.StatusNotFound ||
			(apiErr.status >= 300 && apiErr.status < 400))
}

func (c *Client) get(ctx context.Context, endpoint string, query url.Values, authenticated bool, dst any) error {
	if len(query) != 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("could not create Atlassian Cloud request")
	}
	req.Header.Set("Accept", "application/json")
	if authenticated {
		req.SetBasicAuth(c.email, c.token)
	}
	response, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not reach Atlassian Cloud")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// The server's error body may include the user's query or credentials.
		return &apiError{status: response.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil {
		return errors.New("could not read Atlassian Cloud response")
	}
	if len(body) > maxResponse {
		return errors.New("Atlassian Cloud response is too large")
	}
	if json.Unmarshal(body, dst) != nil {
		return errors.New("Atlassian Cloud returned an invalid response")
	}
	return nil
}
