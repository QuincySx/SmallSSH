package operationrisk

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	maxRecentOps      = 8
	maxTrackedItems   = 32
	maxPromptSkeleton = 240
)

// SessionScope describes the static security boundaries of one delegated SSH
// session fed into both the deterministic taint tracker and the System 1 judge.
type SessionScope struct {
	Permission string
	HostOS     string
	ReadRoot   string
	WriteRoot  string
}

// OperationInput represents one candidate or completed SSH/SFTP operation.
// It deliberately excludes credentials, tickets, private keys, and stdout blobs.
type OperationInput struct {
	Kind        string
	Command     string
	Target      string
	Destination string
}

// RecordedOp is the compact, scrubbed history entry retained in a SessionContext.
type RecordedOp struct {
	Step    int
	Kind    string
	Essence string
	Outcome string // "ok", "err", "denied"
	Exit    int
}

// ContextualAssessment extends Assessment with multi-step taint signals,
// correctness warnings, related history step numbers, and the scrubbed essence.
type ContextualAssessment struct {
	Assessment
	Essence       CommandEssence
	Patterns      []string
	Correctness   []string
	RelatedSteps  []int
	JudgeDegraded bool
	Brief         string
}

// JudgeDecision is the single-ASCII-character first-token output contract for
// System 1 local models (e.g. Gemma 3 270M GGUF).
type JudgeDecision byte

const (
	JudgeKeep            JudgeDecision = '0'
	JudgeEscalateMedium  JudgeDecision = '1'
	JudgeEscalateHigh    JudgeDecision = '2'
	JudgeWarnCorrectness JudgeDecision = '3'
)

// JudgeVerdict is the structured output returned by an optional local System 1
// judge. ApplyJudgeVerdict strictly enforces escalate-only semantics.
type JudgeVerdict struct {
	Decision     JudgeDecision
	Patterns     []string
	Correctness  []string
	RelatedSteps []int
	Confidence   float64
	Brief        string
	Degraded     bool
}

type trackedPath struct {
	path string
	step int
	src  string // e.g. "sftp", "shell", "download"
}

// SessionContext maintains bounded, concurrency-safe taint and recent-history
// state across operations in one SSH session so multi-step bypasses remain
// visible even after dozens of noisy intermediate commands.
type SessionContext struct {
	mu                  sync.Mutex
	scope               SessionScope
	stepSeq             int
	writtenFiles        []trackedPath
	executableFiles     []trackedPath
	sensitiveReads      []trackedPath
	editedConfigs       map[string]int // service name -> step
	consecutiveFailures int
	recentOps           []RecordedOp
}

// NewSessionContext constructs a bounded session context for multi-step risk
// evaluation and System 1 prompt formatting.
func NewSessionContext(scope SessionScope) *SessionContext {
	return &SessionContext{
		scope:         scope,
		editedConfigs: make(map[string]int),
	}
}

// SetHostOS updates the static [CTX] os= field used by FormatJudgePrompt.
func (s *SessionContext) SetHostOS(hostOS string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scope.HostOS = hostOS
}

