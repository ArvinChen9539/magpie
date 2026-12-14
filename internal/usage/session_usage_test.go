package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

func TestSessionUsageCodexBackground(t *testing.T) {
	source := sessions.GatewayUsageSource{CallSource: sessions.CallSource{Path: "fixture", Agent: "codex"}, SessionIDs: [2]string{"thread"}}
	record := Record{Agent: "codex", Session: "thread", Kind: "memory_consolidation", Model: "model", Time: time.Now(), Input: 20, Status: 200}
	read := func(sessions.CallSource) []sessions.Call {
		return []sessions.Call{{Agent: "codex", Session: "session", ThreadID: "thread", ResponseID: "present", Tokens: sessions.Tokens{Input: 10}}}
	}
	matched, duplicate, unrelated, ordinary := record, record, record, record
	matched.ResponseID = "present"
	duplicate.ResponseID = "duplicate"
	unrelated.Session = "other"
	ordinary.Kind, ordinary.ResponseID = "", "chat"
	results := sessionUsageReplacements([]Record{record, matched, duplicate, duplicate, unrelated, ordinary}, []sessions.GatewayUsageSource{source}, read)[source.Path]
	if len(results) != 2 || results[0].GatewayOnly || results[0].Native.ResponseID != "present" || !results[1].GatewayOnly {
		t.Fatalf("unexpected replacements: %+v", results)
	}
}

func TestSessionUsagePairsOnlyUniqueIDs(t *testing.T) {
	stamp := time.Now()
	call := sessions.Call{Agent: "claude", Session: "session", Time: stamp, Msg: "response", RequestID: "request", Tokens: sessions.Tokens{Input: 10}}
	record := Record{Agent: "claude", Session: call.Session, Time: stamp, ResponseID: "response", RequestID: "request", Provider: "relay", Model: "group/test", Served: "served", Input: 30, Status: 200}
	source := sessions.GatewayUsageSource{CallSource: sessions.CallSource{Path: "fixture", Agent: "claude"}, SessionIDs: [2]string{"session"}}
	for _, test := range []struct {
		name    string
		records []Record
		calls   []sessions.Call
		want    int
	}{
		{"unique", []Record{record}, []sessions.Call{call}, 1},
		{"duplicate gateway ID", []Record{record, record}, []sessions.Call{call}, 0},
		{"duplicate native ID", []Record{record}, []sessions.Call{call, call}, 0},
		{"conflicting IDs", []Record{func() Record { changed := record; changed.RequestID = "different"; return changed }()}, []sessions.Call{call}, 0},
		{"request ID alone", []Record{func() Record { changed := record; changed.ResponseID = ""; return changed }()}, []sessions.Call{call}, 1},
		{"same ID in another session", []Record{func() Record { changed := record; changed.Session = "other"; return changed }()}, []sessions.Call{call}, 0},
		{"same time without IDs", []Record{func() Record { changed := record; changed.ResponseID, changed.RequestID = "", ""; return changed }()}, []sessions.Call{call}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := sessionUsageReplacements(test.records, []sessions.GatewayUsageSource{source}, func(sessions.CallSource) []sessions.Call { return test.calls })
			if len(got[source.Path]) != test.want {
				t.Fatalf("matched %d calls, want %d", len(got[source.Path]), test.want)
			}
			if test.want != 0 && (got[source.Path][0].Gateway.Model != "served" || got[source.Path][0].Gateway.Input != 30) {
				t.Fatalf("replacement: %+v", got[source.Path])
			}
		})
	}
}

func TestSessionUsageReusesLogGenerationForPi(t *testing.T) {
	sessionHome(t)
	dir := filepath.Join(t.TempDir(), "agent")
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	project := filepath.Join(dir, "sessions", "--work--")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Add(-time.Minute)
	const id = "01a18ae4-555c-75c6-bf5d-5944c8844363"
	const reply = "chatcmpl-pi-reply"
	contents := fmt.Sprintf(`{"type":"session","version":3,"id":%q,"timestamp":%q,"cwd":"/work"}`+"\n"+
		`{"type":"message","id":"assistant","timestamp":%q,"message":{"role":"assistant","provider":"magpie","model":"group/test","usage":{"input":10,"output":2,"cacheRead":3},"responseId":%q}}`+"\n",
		id, stamp.Format(time.RFC3339Nano), stamp.Add(time.Second).Format(time.RFC3339Nano), reply)
	path := filepath.Join(project, "2026-10-30T03-39-42-300Z_"+id+".jsonl")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sessions.Reset)
	t.Cleanup(func() { forgetSessionUsage() })
	Append(Record{Time: stamp, Agent: "pi", Session: id, ResponseID: reply, Provider: "relay", Model: "group/test", Served: "served", Input: 40, Output: 8, CacheRead: 300, Status: 200})
	decodes := 0
	sessionsDecoding = func() { decodes++ }
	t.Cleanup(func() { sessionsDecoding = nil })
	list := sessions.List(sessions.All)
	if len(list) != 1 || list[0].Input != 10 {
		t.Fatalf("native Pi listing: %+v", list)
	}
	edits := SessionUsageReplacements()
	sessions.ReplaceListedUsage(list, edits)
	if list[0].Input != 40 || list[0].CacheRead != 300 || len(list[0].Models) != 1 || list[0].Models[0].Model != "served" {
		t.Fatalf("reconciled Pi listing: %+v", list[0])
	}
	first := decodes
	if first == 0 || len(SessionUsageReplacements()[path]) != 1 || decodes != first {
		t.Fatalf("repeated reads decoded blocks again: %d then %d", first, decodes)
	}
	Append(Record{Time: stamp, Agent: "pi", Session: id, ResponseID: reply, Provider: "relay", Model: "different", Input: 99, Output: 9, Status: 200})
	if got := SessionUsageReplacements(); len(got) != 0 || decodes <= first {
		t.Fatalf("a new generation with an ambiguous reply kept the edit: %+v, decodes %d", got, decodes)
	}
}
