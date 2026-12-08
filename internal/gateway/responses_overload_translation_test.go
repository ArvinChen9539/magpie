package gateway

import (
	"testing"
)

func TestResponsesOverloadCodeSurvivesDecode(t *testing.T) {
	for _, frame := range []string{
		`{"type":"response.failed","response":{"error":{"code":"server_is_overloaded","message":"Waiting for a slot."}}}`,
		`{"type":"error","code":"server_is_overloaded","message":"Waiting for a slot."}`,
		`{"type":"error","error":{"code":"server_is_overloaded","message":"Waiting for a slot."}}`,
	} {
		var decoder responsesDecoder
		var actual Event
		if err := decoder.decode(frame, func(event Event) { actual = event }); err != nil {
			t.Fatal(err)
		}
		if actual.Kind != KError || actual.Code != "server_is_overloaded" || actual.Status != 529 {
			t.Errorf("error classification for %s: %+v", frame, actual)
		}
	}
}
