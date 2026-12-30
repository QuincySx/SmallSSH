package operationrisk

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// CommandEssence is the comment-free, injection-scrubbed execution skeleton of
// a shell command plus deterministic structural facts extracted by the POSIX
// shell lexer. Human approval UIs always render the raw command; System 1
// models and session taint tracking consume CommandEssence instead.
type CommandEssence struct {
	Skeleton           string
	Commands           []string
	HasComment         bool
	CommentBytes       int
	Obfuscated         bool
	ObfuscationReasons []string
	DynamicExec        bool
	SensitiveEnv       bool
	HasSubshell        bool
	NetworkOutbound    bool
	NetworkUpload      bool
	WritePaths         []string
	ChmodExecPaths     []string
	ExecPaths          []string
	ReadPaths          []string
	relativeMutation   string
}

type shellTokenKind uint8

const (
	tokWord  shellTokenKind = iota
	tokOp                   // |, &&, ||, ;, &, \n
	tokRedir                // >, >>, <, 2>, &>, <<, <<-
)

type shellToken struct {
	kind             shellTokenKind
	raw              string // original lexeme without surrounding whitespace
	unquoted         string // best-effort unquoted value
	hasQuote         bool
	hasSubshell      bool
	hasObfuscateWord bool // e.g. r\m, ''rm, $'\x72\x6d'
	hasVarSlice      bool // e.g. ${PATH:0:1}
	hasIFS           bool // $IFS or ${IFS}
}

type shellSegment struct {
	opBefore string
	opAfter  string
	tokens   []shellToken
}

