package provider

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/codexcat"
)

func TestCodexGroupToolsFollowAdmittedMembers(t *testing.T) {
	home := signIn(t)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	writeFile(t, catalog.CodexModelsCache(), map[string]any{"models": []any{
		map[string]any{"slug": "gpt-6.2-astra", "display_name": "GPT-6.2 Astra", "visibility": "list",
			"experimental_supported_tools": []string{"clock", "request_user_input_async"}},
	}})
	const base = "http://127.0.0.1:1/v1"
	for _, p := range []Provider{
		{ID: "relay", Chat: base, Responses: base, Key: "test", Models: []string{"gpt-6.2-sol"}},
		{ID: "office", Preset: RemoteMagpiePreset, Chat: base, Key: "sk-magpie-test", Models: []string{"codex/gpt-6.2-sol"}},
		{ID: "plain", Chat: base, Key: "test"},
	} {
		if err := Save(p); err != nil {
			t.Fatal(err)
		}
	}
	for id, model := range map[string]catalog.Model{
		"relay":  {ID: "gpt-6.2-sol", Codex: json.RawMessage(`{"slug":"gpt-6.2-sol","base_instructions":"Relay instructions","shell_type":"shell_command","supported_reasoning_levels":[],"experimental_supported_tools":["request_user_input_async","clock"]}`)},
		"office": {ID: "codex/gpt-6.2-sol", Codex: json.RawMessage(`{"slug":"codex/gpt-6.2-sol","base_instructions":"Remote instructions","shell_type":"shell_command","supported_reasoning_levels":[],"experimental_supported_tools":["request_user_input_async","literature_search_query"]}`)},
	} {
		if err := catalog.SaveLive(id, base, []catalog.Model{model}); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []Group{
		{Name: "Inner", Members: []string{"office/codex/gpt-6.2-sol"}},
		{Name: "Known", Members: []string{"relay/gpt-6.2-sol", "group/inner", "plain/gpt-6.2-sol"}, Off: []string{"plain/gpt-6.2-sol"}},
		{Name: "Unknown", Members: []string{"group/known", "plain/gpt-6.2-sol"}},
		{Name: "Manual", Members: []string{"group/known", "plain/gpt-6.2-sol"}, Routing: Manual},
		{Name: "Native", Members: []string{"group/known", "codex/gpt-6.2-astra"}},
	} {
		if err := SaveGroup(g); err != nil {
			t.Fatal(err)
		}
	}

	shown, _ := CatalogFor("codex")
	groupsOnly := slices.DeleteFunc(slices.Clone(shown), func(e Entry) bool { return e.Group == "" })
	for label, models := range map[string][]catalog.Model{
		"appended catalog":        CodexListed(),
		"groups-only API catalog": CodexCatalog(groupsOnly),
	} {
		var got struct {
			Models []struct {
				Slug         string   `json:"slug"`
				Instructions string   `json:"base_instructions"`
				Tools        []string `json:"experimental_supported_tools"`
			} `json:"models"`
		}
		if err := json.Unmarshal(codexcat.Catalog(models), &got); err != nil {
			t.Fatal(err)
		}
		want := map[string][]string{
			"group/known":   {"request_user_input_async"},
			"group/unknown": {},
			"group/manual":  {"request_user_input_async"},
			"group/inner":   {"request_user_input_async", "literature_search_query"},
			"group/native":  {"request_user_input_async"},
		}
		if label == "appended catalog" {
			want["relay/gpt-6.2-sol"] = []string{"request_user_input_async", "clock"}
			want["office/codex/gpt-6.2-sol"] = []string{"request_user_input_async", "literature_search_query"}
		}
		for _, row := range got.Models {
			if tools, ok := want[row.Slug]; ok {
				if row.Tools == nil || !slices.Equal(row.Tools, tools) {
					t.Errorf("%s %s tools = %v, want %v", label, row.Slug, row.Tools, tools)
				}
				if IsGroupRef(row.Slug) && row.Instructions != codexcat.Prompt {
					t.Errorf("%s %s lost the generic group instructions", label, row.Slug)
				}
				delete(want, row.Slug)
			}
		}
		if len(want) > 0 {
			t.Errorf("%s missing groups %v", label, want)
		}
	}
}