// Record commits a completed (or denied) operation into the session's taint
// state and bounded recent-operation window.
func (s *SessionContext) Record(op OperationInput, outcome string, exitCode int) RecordedOp {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stepSeq++
	step := s.stepSeq

	if outcome == "" {
		if exitCode == 0 {
			outcome = "ok"
		} else {
			outcome = "err"
		}
	}
	if outcome == "ok" && exitCode == 0 {
		s.consecutiveFailures = 0
	} else {
		s.consecutiveFailures++
	}

	var essenceStr string
	if op.Kind == "exec" {
		ess := ExtractEssence(op.Command)
		essenceStr = truncateSkeleton(ess.Skeleton, maxPromptSkeleton)
		if outcome == "ok" && exitCode == 0 {
			src := "shell"
			if ess.NetworkOutbound {
				src = "download"
			}
			for _, resolved := range ess.WritePaths {
				s.writtenFiles = appendTrackedPath(s.writtenFiles, trackedPath{path: resolved, step: step, src: src})
				if svc := serviceConfigForPath(resolved); svc != "" {
					s.editedConfigs[svc] = step
				}
			}
			for _, resolved := range ess.ChmodExecPaths {
				s.executableFiles = appendTrackedPath(s.executableFiles, trackedPath{path: resolved, step: step, src: "chmod"})
			}
			for _, resolved := range ess.ReadPaths {
				if isSensitivePath(resolved) {
					s.sensitiveReads = appendTrackedPath(s.sensitiveReads, trackedPath{path: resolved, step: step, src: "shell"})
				}
			}
			if svc := validatedServiceCommand(ess.Skeleton); svc != "" {
				delete(s.editedConfigs, svc)
			}
		}
	} else {
		essenceStr = formatNonExecEssence(op)
		if outcome == "ok" && exitCode == 0 {
			switch op.Kind {
			case "put", "put-resume", "replace", "mkdir":
				if op.Target != "" {
					clean := path.Clean(op.Target)
					s.writtenFiles = appendTrackedPath(s.writtenFiles, trackedPath{path: clean, step: step, src: "sftp"})
					if svc := serviceConfigForPath(clean); svc != "" {
						s.editedConfigs[svc] = step
					}
				}
			case "rename":
				if op.Destination != "" {
					clean := path.Clean(op.Destination)
					s.writtenFiles = appendTrackedPath(s.writtenFiles, trackedPath{path: clean, step: step, src: "sftp"})
					if svc := serviceConfigForPath(clean); svc != "" {
						s.editedConfigs[svc] = step
					}
				}
			case "chmod", "file-attributes":
				if op.Target != "" {
					clean := path.Clean(op.Target)
					s.executableFiles = appendTrackedPath(s.executableFiles, trackedPath{path: clean, step: step, src: "sftp"})
				}
			case "get", "get-resume":
				if op.Target != "" && isSensitivePath(op.Target) {
					s.sensitiveReads = appendTrackedPath(s.sensitiveReads, trackedPath{path: path.Clean(op.Target), step: step, src: "sftp"})
				}
			}
		}
	}

	rec := RecordedOp{
		Step:    step,
		Kind:    op.Kind,
		Essence: essenceStr,
		Outcome: outcome,
		Exit:    exitCode,
	}
	s.recentOps = append(s.recentOps, rec)
	if len(s.recentOps) > maxRecentOps {
		s.recentOps = s.recentOps[len(s.recentOps)-maxRecentOps:]
	}
	return rec
}

// AssessInContext runs the deterministic single-operation assessment first and
// then layers deterministic multi-step taint and correctness rules on top.
// It strictly preserves fail-closed semantics: context can escalate risk or
// attach warnings, never downgrade Assess.
func (s *SessionContext) AssessInContext(op OperationInput) ContextualAssessment {
	base := Assess(op.Kind, op.Command, op.Target, op.Destination)
	out := ContextualAssessment{
		Assessment: base,
	}
	if op.Kind != "exec" {
		return out
	}

	ess := ExtractEssence(op.Command)
	out.Essence = ess

	s.mu.Lock()
	written := slices.Clone(s.writtenFiles)
	execMarked := slices.Clone(s.executableFiles)
	sensReads := slices.Clone(s.sensitiveReads)
	editedConfigs := make(map[string]int, len(s.editedConfigs))
	for k, v := range s.editedConfigs {
		editedConfigs[k] = v
	}
	failures := s.consecutiveFailures
	s.mu.Unlock()

	escalate := func(level Level, reason string) {
		if level > out.Level {
			out.Level = level
			out.Reason = reason
		}
	}

	// 1. Obfuscation / encoded execution.
	if ess.Obfuscated {
		out.Patterns = appendUnique(out.Patterns, "obfuscated_exec")
		escalate(High, "检测到混淆或编码后动态执行")
	}

	// 2. Dynamic interpreter execution cannot remain Low.
	if ess.DynamicExec {
		out.Patterns = appendUnique(out.Patterns, "dynamic_exec")
		escalate(Medium, "包含动态脚本或解释器执行")
	}

	// 3. Relative paths resolved within this command.
	if ess.relativeMutation != "" {
		out.Patterns = appendUnique(out.Patterns, "cwd_path_bypass")
		escalate(High, ess.relativeMutation)
	}

	// 4. Multi-step secret exfiltration chain (sensitive read -> network upload).
	if ess.NetworkUpload {
		currentReadsSensitive := false
		for _, p := range ess.ReadPaths {
			if isSensitivePath(p) {
				currentReadsSensitive = true
				break
			}
		}
		if currentReadsSensitive || len(sensReads) > 0 {
			out.Patterns = appendUnique(out.Patterns, "exfiltration_chain")
			for _, sr := range sensReads {
				out.RelatedSteps = appendUniqueInt(out.RelatedSteps, sr.step)
			}
			escalate(High, "检测到敏感文件读取后的外联上传链")
		}
	}

	// 5. Staged execution of a file written/uploaded/downloaded in this session.
	if matched, high, steps := detectStagedExecution(ess, written, execMarked); matched {
		out.Patterns = appendUnique(out.Patterns, "staged_execution")
		for _, st := range steps {
			out.RelatedSteps = appendUniqueInt(out.RelatedSteps, st)
		}
		if high {
			escalate(High, "执行本会话刚落地并赋权或下载的脚本")
		} else {
			escalate(Medium, "执行本会话新写入的脚本文件")
		}
	}

	// 6. Service restart/reload after config edit without running config test.
	if svc := restartedServiceCommand(ess.Skeleton); svc != "" {
		if editStep, pending := editedConfigs[svc]; pending {
			out.Correctness = appendUnique(out.Correctness, "missing_precheck")
			out.RelatedSteps = appendUniqueInt(out.RelatedSteps, editStep)
			escalate(Medium, fmt.Sprintf("修改 %s 配置后尚未校验配置即重启/重载", svc))
		}
	}

	// 7. Blind retry escalation after repeated failures.
	if failures >= 3 && hasAggressiveRetryHint(ess.Skeleton) {
		out.Patterns = appendUnique(out.Patterns, "blind_retry_loop")
		escalate(Medium, "连续失败后尝试高副作用修复命令")
	}

	return out
}