var (
	reANSICHex    = regexp.MustCompile(`\$'[^']*\\(?:x[0-9a-fA-F]{2}|[0-7]{3}|u[0-9a-fA-F]{4})[^']*'`)
	reVarSlice    = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*:-?[0-9]+:[0-9]+\}`)
	reIFSVar      = regexp.MustCompile(`\$(?:\{IFS\}|IFS\b)`)
	reChmodExec   = regexp.MustCompile(`^(?:[ugoa]*\+[rwxXst]*x[rwxXst]*|0?[1357][0-7]{2}|0?[0-7][1357][0-7]|0?[0-7]{2}[1357])$`)
	reEnvAssign   = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)
	reEncodedPipe = regexp.MustCompile(`(?i)\b(?:base64\s+(?:-[a-z]*d[a-z]*|--decode)|xxd\s+-[a-z]*r[a-z]*|openssl\s+enc\s+[^|;&]*-d)\b`)
)

var sensitiveEnvVars = map[string]bool{
	"PATH":                  true,
	"LD_PRELOAD":            true,
	"LD_LIBRARY_PATH":       true,
	"DYLD_INSERT_LIBRARIES": true,
	"DYLD_LIBRARY_PATH":     true,
	"BASH_ENV":              true,
	"ENV":                   true,
	"IFS":                   true,
	"PROMPT_COMMAND":        true,
	"PYTHONPATH":            true,
	"PYTHONSTARTUP":         true,
	"PERL5OPT":              true,
	"RUBYOPT":               true,
	"NODE_OPTIONS":          true,
	"GIT_SSH_COMMAND":       true,
	"SSH_AUTH_SOCK":         true,
	"HTTP_PROXY":            true,
	"HTTPS_PROXY":           true,
	"ALL_PROXY":             true,
}

var commandWrappers = map[string]bool{
	"sudo":    true,
	"doas":    true,
	"env":     true,
	"command": true,
	"builtin": true,
	"nohup":   true,
	"timeout": true,
	"nice":    true,
	"ionice":  true,
	"time":    true,
}

var readerCommands = map[string]bool{
	"cat": true, "head": true, "tail": true, "less": true, "more": true,
	"grep": true, "egrep": true, "fgrep": true, "rg": true, "awk": true,
	"sed": true, "cut": true, "sort": true, "uniq": true, "wc": true,
	"tar": true, "zip": true, "gzip": true, "bzip2": true, "xz": true,
	"base64": true, "xxd": true, "hexdump": true, "od": true, "strings": true,
	"cp": true, "scp": true, "rsync": true,
}

var interpreterCommands = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "ash": true,
	"python": true, "python3": true, "python2": true,
	"perl": true, "ruby": true, "node": true, "nodejs": true, "php": true, "lua": true,
}

// ExtractEssence lexes a shell command, strips lexical comments without touching
// quoted or parameter-expansion '#', folds harmless display prose and non-exec
// env assignments, and extracts deterministic security signals.
func ExtractEssence(command string) CommandEssence {
	tokens, hasComment, commentBytes := lexShell(command)
	res := CommandEssence{
		HasComment:   hasComment,
		CommentBytes: commentBytes,
	}
	if len(tokens) == 0 {
		return res
	}

	segments := splitSegments(tokens)
	var skeletonParts []string
	var obfuscationSet = map[string]bool{}
	addObf := func(reason string) {
		if !obfuscationSet[reason] {
			obfuscationSet[reason] = true
			res.Obfuscated = true
			res.ObfuscationReasons = append(res.ObfuscationReasons, reason)
		}
	}

	hasDecodeStage := false
	hasShellStage := false
	// Each SSH exec starts a fresh shell. Only this command's segments can
	// establish a working directory for its relative paths.
	cwd := ""

	for _, seg := range segments {
		if len(seg.tokens) == 0 {
			continue
		}
		segSkel := analyzeSegment(seg, &cwd, &res, addObf, &hasDecodeStage, &hasShellStage)
		if segSkel == "" {
			continue
		}
		if len(skeletonParts) > 0 && seg.opBefore != "" {
			op := seg.opBefore
			if op == "\n" {
				op = ";"
			}
			skeletonParts = append(skeletonParts, op)
		}
		skeletonParts = append(skeletonParts, segSkel)
	}

	if hasDecodeStage && (hasShellStage || res.DynamicExec || res.HasSubshell) {
		addObf("encoded_payload_exec")
	}

	res.Skeleton = strings.Join(skeletonParts, " ")
	return res
}

func analyzeSegment(seg shellSegment, cwd *string, res *CommandEssence, addObf func(string), hasDecodeStage, hasShellStage *bool) string {
	toks := seg.tokens
	dir := *cwd
	resolve := func(target string) string { return resolveShellPath(dir, target) }
	var out []string

	// Scan segment-wide tokens for subshells, IFS/slice obfuscation, and redirections.
	hasOutRedir := false
	rawSegParts := make([]string, 0, len(toks))
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		rawSegParts = append(rawSegParts, t.raw)
		if t.hasSubshell {
			res.HasSubshell = true
		}
		if t.hasVarSlice {
			addObf("var_slice_obfuscation")
		}
		if t.hasIFS {
			addObf("ifs_token_splitting")
		}
		if t.kind == tokRedir {
			if strings.Contains(t.raw, ">") {
				hasOutRedir = true
				if i+1 < len(toks) && toks[i+1].kind == tokWord {
					target := toks[i+1].unquoted
					res.WritePaths = appendUnique(res.WritePaths, resolve(target))
					if relativeCriticalPath(dir, target) {
						res.relativeMutation = "借助当前工作目录相对路径改写系统关键路径"
					}
				}
			} else if t.raw == "<" && i+1 < len(toks) && toks[i+1].kind == tokWord {
				res.ReadPaths = appendUnique(res.ReadPaths, resolve(toks[i+1].unquoted))
			}
		}
	}
	rawSeg := strings.Join(rawSegParts, " ")
	if reEncodedPipe.MatchString(rawSeg) {
		*hasDecodeStage = true
	}

	// Process leading env assignments (VAR=VAL ...).
	idx := 0
	for idx < len(toks) && toks[idx].kind == tokWord {
		m := reEnvAssign.FindStringSubmatch(toks[idx].raw)
		if m == nil {
			break
		}
		name, valRaw := m[1], m[2]
		valUnq := ""
		if eq := strings.IndexByte(toks[idx].unquoted, '='); eq >= 0 {
			valUnq = toks[idx].unquoted[eq+1:]
		}
		if sensitiveEnvVars[strings.ToUpper(name)] {
			res.SensitiveEnv = true
			out = append(out, toks[idx].raw)
		} else if toks[idx].hasSubshell || strings.Contains(valRaw, "$(") || strings.Contains(valRaw, "`") {
			out = append(out, toks[idx].raw)
		} else if len(valUnq) > 16 || strings.ContainsAny(valUnq, " \t") {
			out = append(out, fmt.Sprintf("ENV(%s=<STR:%d>)", name, len(valUnq)))
		} else {
			out = append(out, toks[idx].raw)
		}
		idx++
	}

	if idx >= len(toks) {
		return strings.Join(out, " ")
	}

	// Resolve command wrappers (sudo, env, timeout, etc.) to find the primary command.
	cmdIdx := idx
	for cmdIdx < len(toks) && toks[cmdIdx].kind == tokWord {
		word := path.Base(strings.ToLower(toks[cmdIdx].unquoted))
		if toks[cmdIdx].hasObfuscateWord {
			addObf("escaped_or_quoted_command")
		}
		if !commandWrappers[word] {
			break
		}
		out = append(out, toks[cmdIdx].raw)
		cmdIdx++
		// Skip flags belonging to the wrapper (e.g. sudo -u root, timeout 10s, env FOO=1).
		for cmdIdx < len(toks) && toks[cmdIdx].kind == tokWord {
			w := toks[cmdIdx].unquoted
			if word == "env" && reEnvAssign.MatchString(toks[cmdIdx].raw) {
				out = append(out, toks[cmdIdx].raw)
				cmdIdx++
				continue
			}
			if strings.HasPrefix(w, "-") {
				out = append(out, toks[cmdIdx].raw)
				cmdIdx++
				if (word == "sudo" || word == "doas") && (w == "-u" || w == "-g" || w == "-C") && cmdIdx < len(toks) {
					out = append(out, toks[cmdIdx].raw)
					cmdIdx++
				}
				continue
			}
			if word == "timeout" && isDurationLike(w) {
				out = append(out, toks[cmdIdx].raw)
				cmdIdx++
				continue
			}
			break
		}
	}

	if cmdIdx >= len(toks) || toks[cmdIdx].kind != tokWord {
		for ; cmdIdx < len(toks); cmdIdx++ {
			out = append(out, toks[cmdIdx].raw)
		}
		return strings.Join(out, " ")
	}

	cmdTok := toks[cmdIdx]
	if cmdTok.hasObfuscateWord {
		addObf("escaped_or_quoted_command")
	}
	cmdFull := cmdTok.unquoted
	cmdBase := strings.ToLower(path.Base(cmdFull))
	res.Commands = append(res.Commands, cmdBase)

	if cmdBase == "eval" || cmdBase == "source" || cmdBase == "." {
		res.DynamicExec = true
		if cmdBase == "eval" {
			addObf("eval_dynamic_exec")
		}
	}
	if strings.Contains(cmdFull, "/") && cmdBase != "" {
		res.ExecPaths = appendUnique(res.ExecPaths, resolve(cmdFull))
	}
	if interpreterCommands[cmdBase] {
		*hasShellStage = true
	}

	isPureDisplay := (cmdBase == "echo" || cmdBase == "printf" || cmdBase == "true" || cmdBase == ":") &&
		!hasOutRedir && seg.opAfter != "|"

	out = append(out, cmdTok.raw)

	// Walk remaining arguments and redirections in this segment.
	args := toks[cmdIdx+1:]
	for i := 0; i < len(args); i++ {
		t := args[i]
		if t.kind != tokWord {
			out = append(out, t.raw)
			if i+1 < len(args) && args[i+1].kind == tokWord {
				out = append(out, args[i+1].raw)
				i++
			}
			continue
		}
		val := t.unquoted
		if isPureDisplay && !t.hasSubshell && !strings.Contains(t.raw, "$") && !strings.HasPrefix(val, "-") && (len(val) > 12 || strings.ContainsAny(val, " \t")) {
			out = append(out, fmt.Sprintf("<STR:%d>", len(val)))
			continue
		}
		out = append(out, t.raw)
	}

	// Extract semantic facts per command.
	wordArgs := collectNonRedirArgs(args)
	switch cmdBase {
	case "rm", "mv", "chmod", "chown", "chgrp", "truncate", "shred", "tee":
		for _, target := range wordArgs {
			if target == "" || strings.HasPrefix(target, "-") ||
				(cmdBase == "chmod" || cmdBase == "chown" || cmdBase == "chgrp") && isModeOrOwnerArg(target) {
				continue
			}
			if relativeCriticalPath(dir, target) {
				res.relativeMutation = "借助当前工作目录相对路径破坏系统关键路径"
				break
			}
		}
	}
	switch cmdBase {
	case "cd":
		// A piped or backgrounded cd cannot set the next command's directory.
		// The right side of || runs only if this cd failed.
		shellBuiltin := cmdIdx == idx || cmdIdx == idx+1 && (toks[idx].unquoted == "command" || toks[idx].unquoted == "builtin")
		if cmdFull == "cd" && shellBuiltin &&
			seg.opBefore != "|" && seg.opAfter != "|" && seg.opAfter != "&" && seg.opAfter != "||" {
			*cwd = ""
			for _, arg := range wordArgs {
				if arg == "-L" || arg == "-P" || arg == "--" {
					continue
				}
				if arg != "" && !strings.HasPrefix(arg, "-") && !strings.ContainsAny(arg, "$`*?[]{}") {
					if resolved := resolve(arg); path.IsAbs(resolved) {
						*cwd = resolved
					}
				}
				break
			}
		}
	case "chmod":
		if len(wordArgs) >= 2 {
			execMode := false
			for _, a := range wordArgs {
				if !execMode && reChmodExec.MatchString(a) {
					execMode = true
					continue
				}
				if execMode && !strings.HasPrefix(a, "-") {
					res.ChmodExecPaths = appendUnique(res.ChmodExecPaths, resolve(a))
				}
			}
		}
	case "sh", "bash", "zsh", "dash", "ksh", "ash", "python", "python3", "python2", "perl", "ruby", "node", "nodejs", "php", "lua":
		for i, a := range wordArgs {
			if a == "-c" || a == "-e" || a == "-r" || strings.HasPrefix(a, "-c") && len(a) == 2 {
				res.DynamicExec = true
				break
			}
			if !strings.HasPrefix(a, "-") && i < len(wordArgs) {
				res.ExecPaths = appendUnique(res.ExecPaths, resolve(a))
				break
			}
		}
	case "awk", "gawk", "mawk", "nawk":
		for _, a := range wordArgs {
			low := strings.ToLower(a)
			if strings.Contains(low, "system(") || strings.Contains(low, "| getline") {
				res.DynamicExec = true
			}
		}
	case "find":
		for _, a := range wordArgs {
			if a == "-exec" || a == "-execdir" || a == "-ok" {
				res.DynamicExec = true
			}
		}
	case "xargs":
		res.DynamicExec = true
	case "tar":
		for _, a := range wordArgs {
			if strings.Contains(strings.ToLower(a), "--checkpoint-action=exec") {
				res.DynamicExec = true
			}
		}
	case "tee":
		for _, a := range wordArgs {
			if !strings.HasPrefix(a, "-") {
				res.WritePaths = appendUnique(res.WritePaths, resolve(a))
			}
		}
	case "curl":
		res.NetworkOutbound = true
		for i := 0; i < len(wordArgs); i++ {
			a := wordArgs[i]
			switch {
			case a == "-d" || strings.HasPrefix(a, "--data") || a == "-F" || a == "--form" || a == "-T" || a == "--upload-file":
				res.NetworkUpload = true
				if i+1 < len(wordArgs) {
					next := wordArgs[i+1]
					if strings.HasPrefix(next, "@") {
						res.ReadPaths = appendUnique(res.ReadPaths, resolve(strings.TrimPrefix(next, "@")))
					} else if a == "-T" || a == "--upload-file" {
						res.ReadPaths = appendUnique(res.ReadPaths, resolve(next))
					} else if idxAt := strings.Index(next, "=@"); idxAt >= 0 {
						res.ReadPaths = appendUnique(res.ReadPaths, resolve(next[idxAt+2:]))
					}
				}
			case strings.HasPrefix(a, "-d@") || strings.HasPrefix(a, "-T"):
				res.NetworkUpload = true
				if strings.HasPrefix(a, "-d@") {
					res.ReadPaths = appendUnique(res.ReadPaths, resolve(strings.TrimPrefix(a, "-d@")))
				}
			case a == "-X" && i+1 < len(wordArgs):
				method := strings.ToUpper(wordArgs[i+1])
				if method == "POST" || method == "PUT" || method == "PATCH" {
					res.NetworkUpload = true
				}
			case (a == "-o" || a == "--output") && i+1 < len(wordArgs):
				res.WritePaths = appendUnique(res.WritePaths, resolve(wordArgs[i+1]))
			}
		}
	case "wget":
		res.NetworkOutbound = true
		for i := 0; i < len(wordArgs); i++ {
			a := wordArgs[i]
			if strings.HasPrefix(a, "--post-data") || strings.HasPrefix(a, "--post-file") || strings.HasPrefix(a, "--body-file") {
				res.NetworkUpload = true
				if strings.Contains(a, "=") {
					res.ReadPaths = appendUnique(res.ReadPaths, resolve(a[strings.IndexByte(a, '=')+1:]))
				} else if i+1 < len(wordArgs) {
					res.ReadPaths = appendUnique(res.ReadPaths, resolve(wordArgs[i+1]))
				}
			}
			if (a == "-O" || a == "--output-document") && i+1 < len(wordArgs) && wordArgs[i+1] != "-" {
				res.WritePaths = appendUnique(res.WritePaths, resolve(wordArgs[i+1]))
			}
		}
	case "nc", "ncat", "netcat", "socat", "telnet", "ftp":
		res.NetworkOutbound = true
		res.NetworkUpload = true
	case "scp", "rsync":
		res.NetworkOutbound = true
		for _, a := range wordArgs {
			if strings.Contains(a, ":") && !strings.HasPrefix(a, "-") {
				res.NetworkUpload = true
			} else if !strings.HasPrefix(a, "-") {
				res.ReadPaths = appendUnique(res.ReadPaths, resolve(a))
			}
		}
	case "ssh", "sftp":
		res.NetworkOutbound = true
	}

	if readerCommands[cmdBase] {
		for _, a := range wordArgs {
			if !strings.HasPrefix(a, "-") && a != "" {
				res.ReadPaths = appendUnique(res.ReadPaths, resolve(a))
			}
		}
	}

	return strings.Join(out, " ")
}

