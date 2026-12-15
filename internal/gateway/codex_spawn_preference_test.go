package gateway

import (
	"bytes"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// #10232: the lead has to name the model before the child sends a request.
// A gateway rewrite alone leaves the child on the inherited window.
func TestSpawnAgentSuggestsFixedModel(t *testing.T) {
	f := &fake{t: t, reply: sse(`data: {"type":"response.created","response":{"id":"r1"}}`,
		`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":9,"output_tokens":2}}}`)}
	up := setup(t, provider.Responses, f)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Responses: up.URL + "/v1", Models: []string{"m1", "long"}}); err != nil {
		t.Fatal(err)
	}
	pick := func(id string) {
		t.Helper()
		if err := provider.SetCodexSubagentModel(id); err != nil {
			t.Fatal(err)
		}
	}
	// Codex 0.177.4 can send the parameter without a list in the description.
	const tool = `{"type":"function","name":"spawn_agent","description":"Spawn a sub-agent.","parameters":{"type":"object","properties":{"model":{"type":"string"}}}}`
	const body = `{"model":"fake/m1","input":[{"role":"user","content":"Review"}],"tools":[{"type":"namespace","name":"multi_agent_v1","tools":[` + tool + `]}],"stream":true}`
	const hint = "`model` to `fake/long`"
	r := httptest.NewRequest("POST", "/v1/responses", nil)
	pick("fake/long")
	if got := spawnAgentModels(r, []byte(body), "fake/m1", false); string(got) != body {
		t.Fatal("any-model mode is off")
	}
	if err := provider.SetCodexAgentsV1(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { provider.SetCodexAgentsV1(false) })
	for _, file := range []string{"codex-0.162.0.json", "codex-0.169.0-lite-tool-search.json", "codex-0.169.0-model-catalog.json", "codex-0.169.0-v2-lite.json"} {
		b, err := os.ReadFile("testdata/workdir/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, native := range []bool{false, true} {
			got := spawnAgentModels(r, b, "fake/m1", native)
			want := !strings.Contains(file, "v2")
			if strings.Contains(searchedSpawnDescription(t, got), hint) != want || !bytes.Equal(got, spawnAgentModels(r, got, "fake/m1", native)) {
				t.Errorf("%s native=%v: want hint=%v and a stable second pass", file, native, want)
			}
		}
	}
	for _, req := range []string{body, strings.Replace(body, "multi_agent_v1", "collaboration", 1), strings.Replace(body, `"model":{"type"`, `"other":{"type"`, 1)} {
		got := spawnAgentModels(r, []byte(req), "fake/m1", false)
		if strings.Contains(string(got), hint) != (req == body) {
			t.Errorf("unexpected suggestion in %s", got)
		}
	}
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	req.Header.Set("User-Agent", "codex_cli_rs/0.177.4")
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("lead upstream: status %d", rec.Code)
	}
	if desc := spawnDescription(t, f.got); !strings.Contains(desc, hint) {
		t.Errorf("lead upstream: description %q", desc)
	}
	limited := r.WithContext(access.WithIdentity(r.Context(), access.Identity{KeyID: "fixture", Models: []string{"fake/m1"}}))
	for _, native := range []bool{false, true} {
		if got := spawnAgentModels(limited, []byte(body), "fake/m1", native); string(got) != body {
			t.Errorf("suggested a model outside the caller's catalog: %s", got)
		}
	}
	listed := strings.Replace(body, "Spawn a sub-agent.", "Available model overrides\\n- `fake/m1`\\n- `fake/long`", 1)
	if got := spawnAgentModels(r, []byte(listed), "fake/m1", false); !strings.Contains(spawnDescription(t, got), hint) {
		t.Error("a model already on the short list still needs the suggestion")
	}
	if err := provider.DisableModels("fake/long"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"fake/long", "", provider.CodexSubagentLead, "group/team", "auto/long", "fake/missing"} {
		pick(id)
		if got := spawnAgentModels(r, []byte(body), "fake/m1", false); string(got) != body {
			t.Errorf("%q changed the lead's tools: %s", id, got)
		}
	}
}
