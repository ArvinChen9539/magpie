package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/netproxy"
)

// Copilot Business can name a different API host from the provider's base.
func TestCopilotHTTP1UsesSignedEndpoint(t *testing.T) {
	signIn(t)
	dialsOut(t)
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer copilot-test" {
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
		}
		io.WriteString(w, r.Proto)
	}))
	up.EnableHTTP2 = true
	up.StartTLS()
	t.Cleanup(up.Close)
	copilotMu.Lock()
	session := copilotSession{Token: "copilot-test", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	session.Endpoints.API = up.URL
	oldSession, hadSession := copilotSessions["gho_x"]
	copilotSessions["gho_x"] = session
	copilotMu.Unlock()
	copilotTermsMu.Lock()
	oldTerms, hadTerms := copilotTerms["gho_x"]
	copilotTerms["gho_x"] = nil
	copilotTermsMu.Unlock()
	t.Cleanup(func() {
		copilotMu.Lock()
		if hadSession {
			copilotSessions["gho_x"] = oldSession
		} else {
			delete(copilotSessions, "gho_x")
		}
		copilotMu.Unlock()
		copilotTermsMu.Lock()
		if hadTerms {
			copilotTerms["gho_x"] = oldTerms
		} else {
			delete(copilotTerms, "gho_x")
		}
		copilotTermsMu.Unlock()
	})

	transport := up.Client().Transport.(*http.Transport).Clone()
	transport.ForceAttemptHTTP2 = true
	client := &http.Client{Transport: netproxy.Dispatch(transport)}
	t.Cleanup(client.CloseIdleConnections)
	const body = `{"model":"claude-opus-5.5","max_tokens":64,"messages":[{"role":"user","content":"Hello"}]}`
	for _, test := range []struct {
		http1 bool
		want  string
	}{{false, "HTTP/2.0"}, {true, "HTTP/1.1"}, {false, "HTTP/2.0"}} {
		p, err := Find("copilot")
		if err != nil || p.Account == nil {
			t.Fatalf("find Copilot account: %v, %v", p, err)
		}
		p.HTTP1 = test.http1
		if err := Save(*p); err != nil {
			t.Fatal(err)
		}
		p, err = Find("copilot")
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(p.Via(t.Context()), "POST", p.Anthropic+"/v1/messages", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Sign(req.Context(), req, Anthropic, []byte(body)); err != nil {
			t.Fatal(err)
		}
		res, err := p.Do(client, req)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(got) != test.want {
			t.Fatalf("Copilot with HTTP1=%v used %q (%v), want %s", test.http1, got, err, test.want)
		}
	}
}
