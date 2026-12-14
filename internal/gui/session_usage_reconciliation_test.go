package gui

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

func TestSessionsCodexBackgroundUsage(t *testing.T) {
	home := sandboxHome(t)
	codex := filepath.Join(home, ".codex")
	t.Setenv("CODEX_HOME", codex)
	const id = "019aaa12-3456-7890-aaaa-123456789012"
	now := time.Now().In(sessions.Local())
	yesterday := now.AddDate(0, 0, -1)
	writeCodexAPITestThread(t, codex, id, id, "", []codexTestCall{{response: "matched", model: "test-model", at: yesterday, input: 10, output: 2}})
	sessions.Reset()
	t.Cleanup(sessions.Reset)
	if err := settings.Save(settings.Settings{ModelPrices: map[string]settings.ModelPrice{
		"relay/test-model": {Input: new(1.0), Output: new(2.0), CacheRead: new(0.0), CacheWrite: new(0.0)},
	}}); err != nil {
		t.Fatal(err)
	}
	record := usage.Record{Time: yesterday, Agent: "codex", Session: id, Provider: "relay", Model: "test-model", ResponseID: "matched", Input: 10, Output: 2, Status: 200}
	usage.Append(record)
	record.Time = now
	for index := range 14 {
		record.Kind = "memory_consolidation"
		if index == 13 {
			record.Kind = "thread_description"
		}
		record.ResponseID = fmt.Sprintf("background-%d", index)
		usage.Append(record)
	}
	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	for _, path := range []string{"/api/sessions", "/api/sessions/one?key=codex:" + id} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		var result sessionJSON
		if path == "/api/sessions" {
			var list sessionsJSON
			if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list.Sessions) != 1 {
				t.Fatalf("%s: %s", path, response.Body)
			}
			result = list.Sessions[0]
		} else if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Gateway || result.Tokens.Input != 150 || result.Tokens.Output != 30 || math.Abs(result.Cost-210e-6) > 1e-10 {
			t.Fatalf("%s: %+v", path, result)
		}
	}
	for range 2 {
		for index, stats := range combinedSessionStatsAll([]int{1, 0}) {
			count := 14 + index
			rows := stats.AllSessions()
			if len(rows) != 1 || rows[0].Gateway || rows[0].Tokens.Input != 10*count || rows[0].Tokens.Output != 2*count || math.Abs(rows[0].Cost-float64(count)*14e-6) > 1e-10 {
				t.Fatalf("want %d calls in one local session: %+v", count, rows)
			}
		}
	}
}

func TestSessionsReplaceCorrelatedGatewayUsage(t *testing.T) {
	home := sandboxHome(t)
	claude := filepath.Join(home, ".claude")
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	projects := filepath.Join(claude, "projects", "-work")
	if err := os.MkdirAll(projects, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(sessions.Local())
	day := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location()).AddDate(0, 0, -1)
	stamp := func(offset time.Duration) string { return day.Add(offset).Format(time.RFC3339Nano) }
	const sessionID = "correlated-session"
	contents := fmt.Sprintf(`{"type":"user","message":{"role":"user","content":"Fix the native session"},"uuid":"user-1","timestamp":%q,"cwd":"/work","sessionId":%q}`+"\n", stamp(0), sessionID)
	reply := func(model, message, request string, at time.Duration) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"model":%q,"id":%q,"role":"assistant","content":[{"type":"text","text":"done"}],"usage":{"input_tokens":10,"output_tokens":2,"cache_read_input_tokens":3}},"requestId":%q,"uuid":%q,"timestamp":%q,"cwd":"/work","sessionId":%q}`+"\n", model, message, request, message, stamp(at), sessionID)
	}
	contents += reply("group/tier-standard", "msg_exact", "", time.Second)
	contents += reply("direct-model", "msg_direct", "req_direct", 2*time.Second)
	if err := os.WriteFile(filepath.Join(projects, sessionID+".jsonl"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	sessions.Reset()
	t.Cleanup(sessions.Reset)
	if err := settings.Save(settings.Settings{ModelPrices: map[string]settings.ModelPrice{
		"relay/served-model": {Input: new(1.0), Output: new(2.0), CacheRead: new(0.5), CacheWrite: new(0.0)},
	}}); err != nil {
		t.Fatal(err)
	}
	cost := (40.0 + 8*2 + 300*0.5) / 1e6
	usage.Append(usage.Record{Time: day, Agent: "claude", Session: sessionID, Provider: "relay", Model: "group/tier-standard", Served: "served-model", ResponseID: "msg_exact", Input: 40, Output: 8, CacheRead: 300, Status: 200})
	usage.Append(usage.Record{Time: day.Add(2 * time.Second), Agent: "claude", Session: sessionID, Provider: "relay", Model: "direct-model", ResponseID: "msg_unrelated", Input: 10, Output: 2, CacheRead: 3, Status: 200})
	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	read := func(path string, target any) {
		t.Helper()
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		if err := json.Unmarshal(response.Body.Bytes(), target); response.Code != http.StatusOK || err != nil {
			t.Fatalf("%s: %d %s (%v)", path, response.Code, response.Body, err)
		}
	}
	var list sessionsJSON
	read("/api/sessions", &list)
	var detail sessionJSON
	read("/api/sessions/one?key=claude:"+sessionID, &detail)
	if len(list.Sessions) != 1 {
		t.Fatalf("list: %+v", list.Sessions)
	}
	want := sessions.Tokens{Input: 50, Output: 10, CacheRead: 303}
	for _, result := range []sessionJSON{list.Sessions[0], detail} {
		if result.Tokens != want || result.Cost != cost || result.Gateway || !result.Transcript || result.Cwd != "/work" || result.Title != "Fix the native session" || len(result.Models) != 2 || result.Models[0].Model != "served-model" || result.Models[1].Model != "direct-model" {
			t.Fatalf("native session: %+v", result)
		}
	}
	for _, stats := range combinedSessionStatsAll([]int{2, 0}) {
		rows := stats.AllSessions()
		if len(rows) != 1 || rows[0].Tokens != want || rows[0].Cost != cost || rows[0].Gateway || rows[0].Cwd != "/work" || rows[0].Active != 2 || !slices.Equal(rows[0].Models, []string{"served-model", "direct-model"}) {
			t.Fatalf("session stats: %+v", rows)
		}
		if len(stats.Days) != 1 || len(stats.Days[0].Usage) != 2 || stats.Days[0].Usage[1].Model != "served-model" || stats.Days[0].Usage[1].Cost != cost {
			t.Fatalf("daily usage: %+v", stats.Days)
		}
	}
}
