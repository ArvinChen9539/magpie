package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// zzzkl on X: agy's calls made in T3 Code weren't on Usage → Requests,
// while a plain agy's were. T3 Code runs agy as an ACP server in a profile
// of its own per Antigravity instance, and agy keeps that instance's
// conversations there. testdata/agy-t3 is what agy 1.5.10 wrote under
// antigravity-acp when started as T3 Code starts it (`agy acp
// --gemini-dir <profile> --app-data-dir antigravity-acp`) in a sandbox
// against a fake Gemini endpoint, one turn of one model step.
func TestAgyCallsInT3Code(t *testing.T) {
	sum := sha256.Sum256([]byte("antigravity")) // T3 Code's own instance's id
	profile := hex.EncodeToString(sum[:])
	for _, c := range []struct {
		name string
		base func(home, dir string) string // $T3CODE_HOME; nil leaves it unset
		at   func(home, dir string) string
	}{
		{"default folder", nil, func(home, _ string) string { return filepath.Join(home, ".t3") }},
		{"T3CODE_HOME", func(_, dir string) string { return filepath.Join(dir, "t3home") }, func(_, dir string) string { return filepath.Join(dir, "t3home") }},
		{"T3CODE_HOME under ~", func(_, _ string) string { return "~/t3elsewhere" }, func(home, _ string) string { return filepath.Join(home, "t3elsewhere") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			claude, _ := setup(t)
			dir := filepath.Dir(claude)
			home := filepath.Join(dir, "home")
			t.Setenv("T3CODE_HOME", "")
			if c.base != nil {
				t.Setenv("T3CODE_HOME", c.base(home, dir))
			}
			store := filepath.Join(c.at(home, dir), "userdata", "providers", "antigravity", profile, "antigravity-acp")
			copyTree(t, "testdata/agy-t3", store)
			var listed []Session
			for _, session := range List(0) {
				if session.Agent == "agy" {
					listed = append(listed, session)
				}
			}
			if len(listed) != 1 {
				t.Fatalf("T3 Code's agy conversations in Sessions: got %d, want 1", len(listed))
			}
			session := listed[0]
			if !session.ReadOnly || session.Resume != "" || !session.Transcript || !slices.Contains(Dirs(), store) {
				t.Fatalf("T3 Code session: %+v, dirs: %v", session, Dirs())
			}
			transcript, err := TranscriptOf(session)
			if err != nil || !slices.ContainsFunc(transcript.Parts, func(part Part) bool { return part.Role == "user" && part.Text == "say hi" }) {
				t.Fatalf("T3 Code transcript: %+v, %v", transcript, err)
			}
			if _, found, err := SearchSession(context.Background(), session, "say hi"); err != nil || !found {
				t.Fatalf("T3 Code search: found %t, %v", found, err)
			}
			if _, err := Delete(session.Agent, session.ID); err == nil || !strings.Contains(err.Error(), "read only") {
				t.Fatalf("T3 Code delete: %v, want read-only error", err)
			}

			var got []Call
			for _, call := range Calls(time.Time{}) {
				if call.Agent == "agy" {
					got = append(got, call)
				}
			}
			if len(got) != 1 {
				t.Fatalf("want the one model step of T3 Code's agy conversation, got %d calls: %+v", len(got), got)
			}
			at, _ := time.Parse(time.RFC3339, "2026-11-19T01:06:24Z")
			want := Tokens{Input: 1034, CacheRead: 200, Output: 56}
			if g := got[0]; !g.Time.Equal(at) || g.Session != session.ID || g.File != session.Path || g.Tokens != want {
				t.Errorf("call %v %s %+v, want %v %s %+v", g.Time, g.Session, g.Tokens, at, session.ID, want)
			}
			// the consent lists agy for these files alone
			if !slices.Contains(Found(), "agy") {
				t.Errorf("Found() = %v, want agy for T3 Code's agy conversations", Found())
			}
		})
	}
}

func TestT3AgyProfilesKeepSeparateIdentities(t *testing.T) {
	claude, _ := setup(t)
	base := filepath.Join(filepath.Dir(claude), "t3")
	t.Setenv("T3CODE_HOME", base)
	const nativeID = "f8dd5efd-4ce8-499e-8359-ac13b3b2dd03"
	stores := []struct{ dir, prompt string }{
		{AgyDir(), "plain agy prompt"},
		{t3AgyProfile(base), "T3 userdata prompt"},
		{filepath.Join(base, "dev", "providers", "antigravity", filepath.Base(filepath.Dir(t3AgyProfile(base))), "antigravity-acp"), "T3 dev prompt"},
	}
	want := map[string]string{}
	for _, store := range stores {
		copyTree(t, "testdata/agy-t3", store.dir)
		path := filepath.Join(store.dir, "brain", nativeID, ".system_generated", "logs", "transcript_full.jsonl")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "say hi", store.prompt)), 0o644); err != nil {
			t.Fatal(err)
		}
		want[path] = store.prompt
	}
	paths := map[string]string{}
	for _, session := range List(0) {
		if session.Agent != "agy" {
			continue
		}
		prompt := want[session.Path]
		if prompt == "" || paths[session.ID] != "" || (session.ID == nativeID) != (prompt == stores[0].prompt) {
			t.Fatalf("unexpected session identity or path: %+v", session)
		}
		paths[session.ID] = session.Path
	}
	if len(paths) != len(stores) {
		t.Fatalf("listed %d distinct agy sessions, want %d", len(paths), len(stores))
	}
	Saved()
	Reset()
	for id, path := range paths {
		saved, ok := Find("agy", id)
		if !ok || saved.Path != path || saved.ReadOnly != (id != nativeID) {
			t.Fatalf("after index restart, session %s: %+v, want path %q", id, saved, path)
		}
	}
	seen := map[string]bool{}
	for _, call := range Calls(time.Time{}) {
		if call.Agent != "agy" {
			continue
		}
		if path := paths[call.Session]; path == "" || call.File != path || seen[call.Session] {
			t.Fatalf("unexpected or duplicate agy call: %+v", call)
		}
		seen[call.Session] = true
		prompt := want[call.File]
		call.File = ""
		content, err := ContentOf(call)
		if err != nil || !slices.ContainsFunc(content.Input, func(part Part) bool { return part.Role == "user" && part.Text == prompt }) {
			t.Fatalf("call content for %s: %+v, %v; want %q", call.Session, content, err, prompt)
		}
		if OnAgyOwnSignIn(call.Agent, call.Session) != (call.Session == nativeID) {
			t.Errorf("incorrect sign-in attribution for %s", call.Session)
		}
	}
	if len(seen) != len(stores) {
		t.Fatalf("read calls for %d agy sessions, want %d", len(seen), len(stores))
	}
}
