package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/snippet"
	"sshclient/internal/ui/desktop/components"
)

const snippetHistoryRPCTimeout = 10 * time.Second

func snippetHistoryTarget(target *session) string {
	if target == nil {
		return ""
	}
	data, _ := json.Marshal([]any{target.host, target.target.Endpoint, target.target.HostFingerprint, target.target.Kind, target.target.Docker})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (a *app) loadSnippetHistory(state *snippetRunState) {
	state.histories = make([][]string, len(state.values))
	state.sets = nil
	state.historyLoad++
	client := a.client
	if state.target == nil || state.system == "" {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		return
	}
	ctx := a.operationContext()
	command := state.command.Clone()
	commandID := command.ID
	target := snippetHistoryTarget(state.target)
	system := state.system
	args := snippet.ArgsFor(command, system)
	used := snippet.UsedArgs(command, system)
	var sets []snippet.ParameterSet
	load := state.historyLoad
	loaded := make([][]string, len(args))
	a.queueSnippetHistory(func() error {
		ctx, cancel := context.WithTimeout(ctx, snippetHistoryRPCTimeout)
		defer cancel()
		for i, arg := range args {
			if !used[i] || arg.SkipPrompt || arg.NoHistory {
				continue
			}
			values, err := client.ParameterHistory(ctx, commandID, target, system, i, owner)
			if err != nil {
				return err
			}
			loaded[i] = values
		}
		// Older brokers only have the per-field history read above.
		sets, _ = client.ParameterSets(ctx, commandID, target, system, owner)
		return nil
	}, func(err error) {
		if err != nil || a.snippetRun != state || state.command.ID != commandID || snippetHistoryTarget(state.target) != target || state.system != system || state.historyLoad != load {
			return
		}
		state.histories = loaded
		state.sets = sets
	})
}

// One FIFO per unlocked UI session preserves send/clear ordering. Jobs from a
// locked session drain without writing; callbacks cannot update the next one.
func (a *app) queueSnippetHistory(write func() error, done func(error)) bool {
	if a.snippetHistoryWrites == nil {
		queue := make(chan func(), 32)
		a.snippetHistoryWrites = queue
		go func() {
			for job := range queue {
				job()
			}
		}()
	}
	ctx, gen := a.operationContext(), a.epoch.Load()
	job := func() {
		if ctx.Err() != nil {
			return
		}
		err := write()
		a.postUI(func() {
			if gen == a.epoch.Load() {
				done(err)
			}
		})
	}
	select {
	case a.snippetHistoryWrites <- job:
		return true
	default:
		return false
	}
}

func (a *app) stopSnippetHistoryWrites() {
	if a.snippetHistoryWrites != nil {
		close(a.snippetHistoryWrites)
		a.snippetHistoryWrites = nil
	}
}

func (a *app) recordSnippetHistory(state *snippetRunState) {
	client := a.client
	if state.target == nil || len(state.values) == 0 {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		return
	}
	ctx := a.operationContext()
	command, values := state.command.Clone(), append([]string(nil), state.values...)
	target, system := snippetHistoryTarget(state.target), state.system
	if !a.queueSnippetHistory(func() error {
		ctx, cancel := context.WithTimeout(ctx, snippetHistoryRPCTimeout)
		defer cancel()
		return client.SaveParameterHistory(ctx, command, target, system, values, -1, owner)
	}, func(err error) {
		if err != nil {
			a.status = tr(nil, "命令已发送，但参数历史未保存：") + err.Error()
		}
	}) {
		a.status = tr(nil, "命令已发送，参数历史队列已满")
	}
}

func (a *app) clearSnippetHistory(state *snippetRunState, parameter int) {
	client := a.client
	if state.target == nil {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		return
	}
	ctx := a.operationContext()
	command := state.command.Clone()
	target, system := snippetHistoryTarget(state.target), state.system
	state.historyLoad++
	if !a.queueSnippetHistory(func() error {
		ctx, cancel := context.WithTimeout(ctx, snippetHistoryRPCTimeout)
		defer cancel()
		return client.SaveParameterHistory(ctx, command, target, system, nil, parameter, owner)
	}, func(err error) {
		if a.snippetRun != state || target != snippetHistoryTarget(state.target) || state.system != system {
			return
		}
		if err != nil {
			state.error = tr(nil, "参数历史未清空：") + err.Error()
			return
		}
		state.histories[parameter] = nil
		state.sets = slices.DeleteFunc(state.sets, func(set snippet.ParameterSet) bool { _, ok := set.Values[parameter]; return set.Name == "" && ok })
	}) {
		state.error = tr(nil, "参数历史正在保存，请稍后再试")
	}
}

func (a *app) snippetHistorySelect(c *ui.Context, state *snippetRunState, parameter int, arg snippet.Arg) {
	choice := ""
	parts := ui.SelectBase(c, &choice)
	theme := c.Theme()
	parts.Trigger.Height(components.FormHeight).Width(84).Padding(0, 10).Radius(theme.Radius).
		Background(theme.Surface).Border(1, theme.Border).Label(fmt.Sprintf(tr(c, "参数 %d 历史"), parameter+1)).Disabled(arg.NoHistory).
		Children(func() { ui.Text(c, tr(c, "历史")+" ⌄").FontSize(12) })
	if arg.NoHistory {
		parts.Trigger.Tooltip(tr(c, "此参数不记录历史"))
	} else {
		parts.Trigger.Tooltip(tr(c, "历史仅记录已发送的单行输入，最多 512 字节"))
	}
	parts.Popup(func(panel ui.Element) {
		panel.Width(280).MaxHeight(340).Padding(6).Background(theme.Background).Border(1, theme.Border).Radius(theme.Radius).Children(func() {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, tr(c, "当前服务器 · 最近 10 次输入")).FontSize(11).TextColor(theme.TextMuted)
				var values []string
				if parameter < len(state.histories) {
					values = state.histories[parameter]
				}
				ui.Scroll(c).FillWidth().MaxHeight(250).Children(func() {
					ui.Column(c).FillWidth().Children(func() {
						if len(values) == 0 {
							ui.Text(c, tr(c, "暂无历史，发送后会记录")).Padding(8).FontSize(12).TextColor(theme.TextMuted)
						}
						for _, value := range values {
							item := parts.Item(value).Padding(7, 8).Radius(theme.Radius)
							if item.Highlighted() {
								item.Background(theme.Surface)
							}
							item.Children(func() {
								ui.Text(c, reviewText(value)).SingleLine().Tooltip(reviewText(value)).Font("monospace").FontSize(12)
							})
						}
					})
				})
				if len(values) > 0 {
					parts.Item("\x00clear").Padding(7, 8).Children(func() { ui.Text(c, tr(c, "清空此参数历史")).FontSize(12).TextColor(theme.Danger) })
				}
			})
		})
	})
	if parts.Trigger.Changed() {
		if choice == "\x00clear" {
			a.clearSnippetHistory(state, parameter)
		} else if choice != "" {
			state.values[parameter] = choice
			state.selectedSet = ""
			state.error = ""
		}
	}
}

