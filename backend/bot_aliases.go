package main

import "strings"

type botAliasConfig struct {
	byAlias map[string]string
}

// parseContainerAliases accepts both formats used by DockTer/DockWer:
//
//	resource-tool;rt            (legacy semicolon form)
//	resource-tool:rt;resource   (documented colon form, multiple aliases)
//	resource-tool=rt
//	resource-tool rt
//
// Full-width colons/semicolons and whitespace around fields are tolerated.
func parseContainerAliases(raw string) botAliasConfig {
	cfg := botAliasConfig{byAlias: map[string]string{}}
	add := func(container, alias string) {
		container = strings.TrimSpace(container)
		alias = strings.TrimSpace(alias)
		if container == "" || alias == "" {
			return
		}
		key := strings.ToLower(alias)
		if _, exists := cfg.byAlias[key]; !exists {
			cfg.byAlias[key] = container
		}
	}
	for _, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.ReplaceAll(line, "：", ":")
		line = strings.ReplaceAll(line, "；", ";")
		for _, delim := range []string{":", ";", "="} {
			line = strings.ReplaceAll(line, " "+delim, delim)
			line = strings.ReplaceAll(line, delim+" ", delim)
		}
		delimIdx := strings.IndexAny(line, ":;=")
		spaceIdx := strings.IndexAny(line, " \t")
		if delimIdx >= 0 && (spaceIdx < 0 || delimIdx < spaceIdx) {
			idx := delimIdx
			container := strings.TrimSpace(line[:idx])
			rest := line[idx+1:]
			for _, part := range strings.FieldsFunc(rest, func(r rune) bool {
				return r == ';' || r == ',' || r == '|'
			}) {
				add(container, part)
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			for _, field := range fields[1:] {
				for _, alias := range strings.FieldsFunc(field, func(r rune) bool {
					return r == ';' || r == ',' || r == '|'
				}) {
					add(fields[0], alias)
				}
			}
		}
	}
	return cfg
}

func (a *App) resolveContainerAlias(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || a == nil || a.state == nil {
		return name
	}
	a.mu.RLock()
	settings := mapValue(a.state.Settings["docker_bot_settings"])
	raw := ""
	if settings != nil {
		raw = stringValue(settings["container_name_mapping"])
	}
	a.mu.RUnlock()
	if raw == "" {
		return name
	}
	cfg := parseContainerAliases(raw)
	if target, ok := cfg.byAlias[strings.ToLower(name)]; ok {
		return target
	}
	return name
}
