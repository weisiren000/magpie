package gui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// Codex's own multi_agent_v2 on in the config magpie routes is what the
// Settings row's notice is for (#141): with Codex connected and CodexAgentsV1
// on, the answer says so and leaves the key alone; off has nothing of the
// setting's to say. magpie writes nothing here — the user turns the key off.
func TestCodexAgentsV1SettingNotice(t *testing.T) {
	h := tempHome(t)
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	t.Setenv("CODEX_HOME", filepath.Join(h, ".codex"))
	os.MkdirAll(filepath.Join(h, ".codex"), 0o755)
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
	cfg := filepath.Join(h, ".codex", "config.toml")
	if err := os.WriteFile(cfg, []byte("model = \"gpt-5.5\"\n\n[features]\nmulti_agent_v2 = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	// process-wide and must go back even when the test fails
	was := settings.Load().CodexAgentsV1
	t.Cleanup(func() {
		s := settings.Load()
		s.CodexAgentsV1 = was
		if err := settings.Save(s); err != nil {
			t.Errorf("restoring settings.CodexAgentsV1: %v", err)
		}
	})
	srv := Handler(nil, nil)
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// connect Codex so the config magpie routes is the one with the key
	if code, out := call("POST", "/api/agents/connect/codex", "{}"); code != 200 {
		t.Fatalf("connect: %d %v", code, out)
	}
	if b, _ := os.ReadFile(cfg); !strings.Contains(string(b), "multi_agent_v2 = true") {
		t.Fatalf("the connect lost the key:\n%s", b)
	}

	code, out := call("POST", "/api/settings/codex-agents-v1", `{"on":true}`)
	if code != 200 || out["codexAgentsV1"] != true || !settings.Load().CodexAgentsV1 {
		t.Fatalf("on: %d %v", code, out["codexAgentsV1"])
	}
	if n, _ := out["notice"].(string); !strings.Contains(n, "multi_agent_v2") {
		t.Fatalf("no notice that Codex's own V2 wins: %q", n)
	}
	if b, _ := os.ReadFile(cfg); !strings.Contains(string(b), "multi_agent_v2 = true") || strings.Contains(string(b), "multi_agent_v2 = false") {
		t.Fatalf("magpie wrote the key:\n%s", b)
	}

	code, out = call("POST", "/api/settings/codex-agents-v1", `{"on":false}`)
	if code != 200 || settings.Load().CodexAgentsV1 {
		t.Fatalf("off: %d %v", code, settings.Load().CodexAgentsV1)
	}
	if n, _ := out["notice"].(string); strings.Contains(n, "multi_agent_v2") {
		t.Fatalf("off notice about the setting: %q", n)
	}
}

// The settings response must mean the next new chat can read the choice.
// Exercise the actual handler and config file together, including failures.
func TestCodexSubagentWindowSetting(t *testing.T) {
	h := tempHome(t)
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	dir := filepath.Join(h, ".codex")
	t.Setenv("CODEX_HOME", dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte("[agents]\nmax_threads = 6\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"lead", "long"}}); err != nil {
		t.Fatal(err)
	}
	srv := Handler(nil, nil)
	call := func(path, body string, want int) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if rec.Code != want {
			t.Fatalf("%s %s: got %d, want %d", path, body, rec.Code, want)
		}
	}
	call("/api/set", `{"agent":"codex","field":"model","value":"relay/lead"}`, 200)
	call("/api/set", `{"agent":"codex","field":"subagent_model","value":"relay/long"}`, 200)
	if err := settings.Edit(func(s *settings.Settings) error { s.CodexAgentsV1 = true; return nil }); err != nil {
		t.Fatal(err)
	}
	const route = "/api/settings/codex-subagent-window"
	call(route, `{"on":true}`, 200)
	for _, body := range []string{`{}`, `{"on":null}`, `{"on":"false"}`} {
		call(route, body, 400)
	}
	b, err := os.ReadFile(cfg)
	if err != nil || !settings.Load().CodexSubagentWindow || !strings.Contains(string(b), `default_subagent_model = "relay/long"`) {
		t.Fatalf("on: %v\n%s", err, b)
	}
	call(route, `{"on":false}`, 200)
	b, err = os.ReadFile(cfg)
	if err != nil || settings.Load().CodexSubagentWindow || strings.Contains(string(b), "default_subagent_model") || !strings.Contains(string(b), "max_threads = 6") {
		t.Fatalf("off: %v\n%s", err, b)
	}
	// Fail after the preference was saved. A directory in the catalog's
	// place makes the write fail even as root, unlike a read-only file.
	catalog := filepath.Join(dir, "magpie-models.json")
	if err := os.Rename(catalog, catalog+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(catalog, 0o700); err != nil {
		t.Fatal(err)
	}
	call(route, `{"on":true}`, 400)
	if after, err := os.ReadFile(cfg); err != nil || string(after) != string(b) || settings.Load().CodexSubagentWindow {
		t.Fatalf("catalog failure changed the window: %v\n%s", err, after)
	}
	const bad = "[agents]\nmax_threads = ["
	if err := os.WriteFile(cfg, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	call(route, `{"on":true}`, 400)
	if b, err := os.ReadFile(cfg); err != nil || string(b) != bad || settings.Load().CodexSubagentWindow {
		t.Fatalf("unreadable config changed: %v\n%s", err, b)
	}
}
