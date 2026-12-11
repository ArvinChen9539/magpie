package catalog

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
)

func TestFetchLlamaCppMetadata(t *testing.T) {
	for _, test := range []struct {
		name, fields string
		context      int
		inputs       []string
		image        *bool
	}{
		{"loaded", `"owned_by":"llamacpp","meta":{"n_ctx":73728,"n_ctx_train":1048576},"architecture":{"input_modalities":["text","image","video"],"output_modalities":["text"]}`, 73728, []string{"text", "image", "video"}, imageInputOf(true)},
		{"unloaded", `"owned_by":"llamacpp","architecture":{"input_modalities":["text"],"output_modalities":["text"]}`, 0, []string{"text"}, imageInputOf(false)},
		{"standard fields", `"owned_by":"llamacpp","context_length":8192,"meta":{"n_ctx":73728},"modalities":{"input":[]},"architecture":{"input_modalities":["text","image"]}`, 8192, []string{}, imageInputOf(false)},
		{"explicit image flag", `"owned_by":"llamacpp","supports_images":false,"architecture":{"input_modalities":["text","image"]}`, 0, nil, imageInputOf(false)},
		{"training size only", `"owned_by":"llamacpp","meta":{"n_ctx_train":1048576}`, 0, nil, nil},
		{"fractional size", `"owned_by":"llamacpp","meta":{"n_ctx":73728.5}`, 0, nil, nil},
		{"malformed fields", `"owned_by":"llamacpp","meta":"bad","architecture":{"input_modalities":"image"}`, 0, nil, nil},
		{"other server", `"owned_by":"other","meta":{"n_ctx":73728},"architecture":{"input_modalities":["image"]}`, 73728, nil, nil},
		{"no owner", `"meta":{"n_ctx":262144}`, 262144, nil, nil},
		{"odd owner", `"owned_by":["llamacpp"],"meta":{"n_ctx":73728}`, 73728, nil, nil},
		{"nonpositive size", `"owned_by":"basalt","meta":{"n_ctx":-1}`, 0, nil, nil},
		{"overflowing size", `"meta":{"n_ctx":9223372036854775808}`, 0, nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				fmt.Fprintf(writer, `{"object":"list","data":[{"id":"reported-model",%s},{"id":"neighbor"}]}`, test.fields)
			}))
			defer server.Close()
			models, err := FetchURL(context.Background(), server.URL+"/v1/models", "", false, nil)
			if err != nil || len(models) != 2 || models[0].ID != "reported-model" || models[1].ID != "neighbor" {
				t.Fatalf("models = %+v, err = %v", models, err)
			}
			model := models[0]
			if model.Context != test.context || model.Output != 0 {
				t.Errorf("limits = %d / %d, want %d / unknown", model.Context, model.Output, test.context)
			}
			if !slices.Equal(model.InputModalities, test.inputs) || (model.InputModalities == nil) != (test.inputs == nil) {
				t.Errorf("input modalities = %#v, want %#v", model.InputModalities, test.inputs)
			}
			if !reflect.DeepEqual(model.ImageInput, test.image) {
				t.Errorf("image capability = %v, known = %v for input %#v", model.Images, model.ImageInput != nil, test.inputs)
			}
			if test.name == "loaded" && !slices.Equal(model.OutputModalities, []string{"text"}) {
				t.Errorf("output modalities = %v, want text", model.OutputModalities)
			}
		})
	}
}
