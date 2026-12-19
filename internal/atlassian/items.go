package atlassian

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxQuery       = 500
	maxTitle       = 500
	maxDescription = 16000
)

var (
	jiraKeyPattern   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}-[1-9][0-9]{0,18}$`)
	pageIDPattern    = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	pageURLPattern   = regexp.MustCompile(`^/wiki/spaces/[^/]+/pages/([0-9]+)(?:/.*)?$`)
	excerptTag       = regexp.MustCompile(`<[^>]*>`)
	quotedCharacters = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
)

// Search retrieves the first twenty accessible results. An empty Jira query
// lists the user's assigned issues that are not done; an empty Confluence
// query lists recently modified published pages.
func (c *Client) Search(ctx context.Context, kind, query string) ([]Item, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) > maxQuery || strings.ContainsFunc(query, unicode.IsControl) {
		return nil, errors.New("search text must be at most 500 characters with no control characters")
	}
	switch kind {
	case "jira":
		return c.searchJira(ctx, query)
	case "confluence":
		return c.searchConfluence(ctx, query)
	default:
		return nil, errors.New("select Jira or Confluence")
	}
}

// Read retrieves a single Jira issue or Confluence page by ID or a same-site
// product link that contains the ID.
func (c *Client) Read(ctx context.Context, kind, id string) (Item, error) {
	switch kind {
	case "jira":
		id, err := c.jiraID(id)
		if err != nil {
			return Item{}, err
		}
		return c.readJira(ctx, id)
	case "confluence":
		id, err := c.pageID(id)
		if err != nil {
			return Item{}, err
		}
		return c.readConfluence(ctx, id)
	default:
		return Item{}, errors.New("select Jira or Confluence")
	}
}

func (c *Client) siteLink(input string) (*url.URL, error) {
	u, err := url.Parse(input)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() ||
		!strings.EqualFold("https://"+u.Host, c.site) {
		return nil, errors.New("use an HTTPS link from the connected Atlassian Cloud site")
	}
	return u, nil
}

func (c *Client) jiraID(input string) (string, error) {
	input = strings.TrimSpace(input)
	if jiraKeyPattern.MatchString(strings.ToUpper(input)) {
		return strings.ToUpper(input), nil
	}
	if strings.Contains(input, "://") {
		u, err := c.siteLink(input)
		if err != nil {
			return "", err
		}
		if key, ok := strings.CutPrefix(u.Path, "/browse/"); ok {
			key = strings.ToUpper(strings.TrimSuffix(key, "/"))
			if jiraKeyPattern.MatchString(key) {
				return key, nil
			}
		}
	}
	return "", errors.New("enter a Jira issue key such as PROJ-123 or its browse link")
}

func validPageID(id string) bool {
	if !pageIDPattern.MatchString(id) {
		return false
	}
	_, err := strconv.ParseUint(id, 10, 64)
	return err == nil
}

func (c *Client) pageID(input string) (string, error) {
	input = strings.TrimSpace(input)
	if validPageID(input) {
		return input, nil
	}
	if strings.Contains(input, "://") {
		u, err := c.siteLink(input)
		if err != nil {
			return "", err
		}
		if u.Path == "/wiki/pages/viewpage.action" && validPageID(u.Query().Get("pageId")) {
			return u.Query().Get("pageId"), nil
		}
		if match := pageURLPattern.FindStringSubmatch(u.Path); match != nil && validPageID(match[1]) {
			return match[1], nil
		}
	}
	return "", errors.New("enter a Confluence numeric page ID or a page link containing its ID")
}

type jiraIssue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary     string          `json:"summary"`
		Description json.RawMessage `json:"description"`
		Status      struct {
			Name string `json:"name"`
		} `json:"status"`
	} `json:"fields"`
}

func (c *Client) jiraItem(issue jiraIssue) (Item, error) {
	if !jiraKeyPattern.MatchString(issue.Key) {
		return Item{}, errors.New("Atlassian Cloud returned an invalid Jira issue key")
	}
	description, err := adfText(issue.Fields.Description)
	if err != nil {
		return Item{}, err
	}
	return Item{
		Kind: "jira", ID: issue.Key, Title: plainText(issue.Fields.Summary, maxTitle),
		URL: c.site + "/browse/" + issue.Key, Status: plainText(issue.Fields.Status.Name, 100),
		Description: description,
	}, nil
}

func jiraFields() url.Values {
	return url.Values{"fields": {"summary,status,description"}}
}

func (c *Client) searchJira(ctx context.Context, query string) ([]Item, error) {
	endpoint, err := c.endpoint("jira", "/rest/api/3/search/jql")
	if err != nil {
		return nil, err
	}
	jql := "assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC"
	if query != "" {
		jql = `text ~ "` + quotedCharacters.Replace(query) + `" ORDER BY updated DESC`
	}
	params := jiraFields()
	params.Set("jql", jql)
	params.Set("maxResults", strconv.Itoa(resultLimit))
	var response struct {
		Issues []jiraIssue `json:"issues"`
	}
	if err := c.get(ctx, endpoint, params, true, &response); err != nil {
		return nil, err
	}
	items := make([]Item, 0, min(len(response.Issues), resultLimit))
	for _, issue := range response.Issues[:min(len(response.Issues), resultLimit)] {
		item, err := c.jiraItem(issue)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func (c *Client) readJira(ctx context.Context, key string) (Item, error) {
	endpoint, err := c.endpoint("jira", "/rest/api/3/issue/"+key)
	if err != nil {
		return Item{}, err
	}
	var issue jiraIssue
	if err := c.get(ctx, endpoint, jiraFields(), true, &issue); err != nil {
		return Item{}, err
	}
	return c.jiraItem(issue)
}

func (c *Client) confluenceURL(id string) string {
	// A stable page URL that does not rely on server-provided links, a space
	// key, or a mutable page title.
	return c.site + "/wiki/pages/viewpage.action?pageId=" + id
}

func (c *Client) searchConfluence(ctx context.Context, query string) ([]Item, error) {
	endpoint, err := c.endpoint("confluence", "/wiki/rest/api/search")
	if err != nil {
		return nil, err
	}
	cql := "type = page"
	if query != "" {
		cql += ` AND text ~ "` + quotedCharacters.Replace(query) + `"`
	}
	cql += " ORDER BY lastmodified DESC"
	params := url.Values{"cql": {cql}, "limit": {strconv.Itoa(resultLimit)}}
	var response struct {
		Results []struct {
			Content struct {
				ID     string `json:"id"`
				Type   string `json:"type"`
				Title  string `json:"title"`
				Status string `json:"status"`
			} `json:"content"`
			Excerpt string `json:"excerpt"`
		} `json:"results"`
	}
	if err := c.get(ctx, endpoint, params, true, &response); err != nil {
		return nil, err
	}
	items := make([]Item, 0, min(len(response.Results), resultLimit))
	for _, result := range response.Results[:min(len(response.Results), resultLimit)] {
		if result.Content.Type != "page" || !validPageID(result.Content.ID) {
			continue
		}
		excerpt := strings.NewReplacer("@@@hl@@@", "", "@@@endhl@@@", "").Replace(result.Excerpt)
		excerpt = excerptTag.ReplaceAllString(html.UnescapeString(excerpt), " ")
		items = append(items, Item{
			Kind: "confluence", ID: result.Content.ID, Title: plainText(result.Content.Title, maxTitle),
			URL: c.confluenceURL(result.Content.ID), Status: plainText(result.Content.Status, 100),
			Description: plainText(excerpt, maxDescription),
		})
	}
	return items, nil
}

func (c *Client) readConfluence(ctx context.Context, id string) (Item, error) {
	endpoint, err := c.endpoint("confluence", "/wiki/api/v2/pages/"+id)
	if err != nil {
		return Item{}, err
	}
	var page struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Title  string `json:"title"`
		Body   struct {
			ADF struct {
				Value json.RawMessage `json:"value"`
			} `json:"atlas_doc_format"`
		} `json:"body"`
	}
	params := url.Values{"body-format": {"atlas_doc_format"}}
	if err := c.get(ctx, endpoint, params, true, &page); err != nil {
		return Item{}, err
	}
	if page.ID != id {
		return Item{}, errors.New("Atlassian Cloud returned an unexpected page ID")
	}
	description, err := adfText(page.Body.ADF.Value)
	if err != nil {
		return Item{}, err
	}
	return Item{
		Kind: "confluence", ID: id, Title: plainText(page.Title, maxTitle),
		URL: c.confluenceURL(id), Status: plainText(page.Status, 100),
		Description: description,
	}, nil
}

type adfNode struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Content []adfNode
	Attrs   struct {
		Text string `json:"text"`
		Alt  string `json:"alt"`
	}
}

// Jira v3 returns an ADF object. Confluence v2 encodes that same document
// as a JSON string under body.atlas_doc_format.value.
func adfText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	if raw[0] == '"' {
		var encoded string
		if err := json.Unmarshal(raw, &encoded); err != nil {
			return "", errors.New("Atlassian Cloud returned invalid document content")
		}
		if !strings.HasPrefix(strings.TrimSpace(encoded), "{") {
			return normalizedText(excerptTag.ReplaceAllString(html.UnescapeString(encoded), " "), maxDescription, true), nil
		}
		raw = json.RawMessage(encoded)
	}
	var doc adfNode
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", errors.New("Atlassian Cloud returned invalid document content")
	}
	var body strings.Builder
	doc.appendText(&body)
	return normalizedText(body.String(), maxDescription, true), nil
}

func (node adfNode) appendText(body *strings.Builder) {
	switch node.Type {
	case "text":
		body.WriteString(node.Text)
	case "mention", "emoji", "status":
		body.WriteString(node.Attrs.Text)
	case "media":
		body.WriteString(node.Attrs.Alt)
	case "hardBreak":
		body.WriteByte('\n')
	}
	for _, child := range node.Content {
		child.appendText(body)
	}
	switch node.Type {
	case "paragraph", "heading", "codeBlock", "listItem", "tableCell", "tableHeader", "blockquote", "panel":
		body.WriteByte('\n')
	}
}

// Normalize control characters and whitespace and bound all returned text by
// rune count, including multilingual document content.
func plainText(s string, limit int) string {
	return normalizedText(s, limit, false)
}

func normalizedText(s string, limit int, preserveLines bool) string {
	var result strings.Builder
	count := 0
	var separator byte
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if result.Len() == 0 {
				continue
			}
			if preserveLines && (r == '\n' || r == '\r') {
				separator = '\n'
			} else if separator == 0 {
				separator = ' '
			}
			continue
		}
		if separator != 0 {
			if count+1 >= limit {
				break
			}
			result.WriteByte(separator)
			count++
			separator = 0
		}
		if count >= limit {
			break
		}
		result.WriteRune(r)
		count++
	}
	return result.String()
}
