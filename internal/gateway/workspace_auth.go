package gateway

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"llmr.local/pkg/route"
)

// Sign in with ChatGPT is a desktop public client. A plan grant is strictly
// for dashboard conversations. Neither general /v1 traffic nor background
// benchmarks can select this account.
const (
	planIssuer     = "https://auth.openai.com"
	planAuth       = planIssuer + "/api/accounts/authorize"
	planToken      = planIssuer + "/api/accounts/oauth/token"
	planKeys       = planIssuer + "/.well-known/jwks.json"
	planPermission = "chatgpt.tokens.use.direct"
	planClient     = "dynamic_agent_client"
)

var errLogin = errors.New("Could not verify ChatGPT sign-in. Try connecting again.")
var errConsent = errors.New("ChatGPT plan access was not granted. Check eligibility and allow plan usage or use an API connection.")

type signIn struct {
	state, verifier, nonce, client, subject string
	session, expectedHash, host             string
	deadline                                time.Time
	remember, auto, consumed                bool
	epoch                                   context.Context
}

func (ws *workspace) loginView() object {
	active := ""
	connected := false
	if a := ws.Accounts["chatgpt"]; a != nil {
		active = a.Profile
		connected = a.credential.Key != ""
	}
	profiles := []object{}
	welcome := false
	for _, reg := range ws.Registrations {
		profiles = append(profiles, object{"id": reg.ID, "label": reg.Label})
		if active == reg.ID && connected {
			welcome = !reg.Welcomed
		}
	}
	return object{"profiles": profiles, "active": active, "welcome": welcome, "pending": ws.pending != nil, "error": ws.loginError}
}

func (g *Gateway) acknowledgePlan(w http.ResponseWriter, r *http.Request) {
	if !g.session(r) {
		problem(w, 403, "dashboard_only", "Use the Chat workspace.")
		return
	}
	s := g.store
	s.mu.Lock()
	ws := s.space
	if a := ws.Accounts["chatgpt"]; a != nil {
		ws.Registrations = slices.Clone(ws.Registrations)
		for i, reg := range ws.Registrations {
			if reg.ID == a.Profile {
				ws.Registrations[i].Welcomed = true
			}
		}
	}
	err := s.saveWorkspace(ws)
	s.mu.Unlock()
	if err != nil {
		wsFail(w, err)
		return
	}
	wsOK(w)
}

func (g *Gateway) workspaceSignIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Remember, Auto bool
		Profile        string
	}
	if !bind(w, r, &in) {
		return
	}
	if !g.session(r) {
		problem(w, 403, "dashboard_only", "Start sign-in from the dashboard.")
		return
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	ws := &s.space
	if strings.HasSuffix(r.URL.Path, "/cancel") {
		ws.pending = nil
		ws.loginError = ""
		wsOK(w)
		return
	}
	if s.cfg.LocalOnly {
		wsFail(w, route.ErrLocal)
		return
	}
	if in.Remember && !vaultSupported {
		wsFail(w, errors.New("Protected storage is unavailable."))
		return
	}
	p := &signIn{state: token(""), verifier: token(""), nonce: token(""), client: planClient, deadline: time.Now().Add(5 * time.Minute), remember: in.Remember, auto: in.Auto, epoch: g.hostedCtx}
	cookie, _ := r.Cookie(g.cookieName())
	p.session = cookie.Value
	p.host = ws.Host
	if a := ws.Accounts["chatgpt"]; a != nil {
		if in.Profile != "" && in.Profile != a.Profile {
			wsFail(w, changedAccount)
			return
		}
		in.Profile = a.Profile
		p.subject = a.credential.Subject
	}
	if in.Profile != "" {
		for _, reg := range ws.Registrations {
			if reg.ID == in.Profile {
				p.client = reg.Client
				p.expectedHash = reg.SubjectHash
				break
			}
		}
		if p.client == planClient {
			wsFail(w, changedAccount)
			return
		}
	}
	challenge := sha256.Sum256([]byte(p.verifier))
	q := url.Values{
		"client_id": {p.client}, "ext_agent_host_id": {ws.Host}, "response_type": {"code"}, "redirect_uri": {g.base + "/auth/callback"},
		"scope":    {"openid profile email offline_access resource.invoke " + planPermission},
		"resource": {openAIBase}, "state": {p.state}, "nonce": {p.nonce}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	if p.client == planClient {
		q.Set("agent_name_hint", "LLMR")
	}
	ws.pending = p
	ws.loginError = ""
	respond(w, object{"url": planAuth + "?" + q.Encode()})
}

func (g *Gateway) workspaceCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	q, err := url.ParseQuery(r.URL.RawQuery)
	s := g.store
	s.mu.Lock()
	p := s.space.pending
	if err != nil || p == nil || p.consumed || !g.sessionActive(p.session) || len(q["state"]) != 1 || !matches(p.state, q.Get("state")) || s.cfg.LocalOnly || time.Now().After(p.deadline) {
		s.mu.Unlock()
		http.Error(w, "This sign-in link is invalid or expired. Return to LLMR.", 400)
		return
	}
	p.consumed = true
	s.mu.Unlock()
	ctx, cancel := (selection{epoch: p.epoch}).context(r.Context(), 30*time.Second)
	defer cancel()
	next, err := g.finishSignIn(ctx, p, q)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.space.pending != p || !g.sessionActive(p.session) || p.epoch.Err() != nil || s.cfg.LocalOnly || time.Now().After(p.deadline) {
		http.Error(w, "Sign-in canceled. Return to LLMR.", 409)
		return
	}
	s.space.pending = nil
	if err == nil {
		err = s.saveAccount("chatgpt", next)
	}
	if err != nil {
		s.space.loginError = err.Error()
		http.Error(w, "ChatGPT connection incomplete. Return to LLMR for details.", 400)
		return
	}
	io.WriteString(w, "ChatGPT connected. Close this tab and return to your LLMR workspace.")
}