func (a *app) snippetParameterSets(c *ui.Context, state *snippetRunState) {
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tr(c, "参数组")).Bold().FontSize(13)
			choice := -1
			parts := ui.SelectBase(c, &choice)
			display := state.selectedSet
			if display == "" {
				display = tr(c, "选择参数组")
			}
			parts.Trigger.Grow(1).MinWidth(0).MaxWidth(220).Height(components.FormHeight).Padding(6, 10).Border(1, c.Theme().Border).Radius(c.Theme().Radius).Label(tr(c, "选择参数组")).Disabled(len(state.sets) == 0).Children(func() { ui.Text(c, reviewText(display)+" ⌄").SingleLine() })
			parts.Popup(func(panel ui.Element) {
				panel.Width(360).Padding(4).Background(c.Theme().Background).Border(1, c.Theme().Border).Children(func() {
					ui.Scroll(c).FillWidth().MaxHeight(220).Children(func() {
						ui.Column(c).FillWidth().Children(func() {
							for _, named := range []bool{true, false} {
								heading := false
								for i, g := range state.sets {
									if (g.Name != "") != named {
										continue
									}
									if !heading {
										key := "这台服务器最近使用"
										if named {
											key = "已命名的参数组"
										}
										ui.Text(c, tr(c, key)).FontSize(11).TextColor(c.Theme().TextMuted).Padding(4)
										heading = true
									}
									label := g.Name
									if label == "" {
										var fields []string
										for j, arg := range state.command.Args {
											if v, ok := g.Values[j]; ok {
												name := arg.Name
												if name == "" {
													name = fmt.Sprintf("$%d", j+1)
												}
												fields = append(fields, name+"="+v)
											}
										}
										label = strings.Join(fields, " · ")
									}
									parts.Item(i).FillWidth().Padding(6).Children(func() { ui.Text(c, reviewText(label)).SingleLine().Tooltip(reviewText(label)) })
								}
							}
						})
					})
				})
			})
			if parts.Trigger.Changed() && choice >= 0 && choice < len(state.sets) {
				g := state.sets[choice]
				state.savedSet = g
				state.setName, state.selectedSet, state.namingSet = g.Name, g.Name, false
				if g.Name == "" {
					state.selectedSet = tr(c, "最近输入")
				}
				state.error = ""
				for i, arg := range snippet.ArgsFor(state.command, state.system) {
					if i >= len(state.values) || arg.NoHistory || arg.SkipPrompt {
						continue
					}
					state.values[i] = arg.Preset
					if v, ok := g.Values[i]; ok {
						state.values[i] = v
					}
				}
			}
			ui.Spacer(c).Grow(1)
			if components.Button(c, tr(c, "存为参数组…"), components.ButtonOptions{Variant: components.Quiet}).Clicked() {
				state.namingSet = !state.namingSet
			}
		})
		if !state.namingSet {
			return
		}
		ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
			ui.TextInput(c, &state.setName).Grow(1).MinWidth(0).Height(components.FormHeight).Label(tr(c, "参数组名称")).Placeholder(tr(c, "为这组参数起名"))
			exists := false
			for _, g := range state.sets {
				if state.setName != "" && state.setName == g.Name {
					exists = true
					break
				}
			}
			label := tr(c, "保存参数组")
			if exists {
				label = tr(c, "更新参数组")
			}
			if components.Button(c, label).Disabled(state.writingSet || !snippet.ValidSetName(state.setName)).Clicked() {
				a.writeSnippetSet(state, false)
			}
			if exists && components.Button(c, tr(c, "删除参数组")).Disabled(state.writingSet).Clicked() {
				a.writeSnippetSet(state, true)
			}
		})
	})
}

