package sessions

import (
	"cmp"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

type UsageReplacement struct {
	Native      Call
	Gateway     Model
	Source      CallSource
	GatewayOnly bool
}

type UsageReplacements map[string][]UsageReplacement

type GatewayUsageSource struct {
	CallSource
	SessionIDs [2]string
}

func CanReplaceGatewayUsage(agent string) bool {
	switch agent {
	case "claude", "claude-desktop", "pi", "omp", "raft", "codex":
		return true
	}
	return false
}

func GatewayUsageSources() []GatewayUsageSource {
	var out []GatewayUsageSource
	files := allFiles()
	mu.Lock()
	defer mu.Unlock()
	for _, source := range files {
		agent := source.agent
		if !CanReplaceGatewayUsage(agent) {
			continue
		}
		id := strings.TrimPrefix(source.key, agent+":")
		ownID := ""
		if parsed := cache[source.path]; parsed != nil && parsed.ID != id {
			ownID = parsed.ID
		}
		out = append(out, GatewayUsageSource{
			CallSource: CallSource{source.path, source.key, agent, source.size, source.mod.Time(), source.m().wsl},
			SessionIDs: [2]string{id, ownID},
		})
	}
	return out
}

func GatewayUsageCalls(source CallSource) []Call {
	if source.Agent == "claude" || source.Agent == "claude-desktop" || source.Agent == "codex" {
		return ReadCallSource(source)
	}
	if wslCold(source.Path) {
		return nil
	}
	sourceFile := file{agent: source.Agent, key: source.Key, path: source.Path, size: source.Size, mod: modOf(source.Modified)}
	parsed := &callFile{Path: source.Path, Agent: source.Agent, gatewayUsage: true}
	piCallsBegin(parsed, sourceFile)
	if _, err := scanThin(source.Path, 0, nil, nil, func(line []byte, start, end int64) bool {
		parsed.At, parsed.End = start, end
		readPiCallLine(parsed, line)
		return true
	}); err != nil {
		return nil
	}
	return parsed.Calls
}

func canRemove(have, remove Tokens) bool {
	return remove.Input >= 0 && remove.Input <= have.Input && remove.Output >= 0 && remove.Output <= have.Output &&
		remove.CacheRead >= 0 && remove.CacheRead <= have.CacheRead && remove.CacheWrite >= 0 && remove.CacheWrite <= have.CacheWrite &&
		remove.CacheWrite1h >= 0 && remove.CacheWrite1h <= have.CacheWrite1h
}

func replaceFileUsage(source file, original *state, replacements []UsageReplacement) (*state, []UsageReplacement) {
	if len(replacements) == 0 {
		return original, nil
	}
	own := *original
	own.Models = slices.Clone(original.Models)
	own.Days = slices.Clone(original.Days)
	cloned := map[string]bool{}
	var applied []UsageReplacement
	for _, replacement := range replacements {
		if source.size != replacement.Source.Size || !source.mod.Time().Equal(replacement.Source.Modified) {
			continue
		}
		call := replacement.Native
		date := dateOf(call.Time)
		if replacement.GatewayOnly {
			own.day(date)
			applied = append(applied, replacement)
			continue
		}
		day := own.Days.of(date)
		if day == nil || !canRemove(day.Models.of(call.Model), call.Tokens) || !canRemove(own.Models.of(call.Model), call.Tokens) {
			continue
		}
		if !cloned[date] {
			copied := *day
			copied.Models = slices.Clone(day.Models)
			copied.Peaks = slices.Clone(day.Peaks)
			*own.Days.at(date) = &copied
			cloned[date] = true
		}
		own.unuseAt(call.Time, call.Model, call.Tokens)
		applied = append(applied, replacement)
	}
	return &own, applied
}

func addUsageModel(models map[string]Model, model Model) {
	if model.Tokens.zero() && model.Cost == 0 {
		return
	}
	models[model.Model] = mergeUsageModel(models[model.Model], model)
}

func mergeUsageModel(existing, model Model) Model {
	if existing.Model != "" {
		model.Tokens.add(existing.Tokens)
		model.Cost += existing.Cost
		model.Priced = model.Priced && existing.Priced
	}
	return model
}

func ReplaceListedUsage(list []Session, replacements UsageReplacements) {
	if len(list) == 0 || len(replacements) == 0 {
		return
	}
	alias := provider.UsageAlias()
	storeMu.RLock()
	defer storeMu.RUnlock()
	mu.Lock()
	defer mu.Unlock()
	files := allFiles()
	affected := make(map[string]bool, len(replacements))
	for _, source := range files {
		if len(replacements[source.path]) != 0 {
			affected[source.key] = true
		}
	}
	groups := byKey(files, func(source *file) bool { return affected[source.key] })
	price := pricer()
	for index := range list {
		session := &list[index]
		if len(session.Copies) != 0 || session.ForkOf != "" || session.BranchOf != "" {
			continue
		}
		group := groups[session.Agent+":"+session.ID]
		if len(group) == 0 {
			continue
		}
		native := make(map[string]Tokens, len(session.Models))
		var peaks map[string]Tokens
		var accepted []UsageReplacement
		for _, source := range group {
			if original := cache[source.path]; original != nil {
				adjusted, applied := replaceFileUsage(source, original, replacements[source.path])
				accepted = append(accepted, applied...)
				for name, tokens := range adjusted.Models.all() {
					total := native[name]
					total.add(tokens)
					native[name] = total
				}
				for _, day := range adjusted.Days.all() {
					if day != nil && day.Peaks != nil {
						peaks = peaksOf(peaks, day)
					}
				}
			}
		}
		if len(accepted) == 0 {
			continue
		}
		models := make(map[string]Model, len(native))
		for name, tokens := range native {
			model := Model{Model: name, Tokens: tokens}
			if rate := price(name); rate != nil {
				model.Cost, model.Priced = costIn(*rate, name, tokens, peaks), true
			}
			addUsageModel(models, model)
		}
		for _, replacement := range accepted {
			addUsageModel(models, replacement.Gateway)
		}
		session.Tokens, session.Cost, session.Unpriced = Tokens{}, 0, 0
		session.Models = make([]Model, 0, len(models))
		for _, model := range models {
			session.Models = append(session.Models, model)
		}
		slices.SortFunc(session.Models, func(left, right Model) int {
			return cmp.Or(cmp.Compare(right.Input+right.Output, left.Input+left.Output), cmp.Compare(left.Model, right.Model))
		})
		if alias != nil {
			session.Models = aliasModels(session.Models, alias)
		}
		for _, model := range session.Models {
			session.Tokens.add(model.Tokens)
			session.Cost += model.Cost
			if !model.Priced {
				session.Unpriced++
			}
		}
	}
}
