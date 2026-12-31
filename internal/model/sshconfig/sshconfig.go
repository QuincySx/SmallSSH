// Package sshconfig parses and exports OpenSSH client configuration files
// (~/.ssh/config) without reading or emitting credentials.
package sshconfig

import (
	"bufio"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

// Entry represents a concrete SSH host entry parsed from an OpenSSH config file.
type Entry struct {
	Alias        string
	HostName     string
	Port         int
	User         string
	IdentityFile string
	ProxyJump    string
}

// ParseResult returns concrete host entries alongside non-fatal diagnostics
// (such as skipped wildcards, unsupported Include directives, or invalid ports).
type ParseResult struct {
	Entries     []Entry
	Diagnostics []string
}

// ExportEntry describes the non-secret SSH metadata written to an OpenSSH config file.
type ExportEntry struct {
	Alias     string
	HostName  string
	Port      int
	User      string
	ProxyJump string
}

type hostBlock struct {
	patterns []string
	values   map[string]string
}

// Parse reads an OpenSSH config stream and extracts concrete Host entries.
// Global defaults from "Host *" blocks are inherited by concrete entries.
// Wildcard patterns, negated patterns, Match blocks, and Include directives
// are never expanded blindly and are reported via Diagnostics.
func Parse(r io.Reader, defaultUser, homeDir string) (ParseResult, error) {
	var res ParseResult
	scanner := bufio.NewScanner(io.LimitReader(r, 4<<20))
	scanner.Buffer(make([]byte, 0, 16<<10), 256<<10)

	globalDefaults := map[string]string{}
	var blocks []*hostBlock
	var current *hostBlock
	inMatch := false

	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(stripComment(scanner.Text()))
		if line == "" {
			continue
		}
		key, val, ok := splitDirective(line)
		if !ok {
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("第 %d 行语法无法识别，已跳过", lineNo))
			continue
		}
		lower := strings.ToLower(key)
		switch lower {
		case "match":
			inMatch = true
			current = nil
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("第 %d 行 Match 规则暂不导入，已跳过", lineNo))
		case "include":
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("第 %d 行 Include 指令未自动读取：%s", lineNo, val))
		case "host":
			inMatch = false
			patterns := splitFields(val)
			if len(patterns) == 0 {
				current = nil
				continue
			}
			current = &hostBlock{patterns: patterns, values: map[string]string{}}
			blocks = append(blocks, current)
		default:
			if inMatch {
				continue
			}
			target := globalDefaults
			if current != nil {
				target = current.values
			}
			// OpenSSH applies the first obtained value for each parameter.
			if _, exists := target[lower]; !exists {
				target[lower] = unquote(val)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return res, err
	}

	// Collect defaults from "Host *" blocks (first value wins per OpenSSH rules).
	starDefaults := map[string]string{}
	for k, v := range globalDefaults {
		starDefaults[k] = v
	}
	for _, b := range blocks {
		for _, p := range b.patterns {
			if p == "*" {
				for k, v := range b.values {
					if _, exists := starDefaults[k]; !exists {
						starDefaults[k] = v
					}
				}
			}
		}
	}

	seen := map[string]int{}
	for _, b := range blocks {
		for _, pattern := range b.patterns {
			if pattern == "*" {
				continue
			}
			if strings.ContainsAny(pattern, "*?!") {
				res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("跳过通配符主机：%s", pattern))
				continue
			}
			lookup := func(k string) string {
				if v, ok := b.values[k]; ok && v != "" {
					return v
				}
				return starDefaults[k]
			}
			if idx, exists := seen[pattern]; exists {
				// Merge missing fields from subsequent Host blocks with the same alias (first value wins).
				existing := &res.Entries[idx]
				if existing.HostName == existing.Alias {
					if hn := lookup("hostname"); hn != "" {
						existing.HostName = hn
					}
				}
				if existing.Port == 22 {
					if ps := lookup("port"); ps != "" {
						if p, err := strconv.Atoi(ps); err == nil && p >= 1 && p <= 65535 {
							existing.Port = p
						}
					}
				}
				if existing.User == defaultUser || existing.User == "" {
					if u := lookup("user"); u != "" {
						existing.User = u
					}
				}
				if existing.IdentityFile == "" {
					if id := lookup("identityfile"); id != "" {
						existing.IdentityFile = expandHome(id, homeDir)
					}
				}
				if existing.ProxyJump == "" {
					if pj := lookup("proxyjump"); pj != "" && !strings.EqualFold(pj, "none") {
						existing.ProxyJump = pj
					}
				}
				continue
			}

			port := 22
			if ps := lookup("port"); ps != "" {
				p, err := strconv.Atoi(ps)
				if err != nil || p < 1 || p > 65535 {
					res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("主机 %s 的端口无效（%s），已使用默认 22", pattern, ps))
				} else {
					port = p
				}
			}
			hostName := lookup("hostname")
			if hostName == "" {
				hostName = pattern
			}
			user := lookup("user")
			if user == "" {
				user = defaultUser
			}
			identity := ""
			if id := lookup("identityfile"); id != "" {
				identity = expandHome(id, homeDir)
			}
			proxyJump := lookup("proxyjump")
			if strings.EqualFold(proxyJump, "none") {
				proxyJump = ""
			}
			seen[pattern] = len(res.Entries)
			res.Entries = append(res.Entries, Entry{
				Alias:        pattern,
				HostName:     hostName,
				Port:         port,
				User:         user,
				IdentityFile: identity,
				ProxyJump:    proxyJump,
			})
		}
	}
	return res, nil
}

