package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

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
