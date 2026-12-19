package gateway

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func startPlan(t *testing.T, f *fixture) url.Values {
	t.Helper()
	var out struct{ URL string }
	if json.Unmarshal([]byte(f.send(wsPath+"/signin", "", object{}, 200)), &out) != nil {
		t.Fatal("sign-in start")
	}
	u, err := url.Parse(out.URL)
	if err != nil || !strings.HasPrefix(out.URL, planAuth+"?") {
		t.Fatal("wrong sign-in origin")
	}
	q := u.Query()
	if q.Get("redirect_uri") != f.base+"/auth/callback" || q.Get("state") == "" || q.Get("nonce") == "" || q.Get("ext_agent_host_id") == "" || q.Get("resource") != openAIBase || q.Get("code_challenge_method") != "S256" || !strings.Contains(q.Get("scope"), planPermission) {
		t.Fatal("missing sign-in protections")
	}
	return q
}
func TestWorkspaceChatGPTConsentAndIsolation(t *testing.T) {
	f := setup(t, t.TempDir())
	f.send(wsPath+"/signin", f.admin, object{}, 403)
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	f.send(wsPath+"/signin", "", object{}, 409)
	f.send("/admin/policy", "", object{"local_only": false}, 200)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var params url.Values
	var mode string
	var issued, refresh, called, revoke atomic.Int32
	f.hosted.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		switch r.URL.String() {
		case planToken:
			if r.ParseForm() != nil || r.PostForm.Get("client_id") != "oaiapp_fixture" || r.PostForm.Get("resource") != openAIBase {
				t.Error("invalid code exchange")
			}
			if r.PostForm.Get("grant_type") == "refresh_token" {
				refresh.Add(1)
				if r.PostForm.Get("refresh_token") != "fixture-refresh" {
					t.Error("incorrect refresh credential")
				}
				return 200, `{"token_type":"Bearer","access_token":"rotated-fixture","refresh_token":"rotated-refresh","expires_in":3600}`
			}
			issued.Add(1)
			digest := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(digest[:]) != params.Get("code_challenge") || r.PostForm.Get("redirect_uri") != params.Get("redirect_uri") {
				t.Error("wrong callback or PKCE")
			}
			claims := jwt.MapClaims{"iss": planIssuer, "aud": "oaiapp_fixture", "sub": "account", "nonce": params.Get("nonce"), "exp": time.Now().Add(time.Hour).Unix()}
			scope := planPermission + " resource.invoke"
			switch mode {
			case "nonce":
				claims["nonce"] = "wrong"
			case "expired":
				claims["exp"] = time.Now().Add(-time.Hour).Unix()
			case "aud":
				claims["aud"] = "other"
			case "issuer":
				claims["iss"] = "https://example.invalid"
			case "identity":
				scope = "openid profile email"
			case "subject":
				claims["sub"] = "another-user"
			}
			tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			tok.Header["kid"] = "k1"
			signed, e := tok.SignedString(key)
			if e != nil {
				t.Error(e)
			}
			if mode == "signature" {
				signed = signed[:len(signed)-3] + "xyz"
			}
			return 200, fmt.Sprintf(`{"token_type":"Bearer","scope":%q,"access_token":"fixture-access","id_token":%q,"refresh_token":"fixture-refresh","expires_in":3600}`, scope, signed)
		case planKeys:
			return 200, fmt.Sprintf(`{"keys":[{"kid":"k1","kty":"RSA","n":%q,"e":%q}]}`, base64.RawURLEncoding.EncodeToString(key.N.Bytes()), base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()))
		case openAIBase + "/models":
			if r.Header.Get("Authorization") != "Bearer fixture-access" {
				t.Error("wrong scoped catalog")
			}
			return 200, `{"models":[{"slug":"eligible","display_name":"Eligible Model","visibility":"list"},{"slug":"hidden","visibility":"hide"}]}`
		case openAIBase + "/responses":
			called.Add(1)
			var data map[string]any
			if r.Header.Get("Authorization") != "Bearer rotated-fixture" || json.NewDecoder(r.Body).Decode(&data) != nil || data["model"] != "eligible" || data["stream"] != true || data["store"] != false || len(data) != 4 {
				t.Error("invalid plan request")
			}
			return 200, "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_ws","object":"response","status":"completed","output":[{"id":"msg_a","type":"message","role":"assistant","content":[{"type":"output_text","text":"plan reply"}]}],"usage":{"input_tokens":2,"output_tokens":4}}}` + "\n\n"
		case planIssuer + "/.well-known/openid-configuration":
			return 200, `{"revocation_endpoint":"https://auth.openai.com/revoke"}`
		case planIssuer + "/revoke":
			if r.ParseForm() != nil || r.PostForm.Get("token") != "rotated-refresh" {
				t.Error("wrong revoke request")
			}
			revoke.Add(1)
			return 200, ""
		}
		t.Error("unexpected OAuth endpoint")
		return 500, ""
	})
	params = startPlan(t, f)
	callback := func() string {
		return "/auth/callback?code=fixture&client_id=oaiapp_fixture&state=" + params.Get("state")
	}
	f.send("/auth/callback?state=incorrect&code=foo", "", nil, 400)
	f.send("/auth/callback?state="+params.Get("state")+"&error=access_denied", "", nil, 400)
	if issued.Load() != 0 {
		t.Fatal("invalid callback contacted provider")
	}
	for _, bad := range []string{"nonce", "identity", "aud", "expired", "issuer", "signature"} {
		mode = bad
		params = startPlan(t, f)
		f.send(callback(), "", nil, 400, "Sec-Fetch-Site", "cross-site")
		if len(catalogFor(t, f, "chatgpt")) > 0 {
			t.Fatal("invalid authorization", bad)
		}
	}
	mode = "valid"
	params = startPlan(t, f)
	f.send(callback(), "", nil, 200, "Sec-Fetch-Site", "cross-site")
	f.send(callback(), "", nil, 400)
	models := catalogFor(t, f, "chatgpt")
	if len(models) != 1 || models[0].Model != "eligible" {
		t.Fatal("wrong plan catalog")
	}
	model := models[0]
	var state struct {
		Login struct {
			Active   string
			Welcome  bool
			Profiles []struct{ ID, Label string }
		}
	}
	if json.Unmarshal([]byte(f.send(wsPath, "", nil, 200)), &state) != nil || !state.Login.Welcome || len(state.Login.Profiles) != 1 || state.Login.Active != state.Login.Profiles[0].ID {
		t.Fatal("missing profile or first welcome")
	}
	f.send(wsPath+"/welcome", "", object{}, 200)
	if strings.Contains(f.send(wsPath, "", nil, 200), `"welcome":true`) {
		t.Fatal("welcome did not clear")
	}
	mode = "subject"
	params = startPlan(t, f)
	if params.Get("client_id") != "oaiapp_fixture" {
		t.Fatal("registration not retained")
	}
	f.send(callback(), "", nil, 400)
	if catalogFor(t, f, "chatgpt")[0].ID != model.ID {
		t.Fatal("replaced credentials")
	}
	f.send(wsPath+"/add", "", object{"id": model.ID, "revision": model.Revision}, 409)
	f.send("/admin/pin", "", object{"id": model.ID}, 409)
	f.send(wsPath+"/send", "", askItem(model), 409)
	f.store.mu.Lock()
	f.store.space.Accounts["chatgpt"].credential.Expires = time.Now()
	f.store.mu.Unlock()
	result := f.send(wsPath+"/send", "", askItem(model), 200, "Origin", f.base)
	if !strings.Contains(result, "plan reply") || called.Load() != 1 || refresh.Load() != 1 || len(f.state().Models) != 1 || f.state().Pinned != "demo" {
		t.Fatal(result)
	}
	raw := f.send(wsPath, "", nil, 200)
	if strings.Contains(raw, "rotated-") || strings.Contains(raw, "oaiapp_fixture") {
		t.Fatal("sensitive credential data")
	}
	f.send(wsPath+"/disconnect", "", object{"provider": "chatgpt"}, 200)
	if revoke.Load() != 1 || len(catalogFor(t, f, "chatgpt")) > 0 {
		t.Fatal("did not revoke")
	}
	var resume struct{ URL string }
	if json.Unmarshal([]byte(f.send(wsPath+"/signin", "", object{"profile": state.Login.Active}, 200)), &resume) != nil {
		t.Fatal("profile missing")
	}
	saved, err := url.Parse(resume.URL)
	if err != nil || saved.Query().Get("client_id") != "oaiapp_fixture" || saved.Query().Has("agent_name_hint") {
		t.Fatal("lost registration")
	}
	f.send(wsPath+"/cancel", "", object{}, 200)
	params = startPlan(t, f)
	f.send("/admin/policy", "", object{"local_only": true}, 200)
	f.send(callback(), "", nil, 400)
}
