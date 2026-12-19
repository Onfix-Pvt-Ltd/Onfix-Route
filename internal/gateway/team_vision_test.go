package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/internal/collab"
	"llmr.local/pkg/route"
)

func samplePicture(t *testing.T) collab.Picture {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return collab.Picture{Path: "review.png", PNG: base64.StdEncoding.EncodeToString(buf.Bytes())}
}

func TestTeamVisionPolicies(t *testing.T) {
	im := samplePicture(t)
	ids := []string{"codex", "claude", "local"}
	c := collab.Context{Mode: "discuss", Prompt: "test", Files: []collab.File{{Path: "review.png", Text: "caption"}, {Path: "UI/example.txt", Text: "note"}}}
	v := collab.Vision{Images: []collab.Picture{im}, Recipients: []string{ids[0]}}
	if err := v.Validate(c, ids); err != nil || len(v.For("codex")) != 1 || v.For("local") != nil {
		t.Fatal("routing failed", err)
	}
	for _, invalid := range []collab.Vision{
		{Images: v.Images, Recipients: []string{"other"}},
		{Images: v.Images, Recipients: []string{"local", "local"}},
		{Images: []collab.Picture{im, im}, Recipients: v.Recipients},
		{Images: []collab.Picture{{Path: "other", PNG: im.PNG}}, Recipients: v.Recipients},
		{Images: []collab.Picture{{Path: im.Path, PNG: "https://example.invalid"}}, Recipients: v.Recipients},
		{Images: []collab.Picture{{Path: im.Path, PNG: base64.StdEncoding.EncodeToString([]byte("invalid"))}}, Recipients: v.Recipients},
	} {
		if invalid.Validate(c, ids) == nil {
			t.Error("accepted invalid routing or payload")
		}
	}
	c.Files[0].Text = ""
	if v.Validate(c, ids) == nil {
		t.Error("missing description")
	}
	v.Recipients = ids
	if err := v.Validate(c, ids); err != nil {
		t.Fatal(err)
	}
	for _, file := range []collab.File{{Path: "Review.PNG"}, {Path: "../../file"}, {Path: "D:\\absolute"}, {Path: "secret.txt", Text: "password=redaction-required"}, {Path: "long.txt", Text: strings.Repeat("a", 32768)}} {
		copy := c
		copy.Files = append(copy.Files, file)
		if copy.Validate() == nil {
			t.Errorf("accepted %q", file.Path)
		}
	}
}

func TestTeamRuntimeMetadata(t *testing.T) {
	for _, trial := range []struct {
		provider, method, path, data string
		expected                     int
	}{
		{"ollama", "POST", "/api/show", `{"capabilities":["completion","vision"]}`, 1},
		{"ollama", "POST", "/api/show", `{"capabilities":["completion"]}`, 0},
		{"lmstudio", "GET", "/api/v1/models", `{"models":[{"key":"other","capabilities":{"vision":false}},{"key":"my","loaded_instances":[{"id":"local"}],"capabilities":{"vision":true}}]}`, 1},
		{"lmstudio", "GET", "/api/v1/models", `{"models":[{"key":"other","capabilities":{"vision":true}}]}`, -1},
		{"llamacpp", "GET", "/props", `{"modalities":{"vision":false}}`, 0},
		{"llamacpp", "GET", "/props", `{}`, -1},
	} {
		client := &http.Client{Transport: workspaceTransport(func(r *http.Request) (int, string) {
			if r.URL.Hostname() != "127.0.0.1" || r.Method != trial.method || r.URL.Path != trial.path || r.Header.Get("Authorization") != "" {
				t.Error("unexpected probe")
			}
			if trial.method == "POST" {
				body, _ := io.ReadAll(r.Body)
				if string(body) != `{"model":"local"}` {
					t.Error("unexpected metadata request")
				}
			}
			return 200, trial.data
		})}
		seen := runtimeVision(context.Background(), client, trial.provider, "local")
		if seen == nil && trial.expected != -1 || seen != nil && (trial.expected == -1 || *seen != (trial.expected == 1)) {
			t.Error(trial.provider, "capability mismatch")
		}
	}
}

func TestTeamPictureAdapters(t *testing.T) {
	im := samplePicture(t)
	turns := []chatTurn{{Role: "user", Content: "prompt"}}
	for proto, kind := range map[string]string{"chat": "image_url", "messages": "image", "responses": "input_image"} {
		m := route.Model{Protocol: proto}
		var req map[string]any
		raw := teamBody(m, turns, []collab.Picture{im})
		if !bytes.Contains(raw, []byte(im.PNG)) || json.Unmarshal(raw, &req) != nil {
			t.Fatal("missing pixels", proto)
		}
		field := "messages"
		if proto == "responses" {
			field = "input"
		}
		blocks := req[field].([]any)[0].(map[string]any)["content"].([]any)
		if len(blocks) != 2 || blocks[1].(map[string]any)["type"] != kind || blocks[0].(map[string]any)["text"] != "prompt" {
			t.Error("format", proto)
		}
		if bytes.Contains(teamBody(m, turns, nil), []byte(im.PNG)) {
			t.Fatal("leaked image")
		}
	}
}

func TestReviewedImageTeam(t *testing.T) {
	s := setupStudio(t)
	s.send("/admin/policy", s.admin, object{"local_only": false}, 200)
	members := codingCatalog(s, "gemini", entry{Model: "first", Protocol: "chat"}, entry{Model: "second", Protocol: "chat"})
	members[0].Role = "ui"
	members[1].Role = "review"
	im := samplePicture(t)
	in := codingBody("team", members)
	in["id"] = ""
	in["context"] = collab.Context{Mode: "discuss", Prompt: "Review this UI", Files: []collab.File{{Path: im.Path, Text: "Sample description"}, {Path: "brief.txt", Text: "Snapshot!"}}}
	in["vision"] = collab.Vision{Recipients: []string{members[0].ID}, Images: []collab.Picture{im}}
	var n atomic.Int32
	s.hosted.Transport = workspaceTransport(func(r *http.Request) (int, string) {
		n.Add(1)
		raw, _ := io.ReadAll(r.Body)
		var dest struct{ Model string }
		if json.Unmarshal(raw, &dest) != nil || !bytes.Contains(raw, []byte("Sample description")) || !bytes.Contains(raw, []byte("Snapshot!")) || bytes.Contains(raw, []byte(im.PNG)) != (dest.Model == "first") {
			t.Error("wrong contents for", dest.Model)
		}
		return 200, `{"choices":[{"index":0,"message":{"role":"assistant","content":"finished"},"finish_reason":"stop"}]}`
	})
	in["budget"] = 0.2
	s.post("team-plan", in, 409)
	delete(in, "budget")
	key := s.review("team-plan", in)
	if n.Load() != 0 {
		t.Fatal("premature disclosure")
	}
	raw := s.post("team-send", object{"id": "", "token": key}, 200)
	if n.Load() != 3 || !strings.Contains(raw, "finished") || strings.Contains(raw, im.PNG) {
		t.Fatal(raw)
	}
}
