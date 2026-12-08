package agent

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filememo"
)

const wslCodexPickerRoute = "codex.picker-routed"

func wslCodexPicker(key string) bool {
	return key == "model" || key == "subagent" || key == "memories"
}

func rememberWSLCodexRoute(distro, path string, at place) {
	type modelProvider struct {
		Name               string `toml:"name"`
		BaseURL            string `toml:"base_url"`
		RequiresOpenAIAuth bool   `toml:"requires_openai_auth"`
	}
	type routing struct {
		Provider  string                   `toml:"model_provider"`
		OpenAI    string                   `toml:"openai_base_url"`
		Providers map[string]modelProvider `toml:"model_providers"`
	}
	config, err := filememo.Read("WSL Codex picker route", path, func(raw []byte) (routing, error) {
		var config routing
		err := edit.UnmarshalTOML(raw, &config)
		return config, err
	})
	if err != nil {
		return
	}
	through := config.Provider == magpieID
	switch {
	case config.Provider == "":
		through = isCodexGatewayOn(config.OpenAI, at.host()) || strings.TrimSuffix(config.OpenAI, "/") == at.codexURL()
	case config.Provider != magpieID && config.Provider != "openai":
		mirror := config.Providers[config.Provider]
		if mirror.Name == "OpenAI" && mirror.RequiresOpenAIAuth && mirror.BaseURL == at.codexURL() {
			saved := stashShared()
			var taken []string
			json.Unmarshal([]byte(saved[at.key("codex.mirrors")]), &taken)
			through = saved[at.key("codex.mirror_failover")] == config.Provider || slices.Contains(taken, config.Provider)
		}
	}
	mark := "0"
	if through {
		mark = "1"
	}
	if wslLastSeen(distro, wslCodexPickerRoute) != mark {
		WSLKeep(distro, wslCodexPickerRoute, mark)
	}
}

func wslCodexAsleepOptions(distro, key string) func(map[string]string) []Option {
	return func(cur map[string]string) []Option {
		own := group("OpenAI", codexNamed(ownCodex()))
		if wslLastSeen(distro, wslCodexPickerRoute) == "1" {
			keep := wslLastSeen(distro, key)
			if cur[key] != "" {
				keep = cur[key]
			}
			own = codexPickerVisible(own, keep)
			own = codexInMagpie(own)
			return append(own, codexViaMagpieFor(own)...)
		}
		if codexFailover() {
			return withVia(own, "codex", "")
		}
		own = codexInMagpie(own)
		return append(own, codexViaMagpieFor(own)...)
	}
}