func (a *app) writeSnippetSet(state *snippetRunState, remove bool) {
	owner, err := a.unlockedOwner()
	if err != nil {
		state.error = err.Error()
		return
	}
	command, name, system := state.command.Clone(), state.setName, state.system
	target := snippetHistoryTarget(state.target)
	ctx, cli := a.operationContext(), a.client
	values := append([]string(nil), state.values...)
	var saved snippet.ParameterSet
	if !remove {
		saved, err = snippet.CaptureSet(command, system, values)
		if err != nil {
			state.error = err.Error()
			return
		}
		saved.Name = name
	}
	state.writingSet = true
	if !a.queueSnippetHistory(func() error {
		ctx, cancel := context.WithTimeout(ctx, snippetHistoryRPCTimeout)
		defer cancel()
		return cli.SaveNamedParameterSet(ctx, command, target, system, name, values, remove, owner)
	}, func(err error) {
		state.writingSet = false
		if a.snippetRun != state || snippetHistoryTarget(state.target) != target || state.system != system {
			return
		}
		if err != nil {
			state.error = err.Error()
			return
		}
		if state.setName == name {
			state.savedSet = saved
			state.namingSet = false
			if slices.Equal(state.values, values) {
				state.selectedSet = name
			}
			if remove {
				state.setName, state.selectedSet = "", ""
			}
		}
		state.error = ""
		a.loadSnippetHistory(state)
	}) {
		state.writingSet = false
		state.error = tr(nil, "参数历史正在保存，请稍后再试")
	}
}
