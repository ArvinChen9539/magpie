package codexcat

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

func TestGroupToolsFollowExactCodexCacheAndRefreshTag(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	models := []catalog.Model{{ID: "group/sol", Name: "Sol group", CodexToolMembers: []catalog.CodexToolSource{
		{CacheSlug: "gpt-6.2-sol"},
		{Tools: []string{"request_user_input_async", "literature_search_query"}},
	}}}
	writeCache := func(raw string) {
		t.Helper()
		if err := os.WriteFile(catalog.CodexModelsCache(), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(body []byte, want []string) {
		t.Helper()
		var got struct {
			Models []struct {
				Tools []string `json:"experimental_supported_tools"`
			} `json:"models"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Models) != 1 || got.Models[0].Tools == nil || !slices.Equal(got.Models[0].Tools, want) {
			t.Fatalf("catalog tools = %+v, want %v", got.Models, want)
		}
	}

	writeCache(`{"models":[{"slug":"gpt-6.2-sol","experimental_supported_tools":["request_user_input_async","clock","request_user_input_async"]}]}`)
	before := Catalog(models)
	check(before, []string{"request_user_input_async"})
	tag := Tag(models)
	writeCache(`{"models":[{"slug":"gpt-6.2-sol-preview","experimental_supported_tools":["request_user_input_async"]}]}`)
	check(Keep(before, Catalog(models)), []string{})
	if Tag(models) == tag {
		t.Fatal("tag did not change after the group lost the shared tool")
	}
	writeCache(`{"models":[{"slug":"gpt-6.2-sol","experimental_supported_tools":["request_user_input_async",42]}]}`)
	check(Catalog(models), []string{})
}
