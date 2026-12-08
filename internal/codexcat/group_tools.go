package codexcat

import (
	"slices"

	"github.com/yetone/magpie/internal/catalog"
)

func sharedTools(members []catalog.CodexToolSource, cache func() map[string]map[string]any) []string {
	shared := []string{}
	for index, member := range members {
		tools := member.Tools
		if member.CacheSlug != "" {
			values, _ := cache()[member.CacheSlug]["experimental_supported_tools"].([]any)
			tools = make([]string, 0, len(values))
			for _, value := range values {
				tool, ok := value.(string)
				if !ok {
					return []string{}
				}
				tools = append(tools, tool)
			}
		}
		if index == 0 {
			for _, tool := range tools {
				if tool != "" && !slices.Contains(shared, tool) {
					shared = append(shared, tool)
				}
			}
		} else {
			shared = slices.DeleteFunc(shared, func(tool string) bool { return !slices.Contains(tools, tool) })
		}
		if len(shared) == 0 {
			break
		}
	}
	return shared
}
