package snippet

import (
	"regexp"
	"strings"
)

// VariableScope describes which hierarchy level supplied a template variable's value.
type VariableScope string

const (
	ScopeUnresolved VariableScope = ""
	ScopeBuiltIn    VariableScope = "builtin"
	ScopeGlobal     VariableScope = "global"
	ScopeGroup      VariableScope = "group"
	ScopeHost       VariableScope = "host"
	ScopeOverride   VariableScope = "override"
)

// ResolvedVariable records one {{name}} reference found in a command template.
type ResolvedVariable struct {
	Name  string
	Value string
	Scope VariableScope
}

var namedVarPattern = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_.-]*)\s*\}\}`)

// NamedVariables returns the distinct {{name}} variables referenced in body, in order of first appearance.
func NamedVariables(body string) []string {
	matches := namedVarPattern.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		name := m[1]
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// ResolveVariables resolves all {{name}} tokens in body following the hierarchy:
// builtIn < global < group < host < override.
// Returns the resolved metadata list, the substituted body, and whether any
// referenced variable remains unresolved.
func ResolveVariables(body string, builtIn, global, group, host, override map[string]string) ([]ResolvedVariable, string, bool) {
	names := NamedVariables(body)
	if len(names) == 0 {
		return nil, body, false
	}
	resolved := make([]ResolvedVariable, len(names))
	lookup := make(map[string]string, len(names))
	missing := false
	for i, name := range names {
		rv := ResolvedVariable{Name: name, Scope: ScopeUnresolved}
		if v, ok := builtIn[name]; ok && v != "" {
			rv.Value, rv.Scope = v, ScopeBuiltIn
		}
		if v, ok := global[name]; ok {
			rv.Value, rv.Scope = v, ScopeGlobal
		}
		if v, ok := group[name]; ok {
			rv.Value, rv.Scope = v, ScopeGroup
		}
		if v, ok := host[name]; ok {
			rv.Value, rv.Scope = v, ScopeHost
		}
		if v, ok := override[name]; ok {
			rv.Value, rv.Scope = v, ScopeOverride
		}
		if rv.Scope == ScopeUnresolved {
			missing = true
		} else {
			lookup[name] = rv.Value
		}
		resolved[i] = rv
	}
	rendered := namedVarPattern.ReplaceAllStringFunc(body, func(token string) string {
		m := namedVarPattern.FindStringSubmatch(token)
		if len(m) < 2 {
			return token
		}
		if val, ok := lookup[m[1]]; ok {
			return val
		}
		return token
	})
	return resolved, rendered, missing
}

// ValidVariableName reports whether name is a safe {{var}} identifier.
func ValidVariableName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		return false
	}
	for i, r := range name {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
		isDigit := r >= '0' && r <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit && r != '.' && r != '-' {
			return false
		}
	}
	return true
}
