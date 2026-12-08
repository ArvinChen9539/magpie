package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/testenv"
)

func TestContextPublicationAfterExternalFetch(t *testing.T) {
	const providerID = "my-local"
	const modelID = "qwen4-35b-a3b-compact"
	const child = "MAGPIE_TEST_CONTEXT_PUBLICATION_FETCH"
	if os.Getenv(child) != "" {
		p, err := Find(providerID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Fetch(t.Context()); err != nil {
			t.Fatal(err)
		}
		return
	}
	isolate(t)
	dir := t.TempDir()
	testenv.SetHome(t, dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	var window atomic.Int64
	window.Store(196608)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"object":"list","data":[{"id":%q,"context_length":%d}]}`, modelID, window.Load())
	}))
	defer upstream.Close()
	p := Provider{ID: providerID, Name: "Local Model", Chat: upstream.URL + "/v1", Key: "fixture", Models: []string{modelID}, Contexts: map[string]int{"*": 192000}}
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.Contexts["*"] = 256000
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		defer Hold()()
		defer filememo.Hold()()
		for _, entry := range Catalog() {
			if entry.ID == providerID+"/"+modelID {
				if entry.Context != want {
					t.Fatalf("published context = %d, want %d", entry.Context, want)
				}
				return
			}
		}
		t.Fatal("model missing from published catalog")
	}
	check(196608)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() {
		t.Helper()
		cmd := proc.CommandContext(t.Context(), exe, "-test.run=^TestContextPublicationAfterExternalFetch$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("refresh in another process: %v\n%s", err, out)
		}
	}
	before, _ := os.Stat(catalog.LiveRevisionPath())
	refresh()
	after, _ := os.Stat(catalog.LiveRevisionPath())
	if before != nil && after != nil && !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("a fetch of the same model metadata moved its revision")
	}
	window.Store(262144)
	refresh()
	check(256000)
}
