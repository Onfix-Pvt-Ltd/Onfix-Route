package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Only ask registered loopback runtimes about their own catalog entries.
// No prompt, attachment, credentials, model download or billable probe.
// An omitted answer means unknown. Never guess from a display name.
func (g *Gateway) teamVision(w http.ResponseWriter, r *http.Request) {
	var in struct{ Members []codingMember }
	if !projectFields(w, r, &in) {
		return
	}
	if len(in.Members) > 4 {
		problem(w, 400, "participants", "Choose up to four model connections.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	g.store.mu.RLock()
	catalog := g.store.workspaceItems()
	g.store.mu.RUnlock()
	var mu sync.Mutex
	var group sync.WaitGroup
	result := map[string]bool{}
	for _, m := range in.Members {
		for _, item := range catalog {
			if item.ID != m.ID || !item.Local || item.Revision == "" || item.Revision != m.Revision || cloudModel(item.Model) {
				continue
			}
			group.Add(1)
			go func() {
				defer group.Done()
				if supported := runtimeVision(ctx, g.local, item.Provider, item.Model); supported != nil {
					mu.Lock()
					result[item.ID] = *supported
					mu.Unlock()
				}
			}()
			break
		}
	}
	group.Wait()
	respond(w, result)
}

func runtimeVision(ctx context.Context, client *http.Client, provider, name string) *bool {
	var url string
	method := "GET"
	var body io.Reader
	switch provider {
	case "ollama":
		method = "POST"
		url = "http://127.0.0.1:11434/api/show"
		raw, _ := json.Marshal(object{"model": name})
		body = bytes.NewReader(raw)
	case "lmstudio":
		url = "http://127.0.0.1:1234/api/v1/models"
	case "llamacpp":
		url = "http://127.0.0.1:8080/props"
	default:
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	local := *client
	local.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := local.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return nil
	}
	type caps struct{ Vision *bool }
	var data struct {
		Capabilities []string
		Modalities   caps
		Models       []struct {
			Key          string
			Loaded       []struct{ ID string } `json:"loaded_instances"`
			Capabilities caps
		}
	}
	if json.Unmarshal(raw, &data) != nil {
		return nil
	}
	switch provider {
	case "ollama":
		if len(data.Capabilities) > 0 {
			ok := slices.Contains(data.Capabilities, "vision")
			return &ok
		}
	case "lmstudio":
		for _, model := range data.Models {
			if model.Key == name {
				return model.Capabilities.Vision
			}
			for _, loaded := range model.Loaded {
				if loaded.ID == name {
					return model.Capabilities.Vision
				}
			}
		}
	case "llamacpp":
		return data.Modalities.Vision
	}
	return nil
}
