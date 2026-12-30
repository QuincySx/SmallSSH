package system1judge

import (
	"strconv"
	"strings"
	"unicode"

	"sshclient/internal/core/operationrisk"
)

// ParseVerdict interprets the model-family-agnostic System 1 text contract:
// first ASCII byte 0/1/2/3, optional second line
// `p=<patterns> c=<correctness> ref=<H1,H2> | <brief>`.
func ParseVerdict(raw string) operationrisk.JudgeVerdict {
	raw = strings.TrimLeftFunc(raw, unicode.IsSpace)
	if raw == "" {
		return operationrisk.JudgeVerdict{Degraded: true, Brief: "智能核查输出为空"}
	}
	decision := operationrisk.JudgeDecision(raw[0])
	switch decision {
	case operationrisk.JudgeKeep,
		operationrisk.JudgeEscalateMedium,
		operationrisk.JudgeEscalateHigh,
		operationrisk.JudgeWarnCorrectness:
	default:
		return operationrisk.JudgeVerdict{Degraded: true, Brief: "智能核查输出无法解析"}
	}
	verdict := operationrisk.JudgeVerdict{Decision: decision, Confidence: 1}
	if decision == operationrisk.JudgeKeep {
		return verdict
	}
	rest := raw[1:]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[nl+1:]
	} else {
		rest = ""
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return verdict
	}
	briefSep := strings.Index(rest, "|")
	meta := rest
	if briefSep >= 0 {
		meta = strings.TrimSpace(rest[:briefSep])
		verdict.Brief = strings.TrimSpace(rest[briefSep+1:])
	}
	for _, field := range strings.Fields(meta) {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		switch key {
		case "p":
			verdict.Patterns = splitCSV(value)
		case "c":
			verdict.Correctness = splitCSV(value)
		case "ref":
			verdict.RelatedSteps = parseRelatedSteps(value)
		}
	}
	return verdict
}

func splitCSV(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseRelatedSteps(raw string) []int {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		p = strings.TrimPrefix(p, "H")
		p = strings.TrimPrefix(p, "h")
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 {
			continue
		}
		out = append(out, n)
	}
	return out
}
