package vault

import (
	"errors"
	"maps"
	"slices"
	"time"

	"sshclient/internal/model/snippet"
)

// Only deliberately named sets travel between targets of the same command.
func (s *Session) ParameterSets(id, target, system string) []snippet.ParameterSet {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	for _, c := range s.snippets {
		if c.ID != id {
			continue
		}
		used := snippet.UsedArgs(c, system)
		var out []snippet.ParameterSet
		for _, h := range slices.Backward(c.History) {
			if h.Set == nil || (h.Set.Name == "" && (h.Target != target || h.System != system)) {
				continue
			}
			set := h.Set.Clone()
			maps.DeleteFunc(set.Values, func(i int, _ string) bool { return !used[i] })
			if len(set.Values) > 0 {
				out = append(out, set)
			}
		}
		return out
	}
	return nil
}

func storeParameterSet(command *snippet.Command, target, system, name string, inputs []string, remove bool) error {
	named := name != ""
	if (named || remove) && !snippet.ValidSetName(name) {
		return errors.New("参数组名称无效")
	}
	group, err := snippet.CaptureSet(*command, system, inputs)
	if !remove && (err != nil || len(group.Values) == 0) {
		if !named {
			return nil
		}
		if err != nil {
			return err
		}
		return errors.New("没有可记录的动态参数")
	}
	group.Name = name
	kept := make([]snippet.InputHistory, 0, len(command.History)+1)
	namedCount := 0
	recent := 0
	for _, h := range slices.Backward(command.History) {
		if h.Set != nil {
			if named && h.Set.Name == name {
				if !remove {
					// Other variants can expose additional fields of this same set.
					for i, v := range h.Set.Values {
						if _, present := group.Values[i]; !present {
							group.Values[i] = v
						}
					}
				}
				continue
			}
			if !named && h.Set.Name == "" && h.Target == target && h.System == system {
				if maps.Equal(h.Set.Values, group.Values) || recent >= snippet.MaxInputHistory-1 {
					continue
				}
				recent++
			}
		}
		if h.Set != nil && h.Set.Name != "" {
			namedCount++
		}
		kept = append(kept, h)
	}
	slices.Reverse(kept)
	if !remove {
		if named && namedCount >= 32 {
			return errors.New("每条命令最多保存 32 个命名参数组")
		}
		entry := snippet.InputHistory{Parameter: -1, Definition: snippet.SetDefinition(*command, system, named), Updated: time.Now().UnixNano(), Set: &group}
		if !named {
			entry.Target, entry.System = target, system
		}
		kept = append(kept, entry)
	}
	command.History = kept
	return nil
}
