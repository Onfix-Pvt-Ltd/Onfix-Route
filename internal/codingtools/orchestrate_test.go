package codingtools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
)

func TestAgentCommands(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "Program Files", "LLMR", "llmr.exe")
	pipeName := "0123456789abcdef0123456789abcdef"
	p := pairSession{codex: command{path: "codex.exe"}, claude: command{path: "claude.exe"}}
	for _, name := range []string{"codex", "claude"} {
		t.Run(name, func(t *testing.T) {
			c, args, err := p.agentCommand(name, executable, pipeName)
			if err != nil || c.path != name+".exe" || args[len(args)-2] != "--" || args[len(args)-1] != turnPrompt {
				t.Fatalf("unexpected interactive launch %v %v %v", c, args, err)
			}
			for _, forbidden := range []string{"exec", "-p", "--print", "--trust", "--dangerously-skip-permissions", "--dangerously-bypass-approvals-and-sandbox", "--allow-account-switch", "--strict-mcp-config", "--bare"} {
				for _, arg := range args {
					if arg == forbidden {
						t.Fatalf("unexpected mode %q", arg)
					}
				}
			}
			if name == "codex" {
				var cfg struct {
					Servers map[string]struct {
						Command           string
						Args              []string
						EnvVars           []string `toml:"env_vars"`
						Env               map[string]string
						Enabled, Required bool
					} `toml:"mcp_servers"`
				}
				for _, arg := range args {
					if strings.HasPrefix(arg, "mcp_servers.") {
						if err := toml.Unmarshal([]byte(arg), &cfg); err != nil {
							t.Fatal(err)
						}
					}
				}
				s := cfg.Servers["llmr_turn"]
				if len(cfg.Servers) != 1 || s.Command != executable || !s.Enabled || !s.Required || !reflect.DeepEqual(s.Args, []string{"agent-bridge", pipeName}) || len(s.EnvVars) != 0 || len(s.Env) != 0 {
					t.Fatalf("invalid Codex bridge %+v", s)
				}
				if !strings.Contains(strings.Join(args, " "), `forced_login_method="chatgpt" -c model_provider="openai" --ask-for-approval on-request`) {
					t.Fatal("missing Codex account or permission controls")
				}
			} else {
				var cfg struct {
					Servers map[string]struct {
						Command, Type string
						Args          []string
						Env           map[string]string
						AlwaysLoad    bool
					} `json:"mcpServers"`
				}
				for i, arg := range args {
					if arg == "--mcp-config" {
						if err := json.Unmarshal([]byte(args[i+1]), &cfg); err != nil {
							t.Fatal(err)
						}
					}
				}
				s := cfg.Servers["llmr_turn"]
				if len(cfg.Servers) != 1 || s.Command != executable || s.Type != "stdio" || !s.AlwaysLoad || !reflect.DeepEqual(s.Args, []string{"agent-bridge", pipeName}) || len(s.Env) != 0 {
					t.Fatalf("invalid Claude bridge %+v", s)
				}
				if !strings.Contains(strings.Join(args, " "), `--setting-sources user --permission-mode manual --settings {"forceLoginMethod":"claudeai"}`) {
					t.Fatal("missing Claude account or permission controls")
				}
			}
		})
	}
	if _, _, err := p.agentCommand("codex", "relative.exe", pipeName); err == nil {
		t.Fatal("relative bridge executable allowed")
	}
	if _, _, err := p.agentCommand("codex", executable, ""); err == nil {
		t.Fatal("missing bootstrap pipe allowed")
	}
	p.codex.prefix = []string{"codex.js"}
	p.claude.prefix = []string{"cli.js"}
	for _, tool := range []string{"codex", "claude"} {
		if _, _, err := p.agentCommand(tool, executable, pipeName); err == nil || !strings.Contains(err.Error(), "native") {
			t.Fatalf("wrapper unexpectedly accepted: %s, %v", tool, err)
		}
	}
}

func TestAgentEnv(t *testing.T) {
	base := []string{"HOME=test", "term=dumb", "ColorTerm=no", "llmr_turn_endpoint=old", "LLMR_TURN_SECRET=old", "PATH=system"}
	want := []string{"HOME=test", "PATH=system", "TERM=xterm-256color", "COLORTERM=truecolor"}
	if got := agentEnv(base); !reflect.DeepEqual(got, want) {
		t.Fatalf("invalid turn environment %v", got)
	}
}

