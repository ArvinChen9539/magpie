package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func openClawCLIHome(t *testing.T) string {
	t.Helper()
	cliHome(t)
	for _, key := range []string{"OPENCLAW_CONFIG_PATH", "OPENCLAW_STATE_DIR", "OPENCLAW_PROFILE", "OPENCLAW_HOME"} {
		t.Setenv(key, "")
	}
	return writeHomeFile(t, ".openclaw/openclaw.json", `{"agents":{"defaults":{"model":{"primary":"anthropic/claude-sonnet"}}}}`)
}

func TestOpenClawCLIReselectKeepsProvider(t *testing.T) {
	path := openClawCLIHome(t)
	const config = `{"agents":{"defaults":{"model":{"primary":"a/only-a","fallbacks":["anthropic/claude-sonnet"]}}},"models":{"providers":{"magpie":{"baseUrl":"http://127.0.0.1:1/v1","api":"openai-completions","apiKey":"magpie-openclaw","models":[{"id":"a/only-a","name":"a/only-a"}]}}}}`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := printed(t, func() error { return run([]string{"openclaw", "a/only-a"}) })
	if err != nil || !strings.Contains(out, "a/only-a (unchanged)") {
		t.Fatalf("reselected OpenClaw model: %s, %v", out, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != config {
		t.Fatalf("an unchanged selection modified openclaw.json: %s (%v)", got, err)
	}
}

func TestSyncCLIUpdatesOpenClawFromAnAlreadyCurrentCatalog(t *testing.T) {
	path := openClawCLIHome(t)
	if out, err := printed(t, func() error { return run([]string{"openclaw", "a/only-a"}) }); err != nil {
		t.Fatalf("setting OpenClaw model: %s, %v", out, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/catalog" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"fixture":{"id":"fixture","name":"Fixture","models":{"fixture-model":{"id":"fixture-model","name":"Fixture model"}}}}`))
	}))
	t.Cleanup(server.Close)
	t.Cleanup(catalog.KeepFreshForTest(server.URL + "/catalog"))
	if err := catalog.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "new", Name: "New", Key: "fixture", Chat: "http://127.0.0.1:1/v1", Models: []string{"new-model"}}); err != nil {
		t.Fatal(err)
	}
	const providerPath = "models.providers.magpie"
	const modelPath = "agents.defaults.model.primary"
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(before, providerPath+`.models.#(id=="new/new-model")`).Exists() || gjson.GetBytes(before, modelPath).String() != "magpie/a/only-a" {
		t.Fatalf("fixture should be connected with a stale model list: %s", before)
	}
	if out, err := printed(t, func() error { return run([]string{"sync"}) }); err != nil {
		t.Fatalf("sync: %s, %v", out, err)
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !gjson.GetBytes(updated, providerPath+`.models.#(id=="new/new-model")`).Exists() {
		t.Fatalf("sync left OpenClaw's model list stale: %s", updated)
	}
	for _, key := range []string{modelPath, providerPath + ".baseUrl", providerPath + ".apiKey", providerPath + ".api"} {
		if gjson.GetBytes(updated, key).Raw != gjson.GetBytes(before, key).Raw {
			t.Errorf("sync modified OpenClaw's %s", key)
		}
	}
	if out, err := printed(t, func() error { return run([]string{"sync"}) }); err != nil {
		t.Fatalf("second sync: %s, %v", out, err)
	}
	if again, err := os.ReadFile(path); err != nil || string(again) != string(updated) {
		t.Fatalf("the second sync changed OpenClaw's config: %s (%v)", again, err)
	}
}
