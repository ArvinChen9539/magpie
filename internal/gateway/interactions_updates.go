package gateway

import (
	"fmt"
	"strings"
)

type ixFunctions struct {
	decls []map[string]any
	index map[string]int
}

func (funcs *ixFunctions) add(where string, tool map[string]any) error {
	name, _ := tool["name"].(string)
	if name == "" {
		return fmt.Errorf("%s: a function needs a name", where)
	}
	if funcs.index != nil {
		if _, exists := funcs.index[name]; exists {
			return fmt.Errorf("%s: function %q is already active", where, name)
		}
		funcs.index[name] = len(funcs.decls)
	}
	decl := map[string]any{"name": name}
	if description, _ := tool["description"].(string); description != "" {
		decl["description"] = description
	}
	if parameters := tool["parameters"]; parameters != nil {
		decl["parametersJsonSchema"] = parameters
	}
	funcs.decls = append(funcs.decls, decl)
	return nil
}

func (funcs *ixFunctions) apply(where string, step map[string]any) error {
	if step["removed_tools"] == nil && step["added_tools"] == nil {
		return nil
	}
	if funcs.index == nil {
		funcs.index = make(map[string]int, len(funcs.decls))
		for index, decl := range funcs.decls {
			name := decl["name"].(string)
			if _, exists := funcs.index[name]; exists {
				return fmt.Errorf("%s: initial tools declare function %q more than once", where, name)
			}
			funcs.index[name] = index
		}
	}
	for _, field := range []string{"removed_tools", "added_tools"} {
		if step[field] == nil {
			continue
		}
		tools, ok := step[field].([]any)
		if !ok {
			return fmt.Errorf("%s.%s: expected a list of functions", where, field)
		}
		for index, item := range tools {
			at := fmt.Sprintf("%s.%s[%d]", where, field, index)
			tool, ok := item.(map[string]any)
			if !ok || tool["type"] != "function" {
				return fmt.Errorf("%s: expected a function", at)
			}
			if field == "added_tools" {
				if err := funcs.add(at, tool); err != nil {
					return err
				}
				continue
			}
			name, _ := tool["name"].(string)
			if name == "" {
				return fmt.Errorf("%s: a function needs a name", at)
			}
			if slot, exists := funcs.index[name]; exists {
				funcs.decls[slot] = nil
				delete(funcs.index, name)
			}
		}
	}
	return nil
}

var ixEscapeSystemUpdate = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func ixSystemUpdateText(where string, content any) (string, error) {
	if content == nil {
		return "", nil
	}
	blocks, ok := content.([]any)
	if !ok {
		return "", fmt.Errorf("%s.content: expected a list of text blocks", where)
	}
	texts := make([]string, 0, len(blocks))
	for index, block := range blocks {
		part, _ := block.(map[string]any)
		text, ok := part["text"].(string)
		if !ok || part["type"] != "text" {
			return "", fmt.Errorf("%s.content[%d]: expected a text block", where, index)
		}
		if text != "" {
			texts = append(texts, text)
		}
	}
	if len(texts) == 0 {
		return "", nil
	}
	return "<system-update>\n" + ixEscapeSystemUpdate.Replace(strings.Join(texts, "\n")) + "\n</system-update>", nil
}