func TestAgentAccountsBlocksBeforeProbe(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".claude"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"apiKeyHelper":"unsafe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p := pairSession{home: home, project: project, claude: command{path: "claude"}, codex: command{path: "codex"},
		run: func(context.Context, command, []string, string, []string) (string, string, bool) {
			t.Error("billing-blocked project invoked a CLI")
			return "", "", false
		}}
	if _, err := p.agentAccounts(context.Background(), func() bool { return true }); err == nil || err.Error() != checkClaude {
		t.Fatalf("expected billing block, got %v", err)
	}
}

func TestAgentAccountsRejectsAPI(t *testing.T) {
	p := pairSession{home: t.TempDir(), project: t.TempDir(), claude: command{path: "claude"}, codex: command{path: "codex"},
		run: func(_ context.Context, c command, args []string, _ string, _ []string) (string, string, bool) {
			switch c.path {
			case "claude":
				if !reflect.DeepEqual(args, []string{"auth", "status", "--json"}) {
					t.Error("unexpected Claude probe")
				}
				return `{"loggedIn":true,"authMethod":"claude.ai","apiKeySource":"none","subscriptionType":"max"}`, "", true
			case "codex":
				if !reflect.DeepEqual(args, []string{"login", "status"}) {
					t.Error("unexpected Codex probe")
				}
				return "Logged in using an API key", "", true
			}
			t.Error("unexpected tool")
			return "", "", false
		}}
	if _, err := p.agentAccounts(context.Background(), func() bool { return true }); err == nil || !strings.Contains(err.Error(), "Codex is using an API key") {
		t.Fatalf("expected account rejection, got %v", err)
	}
}

func TestAgentServerBlock(t *testing.T) {
	p := pairSession{home: t.TempDir(), project: t.TempDir()}
	config := filepath.Join(p.project, ".codex", "config.toml")
	if err := os.Mkdir(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"my_integration", "llmr_turn", "LLMR_TURN"} {
		if err := os.WriteFile(config, []byte("[mcp_servers."+name+"]\ncommand=\"fixture\"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		block := p.agentServerBlock()
		if (name == "my_integration") != (block == "") {
			t.Fatalf("incorrect reservation check: %q %q", name, block)
		}
	}
}

func TestAwaitAgentTurn(t *testing.T) {
	for _, scenario := range []string{"result", "cancel", "disconnect", "invalid", "exit"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			input := make(chan NativeInput, 1)
			pickup := make(chan struct{})
			results := make(chan string, 1)
			stopped := make(chan struct{})
			var valid atomic.Bool
			valid.Store(true)
			count := 0
			stream := NativeIO{Input: input}
			failed := errors.New("native fixture exited")
			result, err := awaitAgentTurn(ctx, valid.Load, stream, func() { count++ }, pickup, results,
				func(runCtx context.Context, native NativeIO) error {
					defer close(stopped)
					switch scenario {
					case "result":
						input <- NativeInput{Data: "native permission answer"}
						select {
						case got := <-native.Input:
							if got.Data != "native permission answer" {
								t.Error("input did not reach the selected console")
							}
						case <-runCtx.Done():
							return runCtx.Err()
						}
						close(pickup)
						results <- "valid bounded summary"
					case "cancel":
						cancel()
					case "disconnect":
						close(input)
					case "invalid":
						valid.Store(false)
						close(pickup)
						results <- "invalid project summary"
					case "exit":
						return failed
					}
					<-runCtx.Done()
					return runCtx.Err()
				})
			select {
			case <-stopped:
			default:
				t.Fatal("native turn returned before joining process")
			}
			if scenario == "result" {
				if err != nil || result != "valid bounded summary" || count != 1 {
					t.Fatalf("expected a single accepted result and pickup, got %q %v %d", result, err, count)
				}
			} else if result != "" || err == nil {
				t.Fatalf("accepted failed native turn: %q %v", result, err)
			}
			if scenario == "exit" && !errors.Is(err, failed) {
				t.Fatalf("unexpected failure: %v", err)
			}
		})
	}
}
