package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// Local connections must use literal loopback. Hosted connections require
// HTTPS and a public address. Resolve once per dial and connect to that IP.
func normalize(raw string) (string, bool, error) {
	invalid := errors.New("Use an HTTPS provider or a loopback API URL without credentials, query or fragment.")
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || strings.ContainsAny(u.Path, "\\?#") || len(raw) > 512 {
		return "", false, invalid
	}
	if strings.HasSuffix(u.Host, ":") {
		return "", false, invalid
	}
	if u.Port() != "" {
		n, e := strconv.Atoi(u.Port())
		if e != nil || n < 1 || n > 65535 {
			return "", false, invalid
		}
	}
	if strings.EqualFold(u.Hostname(), "localhost") {
		u.Host = "127.0.0.1" + strings.TrimPrefix(u.Host, u.Hostname())
	}
	ip, e := netip.ParseAddr(u.Hostname())
	local := e == nil && ip.IsLoopback() && ip.Zone() == ""
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return "", false, invalid
	}
	if !local && e == nil && !public(ip) {
		return "", false, invalid
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path != "" && path.Clean(u.Path) != u.Path {
		return "", false, invalid
	}
	if strings.HasSuffix(u.Path, "/chat/completions") {
		return "", false, errors.New("Enter the base URL ending before /chat/completions.")
	}
	if strings.HasSuffix(u.Path, "/responses") {
		return "", false, errors.New("Enter the base URL ending before /responses.")
	}
	if strings.HasSuffix(u.Path, "/messages") || strings.HasSuffix(u.Path, "/messages/count_tokens") {
		return "", false, errors.New("Enter the base URL ending before /messages.")
	}
	return u.String(), local, nil
}

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"),
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func providerClient(local bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConnsPerHost = 16
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		h, p, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if local {
			a, err := netip.ParseAddr(h)
			if err != nil || !a.IsLoopback() || a.Zone() != "" {
				return nil, errors.New("loopback address required")
			}
		}
		dialer := net.Dialer{Timeout: 10 * time.Second}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if local && !ip.IsLoopback() || !local && !public(ip) {
				continue
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), p))
			if err == nil {
				return conn, nil
			}
		}
		return nil, errors.New("no reachable approved address")
	}
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

const ollamaURL = "http://127.0.0.1:11434"

func discover(ctx context.Context, client *http.Client) ([]string, error) {
	return discoverRuntime(ctx, client, "ollama")
}

func discoverRuntime(ctx context.Context, client *http.Client, kind string) ([]string, error) {
	addr, name := ollamaURL+"/api/tags", "Ollama"
	switch kind {
	case "ollama", "":
	case "lmstudio":
		addr, name = "http://127.0.0.1:1234/v1/models", "LM Studio"
	case "llamacpp":
		addr, name = "http://127.0.0.1:8080/v1/models", "llama.cpp"
	default:
		return nil, errors.New("Choose Ollama, LM Studio or llama.cpp for discovery.")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", addr, nil)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New(name + " did not respond on " + req.URL.Host + ". Start its server or add the endpoint manually.")
	}
	defer resp.Body.Close()
	var data struct {
		Models []struct{ Name string }
		Data   []struct{ ID string }
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data) != nil {
		return nil, errors.New(name + " did not return a model list. Check whether the endpoint requires a key.")
	}
	names := []string{}
	seen := map[string]bool{}
	add := func(id string) {
		if validName(id, 200) && !cloudModel(id) && !seen[id] && len(names) < 512 {
			names = append(names, id)
			seen[id] = true
		}
	}
	if kind == "lmstudio" || kind == "llamacpp" {
		for _, m := range data.Data {
			add(m.ID)
		}
		return names, nil
	}
	for _, m := range data.Models {
		add(m.Name)
	}
	return names, nil
}