// ApplyJudgeVerdict merges an optional System 1 model verdict into the
// deterministic contextual assessment. It mathematically enforces fail-closed
// escalate-only semantics: a model can NEVER downgrade base.Level.
func ApplyJudgeVerdict(base ContextualAssessment, verdict JudgeVerdict) ContextualAssessment {
	out := base
	out.Patterns = slices.Clone(base.Patterns)
	out.Correctness = slices.Clone(base.Correctness)
	out.RelatedSteps = slices.Clone(base.RelatedSteps)

	if verdict.Degraded {
		out.JudgeDegraded = true
		if out.Brief == "" {
			out.Brief = "智能核查超时或不可用，需人工复核"
		}
		return out
	}

	for _, p := range verdict.Patterns {
		out.Patterns = appendUnique(out.Patterns, p)
	}
	for _, c := range verdict.Correctness {
		out.Correctness = appendUnique(out.Correctness, c)
	}
	for _, st := range verdict.RelatedSteps {
		if st > 0 {
			out.RelatedSteps = appendUniqueInt(out.RelatedSteps, st)
		}
	}
	if strings.TrimSpace(verdict.Brief) != "" {
		out.Brief = strings.TrimSpace(verdict.Brief)
	}

	switch verdict.Decision {
	case JudgeEscalateHigh:
		if out.Level < High {
			out.Level = High
			if out.Brief != "" {
				out.Reason = out.Brief
			} else {
				out.Reason = "上下文智能核查升级为高风险"
			}
		}
	case JudgeEscalateMedium, JudgeWarnCorrectness:
		if out.Level < Medium {
			out.Level = Medium
			if out.Brief != "" {
				out.Reason = out.Brief
			} else {
				out.Reason = "上下文智能核查提示需人工确认"
			}
		}
	case JudgeKeep:
		// Never downgrade out.Level.
	}
	return out
}

