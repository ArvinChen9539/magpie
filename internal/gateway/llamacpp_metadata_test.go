package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func TestLlamaCppMetadataReachesModelLists(t *testing.T) {
	fresh(t)
	const modelID = "qwen4-35b-a3b-gsq-rco-iq3s"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/models" {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		io.WriteString(writer, `{"object":"list","data":[{"id":"`+modelID+`","owned_by":"llamacpp","architecture":{"input_modalities":["text","image","video"],"output_modalities":["text"]},"meta":{"n_ctx":73728,"n_ctx_train":1048576}}]}`)
	}))
	t.Cleanup(server.Close)
	preset, err := provider.FromPreset(provider.LlamaCppPreset)
	if err != nil {
		t.Fatal(err)
	}
	if err := preset.AtAddress(server.URL); err != nil {
		t.Fatal(err)
	}
	custom := provider.Provider{ID: "local-custom", Name: "Local custom", Key: "fixture", Responses: server.URL + "/v1"}
	for _, configured := range []provider.Provider{preset, custom} {
		if err := provider.Save(configured); err != nil {
			t.Fatal(err)
		}
		stored, err := provider.Find(configured.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stored.Fetch(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	handler := New().Handler()
	read := func(method, path, body string, result any) {
		t.Helper()
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.RemoteAddr = "127.0.0.1:50123"
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, recorder.Code, recorder.Body)
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}
	checkModel := func(ref string, window int, inputs []string) {
		t.Helper()
		var list struct {
			Data []struct {
				ID         string `json:"id"`
				Window     int    `json:"context_length"`
				Modalities struct {
					Input []string `json:"input"`
				} `json:"modalities"`
			} `json:"data"`
		}
		read(http.MethodGet, "/v1/models", "", &list)
		for _, model := range list.Data {
			if model.ID == ref {
				if model.Window != window || !slices.Equal(model.Modalities.Input, inputs) {
					t.Errorf("%s: got %d with %v, want %d with %v", ref, model.Window, model.Modalities.Input, window, inputs)
				}
				return
			}
		}
		t.Fatalf("%s missing from /v1/models", ref)
	}
	for _, id := range []string{preset.ID, custom.ID} {
		ref := id + "/" + modelID
		checkModel(ref, 73728, []string{"text", "image", "video"})
		var shown struct {
			Capabilities []string       `json:"capabilities"`
			ModelInfo    map[string]any `json:"model_info"`
		}
		read(http.MethodPost, "/api/show", `{"model":"`+ref+`"}`, &shown)
		if shown.ModelInfo["magpie.context_length"] != float64(73728) || !slices.Contains(shown.Capabilities, "vision") {
			t.Errorf("%s: /api/show returned %+v", ref, shown)
		}
	}
	window, vision := 32768, "off"
	ref := custom.ID + "/" + modelID
	if err := provider.SetModelSpec(ref, provider.SpecChange{Context: &window, Vision: &vision}); err != nil {
		t.Fatal(err)
	}
	checkModel(ref, window, []string{"text", "video"})
}

func TestBasaltRuntimeContextReachesModelLists(t *testing.T) {
	fresh(t)
	const modelID = "Qwen4-35B-A3B (MTP)"
	const ref = "basalt/" + modelID
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	known := fmt.Sprintf(`{"qwen":{"models":{%q:{"id":%q,"name":%q,"limit":{"context":1048576}}}}}`, modelID, modelID, modelID)
	if err := os.WriteFile(catalog.CachePath(), []byte(known), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	var runtimeWindow atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/models" {
			http.NotFound(writer, request)
			return
		}
		fmt.Fprintf(writer, `{"object":"list","data":[{"id":%q,"object":"model","owned_by":"basalt","source":"preset","status":{"value":"loaded"},"asleep":false,"meta":{"n_ctx":%d},"architecture":{"input_modalities":["text"],"output_modalities":["text"]}}]}`, modelID, runtimeWindow.Load())
	}))
	t.Cleanup(server.Close)
	if err := provider.Save(provider.Provider{ID: "basalt", Name: "Basalt", Key: "fixture", Chat: server.URL + "/v1", Catalog: "qwen"}); err != nil {
		t.Fatal(err)
	}
	stored, err := provider.Find("basalt")
	if err != nil {
		t.Fatal(err)
	}
	handler := New().Handler()
	read := func(path string, result any) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.RemoteAddr = "127.0.0.1:50123"
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, recorder.Code, recorder.Body)
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}
	type model struct {
		ID     string `json:"id"`
		Length int    `json:"context_length"`
		Window int    `json:"context_window"`
	}
	check := func(want int) {
		t.Helper()
		var list struct {
			Data []model `json:"data"`
		}
		var detail model
		read("/v1/models", &list)
		read("/v1/models/"+url.PathEscape(ref), &detail)
		index := slices.IndexFunc(list.Data, func(entry model) bool { return entry.ID == ref })
		expected := model{ID: ref, Length: want, Window: want}
		if index < 0 || list.Data[index] != expected || detail != expected {
			t.Fatalf("matching list index %d, model detail %+v, want %+v from both routes", index, detail, expected)
		}
	}
	for _, scenario := range []struct {
		listed int64
		want   int
	}{{0, 1048576}, {262144, 262144}, {131072, 131072}} {
		runtimeWindow.Store(scenario.listed)
		if _, err := stored.Fetch(context.Background()); err != nil {
			t.Fatal(err)
		}
		check(scenario.want)
	}
	manual := 65536
	if err := provider.SetModelSpec(ref, provider.SpecChange{Context: &manual}); err != nil {
		t.Fatal(err)
	}
	check(manual)
}
