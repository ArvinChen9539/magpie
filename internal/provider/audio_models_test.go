package provider

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

func TestMiniMaxCNTranscriberStaysOutOfChatAfterRefresh(t *testing.T) {
	azureHome(t)
	p, err := FromPreset("minimax-cn")
	if err != nil {
		t.Fatal(err)
	}
	p.Key = "fixture"
	p.Models = []string{"MiniMax-M4", "dictation"}
	if err := settings.Save(settings.Settings{ModelIDs: map[string]string{p.ID + "/dictation": "asr-1.0"}}); err != nil {
		t.Fatal(err)
	}
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(p.ID, p.Base(Chat), []catalog.Model{{ID: "MiniMax-M4"}, {ID: "asr-1.0"}}); err != nil {
		t.Fatal(err)
	}

	ids := func(models []catalog.Model) []string {
		var out []string
		for _, model := range models {
			out = append(out, model.ID)
		}
		return out
	}
	assertListing := func(t *testing.T) {
		t.Helper()
		listing := p.Listing()
		for source, got := range map[string][]string{
			"available": ids(listing.Available), "exposed": ids(listing.Exposed), "picked": p.PicksOf(listing.Available),
		} {
			if !slices.Equal(got, []string{"MiniMax-M4"}) {
				t.Errorf("%s chat models = %v, want [MiniMax-M4]", source, got)
			}
		}
		audio := p.AudioModelsWithAvailable(listing.Available)
		if len(audio) != 1 || audio[0].ID != "dictation" || audio[0].Serves != catalog.ServesTranscription {
			t.Errorf("audio models = %+v, want dictation as speech to text", audio)
		}
		entries := Served()
		if !slices.ContainsFunc(entries, func(entry Entry) bool { return entry.ID == p.ID+"/MiniMax-M4" }) {
			t.Error("MiniMax-M4 is missing from the Agent model candidates")
		}
		for _, entry := range entries {
			if entry.ID == p.ID+"/dictation" || entry.ID == p.ID+"/asr-1.0" {
				t.Errorf("transcription appeared in the Agent model candidates: %s", entry.ID)
			}
		}
	}
	t.Run("cached", assertListing)

	const reply = `{"object":"list","data":[{"id":"MiniMax-M4","object":"model"},{"id":"asr-1.0","object":"model"}]}`
	oldTransport := http.DefaultClient.Transport
	http.DefaultClient.Transport = openCodeTransport(func(req *http.Request) (*http.Response, error) {
		status, body := http.StatusNotFound, `{"error":{"message":"unexpected list URL"}}`
		if req.Method == http.MethodGet && (req.URL.Path == "/v1/models" || req.URL.Path == "/anthropic/v1/models") {
			switch req.URL.Hostname() {
			case "api.minimaxi.com", "api.minimax.cn", "relay.example":
				status, body = http.StatusOK, reply
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	t.Cleanup(func() { http.DefaultClient.Transport = oldTransport })
	for _, host := range []string{"api.minimaxi.com", "api.minimax.cn", "relay.example"} {
		t.Run(host, func(t *testing.T) {
			if host != "api.minimaxi.com" {
				p.ModelsURL = "https://" + host + "/v1/models"
			}
			all, err := p.ListAll(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantKind := catalog.ServesTranscription
			if host == "relay.example" {
				wantKind = ""
			}
			if !slices.ContainsFunc(all, func(model catalog.Model) bool { return model.ID == "asr-1.0" && model.Serves == wantKind }) {
				t.Errorf("preview on %s did not classify asr-1.0 as %q: %+v", host, wantKind, all)
			}
			if host == "relay.example" {
				if got := ids(catalog.Chat(all)); !slices.Equal(got, []string{"MiniMax-M4", "asr-1.0"}) {
					t.Errorf("relay's chat list = %v, want [MiniMax-M4 asr-1.0]", got)
				}
				if got := p.PicksOf(catalog.Chat(all)); !slices.Equal(got, p.Models) {
					t.Errorf("relay's saved picks = %v, want %v", got, p.Models)
				}
				return
			}
			chat, _, err := p.Refetch(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(chat); !slices.Equal(got, []string{"MiniMax-M4"}) {
				t.Errorf("refreshed chat list = %v, want [MiniMax-M4]", got)
			}
			assertListing(t)
		})
	}
}

func TestAudioModelsIncludePluginAudioOnlyCatalog(t *testing.T) {
	azureHome(t)
	pp := plugin.Provider{ID: "audio-fixture", Models: []plugin.Model{
		{ID: "workbuddy-tts", Name: "Read aloud", OutputsSaid: true, Outputs: []string{"audio"}},
		{ID: "workbuddy-transcribe", Name: "Dictation", OutputsSaid: true},
		{ID: "audio-chat", InputsSaid: true, Inputs: []string{"text", "audio"}, OutputsSaid: true, Outputs: []string{"text", "audio"}},
	}}
	p := Provider{ID: pp.ID, Account: &Account{Agent: "plugin", plugin: &pp, models: func() []catalog.Model { return pluginCatalog(pp) }}}
	if err := settings.Save(settings.Settings{ModelIDs: map[string]string{"audio-fixture/my-voice": "workbuddy-tts"}, ModelNames: map[string]string{"audio-fixture/my-voice": "My voice"}}); err != nil {
		t.Fatal(err)
	}
	ms := p.AudioModels()
	for _, want := range []struct{ id, name, kind string }{
		{"my-voice", "My voice", catalog.ServesSpeech},
		{"workbuddy-transcribe", "Dictation", catalog.ServesTranscription},
	} {
		if !slices.ContainsFunc(ms, func(m catalog.Model) bool { return m.ID == want.id && m.Name == want.name && m.Serves == want.kind }) {
			t.Errorf("audio-only plugin model absent or using its upstream id: want %+v in %+v", want, ms)
		}
	}
	if len(ms) != 2 {
		t.Errorf("an audio-capable chat model was classified as a speech API: %+v", ms)
	}
}

func TestAudioModelsWithAvailableReusesProviderListing(t *testing.T) {
	azureHome(t)
	p := Provider{ID: "listed", Account: &Account{models: func() []catalog.Model {
		panic("AudioModelsWithAvailable rebuilt the provider listing")
	}}}
	got := p.AudioModelsWithAvailable([]catalog.Model{{ID: "read-aloud", Serves: catalog.ServesSpeech}})
	if !slices.ContainsFunc(got, func(m catalog.Model) bool { return m.ID == "read-aloud" && m.Serves == catalog.ServesSpeech }) {
		t.Fatalf("preloaded provider listing was not used: %+v", got)
	}
}

func TestAudioModelsKeepManualAliasesAndPresetKinds(t *testing.T) {
	azureHome(t)
	if err := settings.Save(settings.Settings{ModelIDs: map[string]string{
		"manual/voice": "tts-1", "manual/dictation": "whisper-1", "manual/chat-tts": "gpt-5.5",
	}}); err != nil {
		t.Fatal(err)
	}
	p := Provider{ID: "manual", ListOff: true, Models: []string{"voice", "dictation", "chat-tts"}}
	if err := catalog.SaveLive(p.ID, "http://127.0.0.1:1/v1", []catalog.Model{{ID: "old-tts", Serves: catalog.ServesSpeech}}); err != nil {
		t.Fatal(err)
	}
	ms := p.AudioModels()
	if len(ms) != 2 || ms[0].ID != "voice" || ms[0].Serves != catalog.ServesSpeech || ms[1].ID != "dictation" || ms[1].Serves != catalog.ServesTranscription {
		t.Fatalf("manual audio ids reclassified by their aliases or old list: %+v", ms)
	}
	ms = (Provider{ID: "plan", Preset: "qwen-token-plan", Key: "fixture"}).AudioModels()
	for _, want := range []struct{ id, kind string }{{"qwen-audio-3.0-tts-plus", catalog.ServesSpeech}, {"qwen-audio-3.0-asr-flash", catalog.ServesTranscription}} {
		if !slices.ContainsFunc(ms, func(m catalog.Model) bool { return m.ID == want.id && m.Serves == want.kind }) {
			t.Errorf("preset audio model not kept by its declared kind: %+v in %+v", want, ms)
		}
	}
}