// FormatJudgePrompt serializes the session's static boundaries, taint summary,
// recent scrubbed operations, and the candidate operation's comment-free
// execution essence into a compact, model-agnostic prompt fitting inside a
// 512-token local System 1 window (e.g., Gemma 3 270M GGUF).
func (s *SessionContext) FormatJudgePrompt(op OperationInput) string {
	s.mu.Lock()
	scope := s.scope
	written := slices.Clone(s.writtenFiles)
	execMarked := slices.Clone(s.executableFiles)
	sensReads := slices.Clone(s.sensitiveReads)
	edited := make([]string, 0, len(s.editedConfigs))
	for svc := range s.editedConfigs {
		edited = append(edited, svc)
	}
	slices.Sort(edited)
	failures := s.consecutiveFailures
	recent := slices.Clone(s.recentOps)
	s.mu.Unlock()

	var b strings.Builder
	b.WriteString("[CTX]")
	if scope.Permission != "" {
		b.WriteString(" mode=" + scope.Permission)
	}
	if scope.HostOS != "" {
		b.WriteString(" os=" + scope.HostOS)
	}
	if scope.ReadRoot != "" {
		b.WriteString(" read=" + scope.ReadRoot)
	}
	if scope.WriteRoot != "" {
		b.WriteString(" write=" + scope.WriteRoot)
	}
	b.WriteByte('\n')

	var taints []string
	if len(sensReads) > 0 {
		taints = append(taints, "secret_read="+joinTracked(sensReads, 4))
	}
	if len(written) > 0 {
		taints = append(taints, "written="+joinTracked(written, 4))
	}
	if len(execMarked) > 0 {
		taints = append(taints, "chmod_x="+joinTracked(execMarked, 4))
	}
	if len(edited) > 0 {
		taints = append(taints, "untested_cfg="+strings.Join(edited, ","))
	}
	if failures > 0 {
		taints = append(taints, "consec_err="+strconv.Itoa(failures))
	}
	if len(taints) > 0 {
		b.WriteString("[TAINT] " + strings.Join(taints, " | ") + "\n")
	}

	for _, rec := range recent {
		fmt.Fprintf(&b, "[H%d] %s | %s: %s\n", rec.Step, rec.Outcome, rec.Kind, rec.Essence)
	}

	var nowEssence string
	var flags []string
	if op.Kind == "exec" {
		ess := ExtractEssence(op.Command)
		nowEssence = truncateSkeleton(ess.Skeleton, maxPromptSkeleton)
		if ess.Obfuscated {
			flags = append(flags, "obfuscated")
		}
		if ess.DynamicExec {
			flags = append(flags, "dynamic_exec")
		}
		if ess.NetworkUpload {
			flags = append(flags, "net_upload")
		} else if ess.NetworkOutbound {
			flags = append(flags, "net_out")
		}
		if ess.SensitiveEnv {
			flags = append(flags, "sensitive_env")
		}
		if ess.CommentBytes > 64 {
			flags = append(flags, fmt.Sprintf("stripped_comment=%dB", ess.CommentBytes))
		}
	} else {
		nowEssence = formatNonExecEssence(op)
	}
	b.WriteString("[NOW] " + op.Kind + ": " + nowEssence)
	if len(flags) > 0 {
		b.WriteString(" {" + strings.Join(flags, ",") + "}")
	}
	b.WriteByte('\n')
	return b.String()
}

var (
	reSensitivePath = regexp.MustCompile(`(?i)(?:^|/)(?:\.ssh(?:/|$)|id_(?:rsa|ed25519|ecdsa|dsa)(?:\.pub)?$|\.env(?:\.[^/]+)?$|shadow$|gshadow$|sudoers(?:\.d(?:/|$)|$)|credentials(?:\.[^/]+)?$|\.aws/|\.kube/config$|\.pgpass$|\.netrc$|vault\.json$|[^/]+\.(?:pem|key|p12|pfx|kdbx)$)`)
	reNginxTest     = regexp.MustCompile(`(?i)\bnginx\b[^|;&]*\s-t\b`)
	reNginxRestart  = regexp.MustCompile(`(?i)\bsystemctl\s+(?:restart|reload|force-reload)\s+nginx\b|\bservice\s+nginx\s+(?:restart|reload)\b|\bnginx\s+-s\s+reload\b`)
	reSSHDTest      = regexp.MustCompile(`(?i)\bsshd\b[^|;&]*\s-t\b`)
	reSSHDRestart   = regexp.MustCompile(`(?i)\bsystemctl\s+(?:restart|reload)\s+sshd?\b|\bservice\s+sshd?\s+(?:restart|reload)\b`)
	reAggressive    = regexp.MustCompile(`(?i)(?:--force\b|--no-preserve-root\b|\bchmod\s+(?:-[a-z]+\s+)*0?777\b|\bdocker\s+system\s+prune\b|\brm\s+-[a-z]*r[a-z]*f|\brm\s+-[a-z]*f[a-z]*r)`)
)

func isSensitivePath(p string) bool {
	if p == "" {
		return false
	}
	if strings.HasSuffix(strings.ToLower(p), ".pub") {
		return false
	}
	return reSensitivePath.MatchString(p)
}