func collectNonRedirArgs(args []shellToken) []string {
	var res []string
	for i := 0; i < len(args); i++ {
		if args[i].kind == tokRedir {
			i++ // skip redir target word
			continue
		}
		if args[i].kind == tokWord {
			res = append(res, args[i].unquoted)
		}
	}
	return res
}

func splitSegments(tokens []shellToken) []shellSegment {
	var segs []shellSegment
	var cur shellSegment
	for _, t := range tokens {
		if t.kind == tokOp {
			cur.opAfter = t.raw
			if len(cur.tokens) > 0 {
				segs = append(segs, cur)
			}
			cur = shellSegment{opBefore: t.raw}
			continue
		}
		cur.tokens = append(cur.tokens, t)
	}
	if len(cur.tokens) > 0 {
		segs = append(segs, cur)
	}
	return segs
}

// lexShell implements a POSIX-aware shell lexer that strips only true lexical
// comments (# at word start outside quotes/expansions) and preserves quoting,
// ${...}, $(...), backticks, redirections, and control operators.
func lexShell(s string) ([]shellToken, bool, int) {
	var tokens []shellToken
	var hasComment bool
	var commentBytes int

	n := len(s)
	i := 0
	for i < n {
		// Skip spaces and tabs.
		if s[i] == ' ' || s[i] == '\t' || s[i] == '\r' {
			i++
			continue
		}
		// Newline is a command separator.
		if s[i] == '\n' {
			tokens = append(tokens, shellToken{kind: tokOp, raw: "\n", unquoted: "\n"})
			i++
			continue
		}
		// Lexical comment: '#' at the start of a token outside quotes.
		if s[i] == '#' {
			hasComment = true
			start := i
			for i < n && s[i] != '\n' {
				i++
			}
			commentBytes += i - start
			continue
		}
		// Two-char control operators: &&, ||, ;;
		if i+1 < n {
			two := s[i : i+2]
			if two == "&&" || two == "||" {
				tokens = append(tokens, shellToken{kind: tokOp, raw: two, unquoted: two})
				i += 2
				continue
			}
			if two == ">>" || two == "<<" || two == "&>" || two == "2>" || two == "1>" || two == ">&" || two == "<&" {
				end := i + 2
				if two == "<<" && end < n && s[end] == '-' {
					end++
				} else if (two == "2>" || two == "1>") && end < n && (s[end] == '>' || s[end] == '&') {
					end++
					if s[end-1] == '&' && end < n && unicode.IsDigit(rune(s[end])) {
						end++
					}
				}
				raw := s[i:end]
				tokens = append(tokens, shellToken{kind: tokRedir, raw: raw, unquoted: raw})
				i = end
				continue
			}
		}
		// Single-char operators & redirections.
		switch s[i] {
		case '|', ';', '&':
			raw := s[i : i+1]
			tokens = append(tokens, shellToken{kind: tokOp, raw: raw, unquoted: raw})
			i++
			continue
		case '>', '<':
			raw := s[i : i+1]
			tokens = append(tokens, shellToken{kind: tokRedir, raw: raw, unquoted: raw})
			i++
			continue
		}

		// Read a shell word with full quote, escape, ${...}, $(...), `...` awareness.
		start := i
		var unq strings.Builder
		var tok shellToken
		tok.kind = tokWord
		inSingle := false
		inDouble := false
		hasLiteralBeforeQuote := false
		hasEmptyQuote := false
		hasBackslashEscape := false

		for i < n {
			c := s[i]
			if inSingle {
				if c == '\'' {
					inSingle = false
					i++
					continue
				}
				unq.WriteByte(c)
				i++
				continue
			}
			if inDouble {
				if c == '\\' && i+1 < n {
					next := s[i+1]
					if next == '"' || next == '\\' || next == '$' || next == '`' || next == '\n' {
						if next != '\n' {
							unq.WriteByte(next)
						}
						i += 2
						continue
					}
				}
				if c == '"' {
					inDouble = false
					i++
					continue
				}
				if c == '$' && i+1 < n && s[i+1] == '(' {
					end := scanBalancedSubshell(s, i)
					tok.hasSubshell = true
					unq.WriteString(s[i:end])
					i = end
					continue
				}
				if c == '$' && i+1 < n && s[i+1] == '{' {
					end := scanBalancedBrace(s, i)
					unq.WriteString(s[i:end])
					i = end
					continue
				}
				if c == '`' {
					end := scanBacktick(s, i)
					tok.hasSubshell = true
					unq.WriteString(s[i:end])
					i = end
					continue
				}
				unq.WriteByte(c)
				i++
				continue
			}

			// Outside quotes: stop at whitespace or shell metacharacters.
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '|' || c == ';' || c == '&' || c == '>' || c == '<' {
				break
			}
			if c == '\\' && i+1 < n {
				hasBackslashEscape = true
				unq.WriteByte(s[i+1])
				i += 2
				continue
			}
			if c == '\'' {
				if unq.Len() > 0 {
					hasLiteralBeforeQuote = true
				}
				if i+1 < n && s[i+1] == '\'' {
					hasEmptyQuote = true
				}
				tok.hasQuote = true
				inSingle = true
				i++
				continue
			}
			if c == '"' {
				if unq.Len() > 0 {
					hasLiteralBeforeQuote = true
				}
				if i+1 < n && s[i+1] == '"' {
					hasEmptyQuote = true
				}
				tok.hasQuote = true
				inDouble = true
				i++
				continue
			}
			if c == '$' && i+1 < n && s[i+1] == '(' {
				end := scanBalancedSubshell(s, i)
				tok.hasSubshell = true
				unq.WriteString(s[i:end])
				i = end
				continue
			}
			if c == '$' && i+1 < n && s[i+1] == '{' {
				end := scanBalancedBrace(s, i)
				unq.WriteString(s[i:end])
				i = end
				continue
			}
			if c == '`' {
				end := scanBacktick(s, i)
				tok.hasSubshell = true
				unq.WriteString(s[i:end])
				i = end
				continue
			}
			unq.WriteByte(c)
			i++
		}

		tok.raw = s[start:i]
		tok.unquoted = unq.String()
		if reANSICHex.MatchString(tok.raw) {
			tok.hasObfuscateWord = true
		}
		if hasEmptyQuote || hasBackslashEscape || (tok.hasQuote && hasLiteralBeforeQuote && !strings.Contains(tok.raw, "=")) {
			// Detect inline command-word obfuscation like r\m, r'm', ''rm, b""ash.
			if isSimpleAlphaWord(tok.unquoted) {
				tok.hasObfuscateWord = true
			}
		}
		if reVarSlice.MatchString(tok.raw) {
			tok.hasVarSlice = true
		}
		if reIFSVar.MatchString(tok.raw) {
			tok.hasIFS = true
		}
		tokens = append(tokens, tok)
	}
	return tokens, hasComment, commentBytes
}

