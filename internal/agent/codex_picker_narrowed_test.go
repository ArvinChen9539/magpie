package agent

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Through magpie, Codex lists the ChatGPT account's models the user left in
// its list on the Agents page, and magpie's picker for it offers those
// alone, the one each field is set to kept: it offered every one via magpie
// while Codex's /model and the Codex app showed three (n1ght-ow, #9219).
// Straight to OpenAI, Codex lists them all, and so does the picker.
func TestCodexPickerFollowsItsList(t *testing.T) {
	claims := func(m map[string]any) string {
		b, _ := json.Marshal(m)
		return "h." + base64.RawURLEncoding.EncodeToString(b) + ".s"
	}
	me, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{
		"id_token":      claims(map[string]any{"email": "me@example.com"}),
		"access_token":  claims(map[string]any{"exp": time.Now().Add(time.Hour).Unix()}),
		"refresh_token": "r", "account_id": "acct-1"}})
	home, _ := codexHome(t, string(me), "model = \"gpt-a\"\n")
	cfg := filepath.Join(home, ".codex", "config.toml")
	os.WriteFile(filepath.Join(home, ".codex", "models_cache.json"), []byte(`{"models":[
		{"slug":"gpt-a","display_name":"A","priority":1},
		{"slug":"gpt-b","display_name":"B","priority":2},
		{"slug":"gpt-c","display_name":"C","priority":3},
		{"slug":"gpt-d","display_name":"D","priority":4}]}`), 0o644)
	if err := provider.Save(provider.Provider{ID: "codex", Models: []string{"gpt-a", "gpt-b", "gpt-c", "gpt-d"}}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, e := range provider.Catalog() {
		if a := e.Provider.Account; e.Group == "" && a != nil && a.Agent == "codex" {
			ids[e.Model] = e.ID
		}
	}
	if len(ids) != 4 {
		t.Fatalf("the account's models in magpie's catalog: %v", ids)
	}
	own := func(f string) []string {
		var out []string
		for _, fl := range codex(home).Fields {
			if fl.Key != f {
				continue
			}
			for _, o := range fl.Options(nil) {
				m := o.Value
				if c := codexOwnOf(o.Value); c != "" {
					m = c
				}
				if strings.HasPrefix(m, "gpt-") && !slices.Contains(out, m) {
					out = append(out, m)
				}
			}
		}
		slices.Sort(out)
		return out
	}
	routed := "model = \"gpt-a\"\nopenai_base_url = \"" + codexGatewayURL() + "\"\n"

	// shown only the models picked for it: gpt-b and gpt-c. gpt-a, the one
	// Codex is set to, stays in its model field, and only there
	if err := provider.SetOnlyPicked("codex", true); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetPickedModels("codex", []string{ids["gpt-b"], ids["gpt-c"]}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(cfg, []byte(routed), 0o644)
	if got := own("model"); !slices.Equal(got, []string{"gpt-a", "gpt-b", "gpt-c"}) {
		t.Errorf("only picked, routed: model offers %v", got)
	}
	if got := own("subagent"); !slices.Equal(got, []string{"gpt-b", "gpt-c"}) {
		t.Errorf("only picked, routed: subagent offers %v", got)
	}
	// with magpie Codex's provider, its catalog the same
	os.WriteFile(cfg, []byte("model = \"gpt-a\"\nmodel_provider = \"magpie\"\n"), 0o644)
	if got := own("model"); !slices.Equal(got, []string{"gpt-a", "gpt-b", "gpt-c"}) {
		t.Errorf("only picked, magpie the provider: model offers %v", got)
	}
	// straight to OpenAI, Codex lists every one of the account's
	os.WriteFile(cfg, []byte("model = \"gpt-a\"\n"), 0o644)
	if got := own("model"); !slices.Equal(got, []string{"gpt-a", "gpt-b", "gpt-c", "gpt-d"}) {
		t.Errorf("only picked, not routed: model offers %v", got)
	}

	// one taken out of its list (HiddenModels)
	if err := provider.SetOnlyPicked("codex", false); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetHiddenModels("codex", []string{ids["gpt-d"]}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(cfg, []byte(routed), 0o644)
	if got := own("model"); !slices.Equal(got, []string{"gpt-a", "gpt-b", "gpt-c"}) {
		t.Errorf("gpt-d hidden, routed: model offers %v", got)
	}

	// nothing narrowed: every one
	if err := provider.SetHiddenModels("codex", nil); err != nil {
		t.Fatal(err)
	}
	if got := own("model"); !slices.Equal(got, []string{"gpt-a", "gpt-b", "gpt-c", "gpt-d"}) {
		t.Errorf("not narrowed, routed: model offers %v", got)
	}

	t.Run("WSL stops and resumes", func(t *testing.T) {
		if err := provider.SetHiddenModels("codex", []string{ids["gpt-a"], ids["gpt-c"], ids["gpt-d"]}); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		path := filepath.Join(root, "home", "fixture", ".codex", "config.toml")
		peerRoot := t.TempDir()
		peerPath := filepath.Join(peerRoot, "home", "fixture", ".codex", "config.toml")
		const native = "model = \"gpt-a\"\n[agents]\ndefault_subagent_model = \"gpt-c\"\n[memories]\nextract_model = \"gpt-c\"\nconsolidation_model = \"gpt-c\"\n"
		const probe = "home:/home/fixture\ndir:.codex\n"
		asked, opened := fakeWSL(t, "Fixture\nPeer\n", "Fixture\nPeer\n", map[string]string{"Fixture": probe, "Peer": probe}, map[string]string{"Fixture": root, "Peer": peerRoot})
		options := func(agent *Agent, field string) []string {
			t.Helper()
			var out []string
			for _, choice := range agent.Field(field).Options(nil) {
				model := choice.Value
				if bare := codexOwnOf(model); bare != "" {
					model = bare
				}
				if strings.HasPrefix(model, "gpt-") && !slices.Contains(out, model) {
					out = append(out, model)
				}
			}
			slices.Sort(out)
			return out
		}
		file(t, path, "model_provider = \"magpie\"\n"+native)
		file(t, peerPath, strings.Replace(native, "gpt-a", "gpt-d", 1))
		distros := wslDistros()
		if len(distros) != 2 || distros[0].Name != "Fixture" || distros[1].Name != "Peer" {
			t.Fatalf("unexpected distros: %+v", distros)
		}
		running, peer := distros[0], distros[1]
		live := wslCodex(running)
		live.Values()
		wslCodex(peer).Values()
		wslSave()
		file(t, path, "broken = [\n")
		live.Field("model").Options(nil)
		wslSave()
		setRunning := func(on bool) {
			wsl.Lock()
			wsl.running[running.Name] = on
			wsl.Unlock()
		}
		stopped := running
		stopped.Running = false
		peer.Running = false
		setRunning(false)
		wsl.Lock()
		wsl.running[peer.Name] = false
		wsl.seen = nil
		wslLoadLocked()
		wsl.Unlock()
		*asked, *opened = nil, nil
		for _, target := range []*Agent{wslCodex(stopped), live} {
			for field, want := range map[string][]string{"model": {"gpt-a", "gpt-b"}, "subagent": {"gpt-b", "gpt-c"}, "memories": {"gpt-b", "gpt-c"}} {
				if got := options(target, field); !slices.Equal(got, want) {
					t.Errorf("stopped %s options = %v, want %v", field, got, want)
				}
			}
		}
		peerAgent := wslCodex(peer)
		if got := peerAgent.Field("model").Get(); got != "gpt-d" {
			t.Errorf("peer's cached model = %q, want gpt-d", got)
		}
		if got := options(peerAgent, "model"); !slices.Equal(got, []string{"gpt-a", "gpt-b", "gpt-c", "gpt-d"}) {
			t.Errorf("direct peer offered %v", got)
		}
		if len(*asked) != 0 || len(*opened) != 0 {
			t.Fatalf("stopped picker asked %v or opened %v", *asked, *opened)
		}
		file(t, path, native)
		setRunning(true)
		live.Values()
		setRunning(false)
		if got := options(wslCodex(stopped), "model"); !slices.Equal(got, []string{"gpt-a", "gpt-b", "gpt-c", "gpt-d"}) {
			t.Errorf("direct Codex after stopping offered %v", got)
		}
	})
}
