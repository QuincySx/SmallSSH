package snippet

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Values is sparse: an omitted argument must never overwrite the current
// default or a private input. A present empty string is an explicit value.
type ParameterSet struct {
	Name   string         `json:"name,omitempty"`
	Values map[int]string `json:"values"`
}

func (g ParameterSet) Clone() ParameterSet {
	g.Values = maps.Clone(g.Values)
	return g
}

func ValidSetName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && len(name) <= 96 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

func UsedArgs(c Command, system string) map[int]bool {
	body, _ := BodyFor(c, system)
	used := make(map[int]bool)
	for _, position := range placeholders(body) {
		if position <= MaxArgs {
			used[position-1] = true
		}
	}
	return used
}

func CaptureSet(c Command, system string, values []string) (ParameterSet, error) {
	group := ParameterSet{Values: make(map[int]string)}
	for i := range UsedArgs(c, system) {
		if i >= len(c.Args) || c.Args[i].SkipPrompt || c.Args[i].NoHistory {
			continue
		}
		if i >= len(values) {
			return ParameterSet{}, errors.New("参数组不完整")
		}
		v, err := ParseValue(c.Args[i], values[i])
		if err != nil {
			return ParameterSet{}, err
		}
		if len(v) > 512 || !utf8.ValidString(v) || strings.ContainsAny(v, "\x00\x1b\r\n") {
			return ParameterSet{}, errors.New("参数组仅支持不超过 512 字节的单行值")
		}
		group.Values[i] = v
	}
	return group, nil
}

func SetDefinition(c Command, system string, named bool) string {
	type field struct {
		Name, Type     string
		Fixed, Private bool
	}
	fields := make([]field, len(c.Args))
	for i, arg := range c.Args {
		fields[i] = field{arg.Name, NormalizeType(arg.Type), arg.SkipPrompt, arg.NoHistory}
	}
	body := ""
	if !named {
		var ok bool
		body, ok = BodyFor(c, system)
		if !ok {
			return ""
		}
	}
	data, _ := json.Marshal([]any{fields, body})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