func (g *Gateway) finishSignIn(ctx context.Context, p *signIn, q url.Values) (*account, error) {
	if q.Has("error") {
		return nil, errConsent
	}
	client := q.Get("client_id")
	if client == "" && !q.Has("client_id") {
		client = p.client
	}
	if client == planClient || !validName(client, 512) || (p.client != planClient && p.client != client) || len(q["client_id"]) > 1 || len(q["code"]) != 1 || !validName(q.Get("code"), 4096) {
		return nil, errLogin
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "code_verifier": {p.verifier}, "redirect_uri": {g.base + "/auth/callback"}}
	cred, err := g.exchange(ctx, form, credential{Client: client, Subject: p.subject}, p.nonce)
	if err != nil {
		return nil, err
	}
	if p.expectedHash != "" && !matches(p.expectedHash, subjectHash(p.host, cred.Subject)) {
		return nil, errLogin
	}
	rows, err := g.catalog(ctx, "chatgpt", cred.Key)
	if err != nil {
		return nil, err
	}
	return &account{Provider: "chatgpt", Revision: token("account_")[:24], Remember: p.remember, Auto: p.auto, Updated: time.Now().UTC(), Catalog: rows, credential: cred}, nil
}

func (g *Gateway) oauthRequest(ctx context.Context, addr string, form url.Values, target any) error {
	var req *http.Request
	var err error
	if form != nil {
		req, err = http.NewRequestWithContext(ctx, "POST", addr, strings.NewReader(form.Encode()))
		if err != nil {
			return errLogin
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.GetBody = nil
	} else {
		req, err = http.NewRequestWithContext(ctx, "GET", addr, nil)
		if err != nil {
			return errLogin
		}
	}
	res, err := g.hosted.Do(req)
	if err != nil {
		return errLogin
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errLogin
	}
	if target == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil || len(data) >= 256<<10 || json.Unmarshal(data, target) != nil {
		return errLogin
	}
	return nil
}

func (g *Gateway) verifyIdentity(ctx context.Context, raw, client, nonce string) (string, error) {
	var keys struct {
		Keys []struct{ Kid, Kty, Use, Alg, N, E string }
	}
	if g.oauthRequest(ctx, planKeys, nil, &keys) != nil {
		return "", errLogin
	}
	var claims struct {
		jwt.RegisteredClaims
		Nonce      string `json:"nonce"`
		Authorized string `json:"azp"`
	}
	t, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) {
		kid, ok := t.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, errLogin
		}
		for _, key := range keys.Keys {
			if key.Kid != kid || key.Kty != "RSA" || (key.Use != "" && key.Use != "sig") || (key.Alg != "" && key.Alg != "RS256") {
				continue
			}
			n, err := base64.RawURLEncoding.DecodeString(key.N)
			if err != nil || len(n) < 256 || len(n) > 1024 {
				return nil, errLogin
			}
			e, err := base64.RawURLEncoding.DecodeString(key.E)
			if err != nil || len(e) > 4 {
				return nil, errLogin
			}
			return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}, nil
		}
		return nil, errLogin
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(planIssuer), jwt.WithAudience(client), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !t.Valid || !validName(claims.Subject, 512) || (nonce != "" && !matches(claims.Nonce, nonce)) ||
		((len(claims.Audience) > 1 || claims.Authorized != "") && claims.Authorized != client) {
		return "", errLogin
	}
	return claims.Subject, nil
}

