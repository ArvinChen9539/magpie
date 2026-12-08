package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestResponsesCodeForRejectedStream(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		text   string
		code   string
		want   string
	}{
		{"bad request", 400, "invalid tool configuration", "", "invalid_prompt"},
		{"unprocessable input", 422, "invalid tool configuration", "", "invalid_prompt"},
		{"retryable account error", 403, "account could not serve it", "", "server_error"},
		{"upstream failure", 502, "upstream broke", "", "server_error"},
		{"transport failure", 0, "upstream disconnected", "", "server_error"},
		{"explicit overload", 529, "at capacity", "server_is_overloaded", "server_is_overloaded"},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			enc := makeEncoder(provider.Responses, newSSEWriter(recorder), &Request{Model: "fixture"})
			enc.event(Event{Kind: KError, Status: test.status, Text: test.text, Code: test.code})
			if got := failedCode(recorder.Body.String()); got != test.want {
				t.Fatalf("response.failed code = %q, want %q", got, test.want)
			}
		})
	}
}

func TestResponsesMidReplyBadRequestStops(t *testing.T) {
	const stream = `data: {"id":"fixture","object":"chat.completion.chunk","model":"claude-fixture","choices":[{"index":0,"delta":{"content":"partial answer"}}]}` + "\n\n" +
		`data: {"error":{"message":"invalid tool configuration","code":400}}` + "\n\n"
	upstream := shapeUpstream(t, provider.Chat, stream)
	status, body := post(t, "/v1/responses", shapeRequest)
	if status != http.StatusOK || failedCode(body) != "invalid_prompt" {
		t.Fatalf("status %d, want a streamed invalid_prompt: %s", status, body)
	}
	done := strings.Index(body, "event: response.output_item.done")
	failed := strings.Index(body, "event: response.failed")
	if done < 0 || done >= failed || strings.Contains(body, "event: response.completed") || upstream.Load() != 1 {
		t.Fatalf("want one ask with output closed before failure, got %d asks: %s", upstream.Load(), body)
	}
}

func TestResponsesBadRequestAfterKeepaliveStops(t *testing.T) {
	quietFast(t)
	fresh(t)
	hang := make(chan struct{})
	heard := make(chan struct{})
	upstream := &scripted{hang: hang, replies: []reply{{400, "application/json", `{"error":{"message":"invalid tool configuration","code":400}}`}}}
	scriptedOn(t, "fixture", provider.Chat, upstream)
	go func() {
		select {
		case <-heard:
		case <-time.After(5 * time.Second):
		}
		close(hang)
	}()
	status, _, body := askCodexStream(t, New(), "fixture/m", codexUA, heard)
	if status != http.StatusOK || !strings.Contains(body, ": keepalive") || failedCode(body) != "invalid_prompt" || upstream.n != 1 {
		t.Fatalf("status %d after %d asks, want keepalive and invalid_prompt: %s", status, upstream.n, body)
	}
}