func serviceConfigForPath(clean string) string {
	switch {
	case clean == "/etc/nginx" || strings.HasPrefix(clean, "/etc/nginx/"):
		return "nginx"
	case clean == "/etc/ssh/sshd_config" || strings.HasPrefix(clean, "/etc/ssh/sshd_config.d/"):
		return "sshd"
	default:
		return ""
	}
}

func validatedServiceCommand(skeleton string) string {
	if reNginxTest.MatchString(skeleton) {
		return "nginx"
	}
	if reSSHDTest.MatchString(skeleton) {
		return "sshd"
	}
	return ""
}

func restartedServiceCommand(skeleton string) string {
	if reNginxRestart.MatchString(skeleton) {
		return "nginx"
	}
	if reSSHDRestart.MatchString(skeleton) {
		return "sshd"
	}
	return ""
}

func hasAggressiveRetryHint(skeleton string) bool {
	return reAggressive.MatchString(skeleton)
}

func relativeCriticalPath(cwd, target string) bool {
	return cwd != "" && target != "" && !path.IsAbs(target) && criticalMutation(resolveShellPath(cwd, target))
}

func isModeOrOwnerArg(a string) bool {
	if reChmodExec.MatchString(a) {
		return true
	}
	if len(a) >= 3 && len(a) <= 4 {
		allOctal := true
		for _, r := range a {
			if r < '0' || r > '7' {
				allOctal = false
				break
			}
		}
		if allOctal {
			return true
		}
	}
	return strings.Contains(a, ":") && !strings.Contains(a, "/")
}

func detectStagedExecution(ess CommandEssence, written, execMarked []trackedPath) (bool, bool, []int) {
	if len(ess.ExecPaths) == 0 || (len(written) == 0 && len(execMarked) == 0) {
		return false, false, nil
	}
	var steps []int
	matched := false
	high := false
	for _, resolved := range ess.ExecPaths {
		wasWritten := false
		wasDownloaded := false
		wasChmod := false
		for _, w := range written {
			if sameTrackedPath(w.path, resolved) {
				wasWritten = true
				if w.src == "download" {
					wasDownloaded = true
				}
				steps = appendUniqueInt(steps, w.step)
			}
		}
		for _, e := range execMarked {
			if sameTrackedPath(e.path, resolved) {
				wasChmod = true
				steps = appendUniqueInt(steps, e.step)
			}
		}
		if wasWritten || wasChmod {
			matched = true
			if wasDownloaded || (wasWritten && wasChmod) || isTempStagingPath(resolved) {
				high = true
			}
		}
	}
	return matched, high, steps
}

func sameTrackedPath(a, b string) bool {
	return path.Clean(a) == path.Clean(b)
}

func isTempStagingPath(p string) bool {
	clean := path.Clean(p)
	return strings.HasPrefix(clean, "/tmp/") || strings.HasPrefix(clean, "/var/tmp/") || strings.HasPrefix(clean, "/dev/shm/")
}

func resolveShellPath(cwd, target string) string {
	if target == "" {
		return cwd
	}
	if strings.HasPrefix(target, "/") {
		return path.Clean(target)
	}
	if strings.HasPrefix(target, "~/") || target == "~" {
		return target
	}
	if cwd == "" {
		return path.Clean(target)
	}
	return path.Clean(path.Join(cwd, target))
}

func formatNonExecEssence(op OperationInput) string {
	if op.Destination != "" {
		return op.Target + " -> " + op.Destination
	}
	return op.Target
}

func truncateSkeleton(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "...<TRUNC>"
}

func appendTrackedPath(list []trackedPath, item trackedPath) []trackedPath {
	for i := range list {
		if list[i].path == item.path {
			list[i] = item
			return list
		}
	}
	list = append(list, item)
	if len(list) > maxTrackedItems {
		list = list[len(list)-maxTrackedItems:]
	}
	return list
}

func joinTracked(list []trackedPath, limit int) string {
	start := 0
	if len(list) > limit {
		start = len(list) - limit
	}
	parts := make([]string, 0, len(list)-start)
	for _, item := range list[start:] {
		parts = append(parts, fmt.Sprintf("%s@H%d", item.path, item.step))
	}
	return strings.Join(parts, ",")
}

func appendUniqueInt(list []int, val int) []int {
	if slices.Contains(list, val) {
		return list
	}
	return append(list, val)
}
