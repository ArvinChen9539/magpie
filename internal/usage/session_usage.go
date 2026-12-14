package usage

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

type sessionCallID struct {
	agent, session, id string
	response           bool
}

type sessionCallIDs [2]sessionCallID

func callIDs(agent, session, response, request string) sessionCallIDs {
	return sessionCallIDs{{agent, session, response, true}, {agent, session, request, false}}
}

var sessionUsageCache struct {
	sync.Mutex
	version uint64
	meta    string
	sources []sessions.GatewayUsageSource
	edits   sessions.UsageReplacements
}

func SessionUsageReplacements() sessions.UsageReplacements {
	snapshot := readLogSnapshot()
	if !snapshot.complete() || len(snapshot.blocks) == 0 {
		return nil
	}
	meta := usagePriceCacheKey(time.Now())
	sessionUsageCache.Lock()
	defer sessionUsageCache.Unlock()
	kept := &sessionUsageCache
	sources := sessions.GatewayUsageSources()
	if kept.version != snapshot.version || kept.meta != meta || !slices.Equal(sources, kept.sources) {
		ids := make([]string, 0, len(sources)*2)
		for _, source := range sources {
			ids = append(ids, source.SessionIDs[:]...)
		}
		slices.Sort(ids)
		ids = slices.DeleteFunc(slices.Compact(ids), func(id string) bool { return id == "" })
		var records []Record
		snapshot.visitSessions(time.Time{}, ids, func(record Record) {
			if correlatableAgent(record) != "" {
				records = append(records, record)
			}
		})
		kept.edits = sessionUsageReplacements(records, sources, sessions.GatewayUsageCalls)
		kept.version, kept.meta = snapshot.version, meta
		kept.sources = sources
	}
	return kept.edits
}

func forgetSessionUsage() bool {
	sessionUsageCache.Lock()
	defer sessionUsageCache.Unlock()
	kept := &sessionUsageCache
	had := kept.meta != ""
	kept.version, kept.meta = 0, ""
	kept.sources, kept.edits = nil, nil
	return had
}

func codexBackground(record Record) bool {
	switch PurposeOf(record.Kind) {
	case "kind:memory_consolidation", "kind:thread_description", "kind:thread_title", "kind:composer_predictions":
		return true
	}
	return false
}

func correlatableAgent(record Record) string {
	if record.Session == "" || record.IsRejected() || record.IsReported() || record.IsProbe() || record.TriedOnly() {
		return ""
	}
	agent := ReportedAs(record.Agent)
	if record.ResponseID == "" && record.RequestID == "" && !(agent == "codex" && codexBackground(record)) {
		return ""
	}
	if sessions.CanReplaceGatewayUsage(agent) {
		return agent
	}
	return ""
}

func sessionUsageReplacements(records []Record, sources []sessions.GatewayUsageSource, read func(sessions.CallSource) []sessions.Call) sessions.UsageReplacements {
	if len(records) == 0 || len(sources) == 0 {
		return nil
	}
	type candidate struct {
		record Record
		source sessions.CallSource
		call   sessions.Call
		used   bool
	}
	byID := map[sessionCallID]*candidate{}
	bySession := map[string]bool{}
	var background []*candidate
	for _, record := range records {
		agent := correlatableAgent(record)
		if agent == "" {
			continue
		}
		entry := &candidate{record: record}
		if agent == "codex" && codexBackground(record) {
			background = append(background, entry)
		}
		bySession[agent+"|"+record.Session] = true
		for _, id := range callIDs(agent, record.Session, record.ResponseID, record.RequestID) {
			if id.id == "" {
				continue
			}
			if _, exists := byID[id]; exists {
				byID[id] = nil
			} else {
				byID[id] = entry
			}
		}
	}
	var matched []*candidate
	codexSources := map[string]sessions.CallSource{}
	for _, source := range sources {
		if !sourceMatchesUsage(source, bySession) {
			continue
		}
		if source.Agent == "codex" {
			id := source.SessionIDs[0]
			if _, exists := codexSources[id]; exists {
				codexSources[id] = sessions.CallSource{}
			} else {
				codexSources[id] = source.CallSource
			}
		}
		for _, call := range read(source.CallSource) {
			if call.Session == "" {
				continue
			}
			response := call.ResponseID
			if call.Agent == "claude" || call.Agent == "claude-desktop" {
				response = cmp.Or(response, call.Msg)
			}
			agents := []string{ReportedAs(call.Agent)}
			if call.Agent == "raft" {
				agents = append(agents, "pi")
			} else if call.Agent == "claude-desktop" && source.Agent == "claude" {
				agents = append(agents, "claude")
			}
			var matches []*candidate
			ambiguous := false
			session := call.Session
			if call.Agent == "codex" {
				session = source.SessionIDs[0]
			}
			for _, agent := range agents {
				for _, id := range callIDs(agent, session, response, call.RequestID) {
					if id.id == "" {
						continue
					}
					if entry, exists := byID[id]; exists {
						if entry == nil {
							ambiguous = true
						} else if !slices.Contains(matches, entry) {
							matches = append(matches, entry)
						}
					}
				}
			}
			for _, entry := range matches {
				if entry.used || ambiguous || len(matches) != 1 || call.Tokens == (sessions.Tokens{}) ||
					(response != "" && entry.record.ResponseID != "" && response != entry.record.ResponseID) ||
					(call.RequestID != "" && entry.record.RequestID != "" && call.RequestID != entry.record.RequestID) {
					entry.used, entry.source = true, sessions.CallSource{}
					continue
				}
				matched = append(matched, entry)
				entry.used, entry.source, entry.call = true, source.CallSource, call
			}
		}
	}
	for _, entry := range background {
		record := entry.record
		source := codexSources[record.Session]
		if entry.used || source.Path == "" || record.Time.IsZero() {
			continue
		}
		if record.ResponseID != "" && byID[sessionCallID{"codex", record.Session, record.ResponseID, true}] != entry {
			continue
		}
		if record.RequestID != "" && byID[sessionCallID{"codex", record.Session, record.RequestID, false}] != entry {
			continue
		}
		entry.source = source
		entry.call.Time = record.Time
		matched = append(matched, entry)
	}
	if len(matched) == 0 {
		return nil
	}
	price := Pricer()
	out := sessions.UsageReplacements{}
	for _, entry := range matched {
		if entry.source.Path == "" {
			continue
		}
		record := entry.record
		model := sessions.Model{
			Model:  cmp.Or(strings.TrimSpace(record.Served), record.Model, entry.call.Model),
			Tokens: sessions.Tokens{Input: record.Input, Output: record.Output, CacheRead: record.CacheRead, CacheWrite: record.CacheWrite, CacheWrite1h: record.CacheWrite1h},
		}
		if model.Tokens == (sessions.Tokens{}) && record.OwnCost == nil {
			continue
		}
		if rate := price(record); record.pricedBy(rate) {
			model.Cost, model.Priced = record.costBy(rate), true
		}
		path := entry.source.Path
		out[path] = append(out[path], sessions.UsageReplacement{Native: entry.call, Gateway: model, Source: entry.source, GatewayOnly: !entry.used})
	}
	return out
}

func sourceMatchesUsage(source sessions.GatewayUsageSource, bySession map[string]bool) bool {
	for _, id := range source.SessionIDs {
		if id != "" && (bySession[source.Agent+"|"+id] || source.Agent == "claude" && bySession["claude-desktop|"+id] || source.Agent == "raft" && bySession["pi|"+id]) {
			return true
		}
	}
	return false
}
