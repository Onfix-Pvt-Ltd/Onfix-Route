// Package command supplies a local control client for the same gateway as the UI.
package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"llmr.local/internal/gateway"
)

type control struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func (c control) base() string { return "http://127.0.0.1:" + strconv.Itoa(c.Port) }
func (c control) link() string { return c.base() + "/#token=" + c.Token }

func openDashboard(link string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", link)
	case "darwin":
		cmd = exec.Command("open", link)
	default:
		cmd = exec.Command("xdg-open", link)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func start(ctx context.Context, dir string, port int, launch bool, page string, w io.Writer) error {
	// A second desktop launch should open another tab in the same workspace.
	suffix := ""
	if page != "" {
		suffix = "&page=" + page
		if existing, err := readControl(dir); err == nil {
			tr := &http.Transport{DisableKeepAlives: true}
			check := client{existing, &http.Client{Transport: tr, Timeout: 2 * time.Second,
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, ctx}
			var support struct {
				Agents                                                                               bool
				Projects, Editor, Collaboration, Pairing, Embedded, Loop, Changes, Atlassian, Groups bool
				SourceControl                                                                        bool `json:"source_control"`
			}
			if err := check.call("projects/support", nil, &support); err == nil && support.Projects && support.Editor && support.Collaboration && support.Pairing && support.Embedded && support.Loop && support.Changes && support.SourceControl && support.Atlassian && support.Groups && (page != "agents" || support.Agents) {
				if err := openDashboard(existing.link() + suffix); err != nil {
					return errors.New("could not open the browser. Use the dashboard in your running LLMR window")
				}
				return nil
			}
			var workspace struct{ Models []json.RawMessage }
			if check.call("workspace", nil, &workspace) == nil && len(workspace.Models) > 0 {
				return errors.New("an older LLMR is running. Save any open chats, stop that window with Ctrl+C and start again")
			}
		}
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("cannot listen on 127.0.0.1 port %d, try llmr start -port 0", port)
	}
	defer listener.Close()
	g, err := gateway.Open(dir, listener.Addr().String())
	if err != nil {
		return err
	}
	defer g.Close()
	c := control{listener.Addr().(*net.TCPAddr).Port, g.AdminToken()}
	path := filepath.Join(dir, "control.json")
	data, _ := json.Marshal(c)
	f, err := os.CreateTemp(dir, ".control-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	defer os.Remove(path)
	server := &http.Server{Handler: g, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 75 * time.Second, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	fmt.Fprintf(w, "LLMR is ready on this device\n\nOpen your private dashboard link\n%s\n\nApp endpoint  %s/v1\nHeadless  llmr status  |  llmr preview  |  llmr test\nKeep this link private.\n\nKeep this window open while using LLMR. You can minimize it.\nClosing it or pressing Ctrl+C stops the local server.\n", c.link(), c.base())
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	if launch {
		link := c.link() + suffix
		if err := openDashboard(link); err != nil {
			fmt.Fprintln(w, "Open the link above in your browser to continue.")
		}
	}
	select {
	case <-ctx.Done():
		stopped, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err = server.Shutdown(stopped); err != nil {
			return server.Close()
		}
		return nil
	case err = <-done:
		return err
	}
}

func readControl(dir string) (control, error) {
	var c control
	data, err := os.ReadFile(filepath.Join(dir, "control.json"))
	if err != nil || json.Unmarshal(data, &c) != nil || c.Token == "" || c.Port < 1 || c.Port > 65535 {
		return c, errors.New("no gateway here. Run llmr start in another terminal with the same state directory")
	}
	return c, nil
}