// Format renders non-secret SSH entries into an OpenSSH config file.
func Format(entries []ExportEntry) string {
	var b strings.Builder
	b.WriteString("# Exported by SmallSSH (non-secret SSH connection metadata only)\n")
	for _, e := range entries {
		alias := sanitizeToken(e.Alias)
		hostName := sanitizeToken(e.HostName)
		if alias == "" || hostName == "" {
			continue
		}
		b.WriteString("\nHost ")
		b.WriteString(alias)
		b.WriteString("\n    HostName ")
		b.WriteString(hostName)
		b.WriteByte('\n')
		if e.Port > 0 && e.Port != 22 && e.Port <= 65535 {
			fmt.Fprintf(&b, "    Port %d\n", e.Port)
		}
		if user := sanitizeToken(e.User); user != "" {
			b.WriteString("    User ")
			b.WriteString(user)
			b.WriteByte('\n')
		}
		if pj := sanitizeToken(e.ProxyJump); pj != "" {
			b.WriteString("    ProxyJump ")
			b.WriteString(pj)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func sanitizeToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var out strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '#' || r == '"' || r == '\'' {
			continue
		}
		if r == ' ' || r == '\t' {
			out.WriteByte('-')
			continue
		}
		out.WriteRune(r)
	}
	return strings.Trim(out.String(), "-")
}

func stripComment(line string) string {
	// Per ssh_config(5), '#' starts a comment at the beginning of a line (or
	// preceded by whitespace outside quotes); preserve '#' inside file paths.
	inQuote := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuote = !inQuote
		case '#':
			if !inQuote && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
				return line[:i]
			}
		}
	}
	return line
}

func splitDirective(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", "", false
	}
	idx := strings.IndexAny(line, " \t=")
	if idx <= 0 {
		return "", "", false
	}
	key := line[:idx]
	rest := strings.TrimSpace(line[idx:])
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimSpace(rest[1:])
	}
	if rest == "" {
		return "", "", false
	}
	return key, rest, true
}

func splitFields(val string) []string {
	var fields []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if !inQuote && (c == ' ' || c == '\t') {
			if cur.Len() > 0 {
				fields = append(fields, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		fields = append(fields, cur.String())
	}
	return fields
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1]
	}
	return v
}

func expandHome(p, homeDir string) string {
	if homeDir == "" {
		return p
	}
	if p == "~" {
		return homeDir
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(homeDir, p[2:])
	}
	return p
}