func (g *Gateway) exchange(ctx context.Context, form url.Values, cred credential, nonce string) (credential, error) {
	form.Set("client_id", cred.Client)
	form.Set("resource", openAIBase)
	var res struct {
		Access   string  `json:"access_token"`
		Refresh  string  `json:"refresh_token"`
		Identity string  `json:"id_token"`
		Type     string  `json:"token_type"`
		Expires  int     `json:"expires_in"`
		Scope    *string `json:"scope"`
	}
	if g.oauthRequest(ctx, planToken, form, &res) != nil || !validName(res.Access, 64<<10) || !strings.EqualFold(res.Type, "bearer") || res.Expires <= 0 || res.Expires > 31536000 {
		return credential{}, errLogin
	}
	if res.Scope != nil {
		cred.Scope = *res.Scope
	}
	if !slices.Contains(strings.Fields(cred.Scope), planPermission) {
		return credential{}, errConsent
	}
	if nonce != "" || res.Identity != "" {
		subject, err := g.verifyIdentity(ctx, res.Identity, cred.Client, nonce)
		if err != nil || (cred.Subject != "" && subject != cred.Subject) {
			return credential{}, errLogin
		}
		cred.Subject = subject
		cred.IDToken = res.Identity
	}
	if res.Refresh != "" {
		cred.Refresh = res.Refresh
	}
	cred.Key = res.Access
	cred.Expires = time.Now().Add(time.Duration(res.Expires) * time.Second)
	return cred, nil
}

func (g *Gateway) ensurePlanToken(parent context.Context) error {
	s := g.store
	s.mu.Lock()
	a := s.space.Accounts["chatgpt"]
	if s.cfg.LocalOnly {
		s.mu.Unlock()
		return route.ErrLocal
	}
	if a == nil || a.credential.Key == "" {
		s.mu.Unlock()
		return errLogin
	}
	if time.Until(a.credential.Expires) > time.Minute {
		s.mu.Unlock()
		return nil
	}
	if a.credential.Refresh == "" {
		s.mu.Unlock()
		return errLogin
	}
	if s.space.busy["chatgpt"] {
		s.mu.Unlock()
		return errors.New("ChatGPT access is refreshing. Try again shortly.")
	}
	s.space.busy["chatgpt"] = true
	epoch := g.hostedCtx
	s.mu.Unlock()
	ctx, cancel := (selection{epoch: epoch}).context(parent, 15*time.Second)
	defer cancel()
	next, err := g.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.credential.Refresh}}, a.credential, "")
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.space.busy, "chatgpt")
	current := s.space.Accounts["chatgpt"]
	if current == nil || current.Revision != a.Revision || epoch.Err() != nil {
		return changedAccount
	}
	if err != nil {
		return err
	}
	refreshed := *current
	refreshed.credential = next
	refreshed.Sealed = nil
	return s.saveAccount("chatgpt", &refreshed)
}

func (g *Gateway) revokePlan(parent, epoch context.Context, cred credential) bool {
	ctx, cancel := (selection{epoch: epoch}).context(parent, 8*time.Second)
	defer cancel()
	var metadata struct {
		URL string `json:"revocation_endpoint"`
	}
	if g.oauthRequest(ctx, planIssuer+"/.well-known/openid-configuration", nil, &metadata) != nil {
		return false
	}
	u, err := url.Parse(metadata.URL)
	if err != nil || u.Scheme != "https" || u.Host != "auth.openai.com" || u.User != nil {
		return false
	}
	return g.oauthRequest(ctx, metadata.URL, url.Values{"token": {cred.Refresh}, "token_type_hint": {"refresh_token"}, "client_id": {cred.Client}}, nil) == nil
}
