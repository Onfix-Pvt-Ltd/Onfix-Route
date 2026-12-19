package gateway

import (
	"context"
	"errors"
	"net/http"
	"time"

	"llmr.local/internal/atlassian"
)

// Atlas clients are held only in the signed-in browser session. Read access
// never grants authority to start an agent, post a comment or update an issue.
type atlasReader interface {
	Connect(context.Context) (atlassian.Account, error)
	Search(context.Context, string, string) ([]atlassian.Item, error)
	Read(context.Context, string, string) (atlassian.Item, error)
}
type atlasFactory func(site, email, token string) (atlasReader, error)
type atlasSession struct {
	client  atlasReader
	account atlassian.Account
	ctx     context.Context
	stop    context.CancelFunc
	expiry  *time.Timer
}

func (g *Gateway) disconnectAtlasLocked(owner string) {
	if s := g.atlas[owner]; s != nil {
		delete(g.atlas, owner)
		s.expiry.Stop()
		s.stop()
	}
}

func (g *Gateway) beginAtlas(owner string, reader atlasReader) *atlasSession {
	g.sessionsMu.Lock()
	defer g.sessionsMu.Unlock()
	expires := g.sessions[owner]
	if !time.Now().Before(expires) {
		return nil
	}
	if g.atlas == nil {
		g.atlas = map[string]*atlasSession{}
	}
	g.disconnectAtlasLocked(owner)
	ctx, stop := context.WithCancel(context.Background())
	s := &atlasSession{client: reader, ctx: ctx, stop: stop}
	g.atlas[owner] = s
	s.expiry = time.AfterFunc(time.Until(expires), func() {
		g.sessionsMu.Lock()
		defer g.sessionsMu.Unlock()
		if g.atlas[owner] == s {
			g.disconnectAtlasLocked(owner)
		}
	})
	return s
}

func (g *Gateway) atlassianRequest(w http.ResponseWriter, r *http.Request, owner, action string) {
	// Separate request schemas keep credentials out of search and read calls.
	var in struct{ ID string }
	var login struct{ ID, Site, Email, Token string }
	var search struct{ ID, Kind, Query string }
	var read struct{ ID, Kind, Key string }
	var id string
	switch action {
	case "atlassian-connect":
		if !projectFields(w, r, &login) {
			return
		}
		id = login.ID
	case "atlassian-search":
		if !projectFields(w, r, &search) {
			return
		}
		id = search.ID
	case "atlassian-read":
		if !projectFields(w, r, &read) {
			return
		}
		id = read.ID
	default:
		if !projectFields(w, r, &in) {
			return
		}
		id = in.ID
	}
	g.sessionsMu.Lock()
	if action == "atlassian-disconnect" {
		g.disconnectAtlasLocked(owner)
	}
	session := g.atlas[owner]
	var account atlassian.Account
	if session != nil {
		account = session.account
	}
	g.sessionsMu.Unlock()
	if action == "atlassian-disconnect" {
		respond(w, object{"connected": false})
		return
	}
	if _, err := g.projects.folders.Get(id); err != nil {
		studioFail(w, err)
		return
	}
	status := func(a atlassian.Account) {
		respond(w, object{"connected": a.Site != "", "site": a.Site, "name": a.Name})
	}
	if action == "atlassian-status" {
		status(account)
		return
	}
	fail := func(err error) {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			problem(w, 408, "atlassian_timeout", "The Atlassian request stopped. Check your connection and try again.")
			return
		}
		problem(w, 409, "atlassian", err.Error())
	}
	if action == "atlassian-connect" {
		factory := g.newAtlas
		if factory == nil {
			factory = func(site, email, token string) (atlasReader, error) { return atlassian.New(site, email, token) }
		}
		client, err := factory(login.Site, login.Email, login.Token)
		if err != nil {
			fail(err)
			return
		}
		session = g.beginAtlas(owner, client)
	} else if account.Site == "" {
		problem(w, 409, "atlassian_login", "Connect an Atlassian Cloud account first.")
		return
	}
	if session == nil {
		studioFail(w, errReview)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	stop := context.AfterFunc(session.ctx, cancel)
	defer stop()
	var result any
	var err error
	switch action {
	case "atlassian-connect":
		account, err = session.client.Connect(ctx)
		g.sessionsMu.Lock()
		if g.atlas[owner] == session {
			if err != nil || ctx.Err() != nil {
				g.disconnectAtlasLocked(owner)
			} else {
				session.account = account
			}
		}
		g.sessionsMu.Unlock()
	case "atlassian-search":
		var items []atlassian.Item
		items, err = session.client.Search(ctx, search.Kind, search.Query)
		if items == nil {
			items = []atlassian.Item{}
		}
		result = object{"items": items}
	case "atlassian-read":
		result, err = session.client.Read(ctx, read.Kind, read.Key)
	}
	if err != nil {
		fail(err)
		return
	}
	if session.ctx.Err() != nil || ctx.Err() != nil || !g.sessionActive(owner) {
		studioFail(w, errReview)
		return
	}
	if action == "atlassian-connect" {
		status(account)
		return
	}
	respond(w, result)
}