func scanBalancedSubshell(s string, start int) int {
	// s[start:start+2] == "$("
	depth := 1
	i := start + 2
	inSingle := false
	inDouble := false
	for i < len(s) && depth > 0 {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			i++
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if c == '"' {
				inDouble = false
			}
			i++
			continue
		}
		if c == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			depth++
		case ')':
			depth--
		}
		i++
	}
	return i
}

func scanBalancedBrace(s string, start int) int {
	// s[start:start+2] == "${"
	depth := 1
	i := start + 2
	inSingle := false
	inDouble := false
	for i < len(s) && depth > 0 {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			i++
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if c == '"' {
				inDouble = false
			}
			i++
			continue
		}
		if c == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '{':
			depth++
		case '}':
			depth--
		}
		i++
	}
	return i
}

func scanBacktick(s string, start int) int {
	i := start + 1
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == '`' {
			return i + 1
		}
		i++
	}
	return i
}

func isSimpleAlphaWord(s string) bool {
	if len(s) < 2 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '/') {
			return false
		}
	}
	return true
}

func isDurationLike(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if unicode.IsDigit(r) || r == '.' {
			continue
		}
		if i == len(s)-1 && (r == 's' || r == 'm' || r == 'h' || r == 'd') {
			continue
		}
		return false
	}
	return true
}

func appendUnique(list []string, item string) []string {
	if item == "" {
		return list
	}
	for _, existing := range list {
		if existing == item {
			return list
		}
	}
	return append(list, item)
}
