package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/snippet"
	"sshclient/internal/ui/desktop/components"
)

func (a *app) snippetRunDialog(c *ui.Context) {
	state := a.snippetRun
	if state == nil || state.detached != a.toolsWin.rendering || (a.snippetOpen && a.snippetDetached == state.detached) {
		return
	}
	if detected := a.snippetDetectedSystem(state.target); detected != state.detected {
		state.detected = detected
		// Auto-select only while there is no preview to replace.
		if system := snippet.ChooseSystem(state.command, detected); state.system == "" && system != "" && !state.choosingSystem {
			a.switchSnippetVariant(state, system, false)
		}
	}
	var body string
	var renderErr error
	width, height := c.Size()
	const dialogWidth = 680
	narrow := min(dialogWidth, width-32)-32 < 510
	open := true
	components.Dialog(c, &open, components.DialogOptions{
		Title: tr(c, "发送常用命令"), Width: dialogWidth, Close: func() { open = false },
	}, func() {
		ui.Scroll(c).FillWidth().MaxHeight(max(48, height-164)).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, reviewText(state.command.Name)).FontSize(18).Bold().Grow(1).MinWidth(0).SingleLine().Tooltip(reviewText(snippet.PromptBody(state.command, state.system)))
					if components.Button(c, tr(c, "编辑模板"), components.ButtonOptions{Variant: components.Quiet}).Clicked() {
						a.editSnippet(state.command)
						a.snippetVariant = 0
						for i, v := range state.command.Variants {
							key := v.OS
							if v.Version != "" {
								key += "@" + v.Version
							}
							if key == state.system {
								a.snippetVariant = i + 1
								break
							}
						}
					}
				})
				target := func() {
					ui.Text(c, tr(c, "发送到")).FontSize(12).TextColor(c.Theme().TextMuted)
					a.snippetTargetSelect(c, state)
					// Keep the action row still if inventory arrives during a click.
					suggested := snippet.ChooseSystem(state.command, state.detected)
					if !state.manualSystem && !state.choosingSystem && suggested != "" && suggested != snippet.OSDefault && suggested != state.system {
						if components.Button(c, fmt.Sprintf(tr(c, "改用 %s 模板"), snippetSystemLabel(c, suggested)), components.ButtonOptions{Variant: components.Quiet}).Height(34).Clicked() {
							a.switchSnippetVariant(state, suggested, true)
						}
					} else if state.detected != "" {
						ui.Text(c, snippetSystemLabel(c, state.detected)).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine()
					}
				}
				template := func() {
					if len(state.command.Variants) == 0 {
						return
					}
					if state.system == "" || state.choosingSystem {
						choice := state.system
						if snippetSystemSelect(c, &choice, snippet.Options(state.command), tr(c, "执行系统")).Grow(1).MinWidth(0).MaxWidth(230).Changed() {
							a.switchSnippetVariant(state, choice, true)
						}
					} else {
						label := tr(c, "已匹配 %s")
						if state.manualSystem || snippet.ChooseSystem(state.command, state.detected) != state.system {
							label = tr(c, "已选择 %s")
						}
						ui.Text(c, fmt.Sprintf(label, snippetSystemLabel(c, state.system))).FontSize(12).SingleLine().MinWidth(0)
						if components.Button(c, tr(c, "更换"), components.ButtonOptions{Variant: components.Quiet}).Clicked() {
							state.choosingSystem = true
						}
					}
				}
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					target()
					if !narrow {
						ui.Spacer(c).Grow(1)
						template()
					}
				})
				if state.target != nil && state.target.target.Endpoint != "" {
					reviewLiteral(c, reviewText(state.target.target.Endpoint)).FillWidth().FontSize(12).TextColor(c.Theme().TextMuted)
				}
				if narrow && len(state.command.Variants) > 0 {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(template)
				}
				if state.system == "" {
					ui.Text(c, tr(c, "没有匹配的系统模板，请手动选择。")).FontSize(12).TextColor(c.Theme().TextMuted)
				}
				ui.Box(c).Height(1).FillWidth().Background(c.Theme().Border)
				args := snippet.ArgsFor(state.command, state.system)
				used := snippet.UsedArgs(state.command, state.system)
				var editable []int
				hasHistory := false
				for i, arg := range args {
					if !used[i] || arg.SkipPrompt {
						continue
					}
					editable = append(editable, i)
					hasHistory = hasHistory || !arg.NoHistory
				}
				if hasHistory {
					a.snippetParameterSets(c, state)
				}
				columns := 2
				if narrow {
					columns = 1
				}
				for start := 0; start < len(editable); start += columns {
					ui.Row(c).FillWidth().Gap(10).Children(func() {
						for _, i := range editable[start:min(start+columns, len(editable))] {
							a.snippetRunField(c, state, i, args[i])
						}
					})
				}
				var resolvedVars []snippet.ResolvedVariable
				resolvedVars, body, renderErr = a.renderSnippetWithVars(state.target, state.command, state.system, state.values, state.varOverrides)
				if len(resolvedVars) > 0 {
					ui.Text(c, tr(c, "模板变量（本次可临时覆盖）")).FontSize(12).Bold()
					for _, rv := range resolvedVars {
						rv := rv
						c.Key("runvar:" + rv.Name)
						val := rv.Value
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "{{"+rv.Name+"}}").Font("monospace").FontSize(12).Width(120).Shrink(0)
							if ui.TextInput(c, &val).Grow(1).MinWidth(0).Height(components.FormHeight).Label(tr(c, "模板变量输入：") + rv.Name).Changed() {
								if state.varOverrides == nil {
									state.varOverrides = map[string]string{}
								}
								state.varOverrides[rv.Name] = val
								state.error = ""
							}
							color := c.Theme().TextMuted
							if rv.Scope == snippet.ScopeUnresolved {
								color = c.Theme().Danger
							} else if rv.Scope == snippet.ScopeOverride {
								color = c.Theme().Accent
							}
							ui.Text(c, varScopeLabel(c, rv.Scope)).FontSize(11).TextColor(color).Shrink(0)
						})
					}
				}
				preview := body
				ui.Text(c, tr(c, "实际发送")).FontSize(12).Bold()
				ui.Scroll(c).FillWidth().MaxHeight(72).Radius(5).Background(c.Theme().Background).Label(tr(c, "命令预览")).Children(func() {
					ui.Text(c, reviewText(preview)).Padding(8, 10).FillWidth().Selectable().FontSize(13).Font("monospace")
				})
				if state.error != "" {
					ui.Text(c, reviewText(state.error)).FillWidth().FontSize(12).TextColor(c.Theme().Danger).Label(tr(c, "命令错误"))
				}
			})
		})
	}, func() {
		c.Key("snippet-confirm")
		ask := !state.skip
		if ui.Checkbox(c, &ask, tr(c, "发送时询问")).Changed() {
			state.skip = !ask
		}
		ui.Spacer(c).Grow(1)
		c.Key("snippet-fill")
		fill := components.Button(c, tr(c, "仅填入终端")).Label(tr(c, "填入终端")).Disabled(state.system == "" || renderErr != nil || strings.ContainsAny(body, "\r\n"))
		if strings.ContainsAny(body, "\r\n") {
			fill.Tooltip(tr(c, "多行命令请使用发送并执行"))
		}
		if fill.Clicked() {
			a.sendSnippetPreview(state, body, renderErr, false)
		}
		c.Key("snippet-execute")
		if components.Button(c, tr(c, "发送并执行"), components.ButtonOptions{Variant: components.Primary}).Clicked() {
			a.sendSnippetPreview(state, body, renderErr, true)
		}
	})
	if !open {
		a.snippetRun = nil
	}
}

func (a *app) snippetRunField(c *ui.Context, state *snippetRunState, i int, arg snippet.Arg) {

	label := arg.Name
	if label == "" {
		label = fmt.Sprintf("$%d · %s", i+1, snippetTypeLabel(c, arg.Type))
	}
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
		ui.Text(c, label).FontSize(12)
		ui.Row(c).FillWidth().Gap(6).Children(func() {
			if ui.TextInput(c, &state.values[i]).Grow(1).MinWidth(0).Height(components.FormHeight).Label(fmt.Sprintf(tr(c, "参数 %d 输入"), i+1)).Changed() {
				state.selectedSet = ""
				state.error = ""
			}
			if i < len(state.histories) && len(state.histories[i]) > 0 {
				a.snippetHistorySelect(c, state, i, arg)
			}
		})
	})
}

func snippetTargetLabel(state *snippetRunState) string {
	if state.target == nil {
		return state.label
	}
	return terminalTargetLabel(state.target)
}

func (a *app) snippetTargetSelect(c *ui.Context, state *snippetRunState) {
	selection := state.target
	if state.destination.session != nil && state.destination != destinationOf(selection) {
		// Re-selecting the same tab after a reconnect is a new destination.
		selection = nil
	}
	parts := ui.SelectBase(c, &selection)
	theme := c.Theme()
	name := snippetTargetLabel(state)
	if selection != nil {
		name = reviewText(sessionDisplayName(nil, selection))
	}
	parts.Trigger.Grow(1).MinWidth(0).MaxWidth(230).Height(34).Padding(6, 10).Radius(theme.Radius).Background(theme.Surface).Border(1, theme.Border).
		Label(tr(c, "命令目标会话")).Tooltip(snippetTargetLabel(state)).Children(func() { ui.Text(c, name+" ⌄").FontSize(12).SingleLine() })
	parts.Popup(func(panel ui.Element) {
		panel.Width(360).Padding(4).MaxHeight(240).Background(theme.Background).Border(1, theme.Border).Radius(theme.Radius).Children(func() {
			ui.Scroll(c).FillWidth().MaxHeight(220).Children(func() {
				ui.Column(c).FillWidth().Children(func() {
					count := 0
					for _, target := range a.sessions {
						if target.closed || target.term == nil {
							continue
						}
						count++
						item := parts.Item(target).Padding(8).Radius(theme.Radius)
						if item.Highlighted() {
							item.Background(theme.Surface)
						}
						label := terminalTargetLabel(target)
						item.Tooltip(label).Children(func() { ui.Text(c, label).SingleLine().FontSize(12) })
					}
					if count == 0 {
						ui.Text(c, tr(c, "没有可发送的终端会话")).Padding(8).FontSize(12)
					}
				})
			})
		})
	})
	if parts.Trigger.Changed() {
		a.selectSnippetTarget(state, selection)
	}
}

func (a *app) selectSnippetTarget(state *snippetRunState, target *session) {
	state.target = target
	state.destination = destinationOf(target)
	a.resetSnippetPreview(state)
}

func (a *app) resetSnippetPreview(state *snippetRunState) {
	state.drafts = nil
	state.savedSet = snippet.ParameterSet{}
	state.label = snippetTargetLabel(state)
	state.detected = a.snippetDetectedSystem(state.target)
	state.manualSystem, state.choosingSystem = false, false
	state.system = snippet.ChooseSystem(state.command, state.detected)
	state.selectedSet, state.setName, state.namingSet = "", "", false
	state.values = nil
	a.fillSnippetValues(state)
	state.error = ""
}

func (a *app) switchSnippetVariant(state *snippetRunState, system string, manual bool) {
	state.manualSystem, state.choosingSystem = manual, false
	if system == state.system {
		return
	}
	if state.system != "" {
		if state.drafts == nil {
			state.drafts = make(map[string]snippetVariantDraft)
		}
		state.drafts[state.system] = state.draft()
	}
	draft := state.drafts[system]
	delete(state.drafts, system)
	state.system, state.values, state.error = system, draft.values, ""
	state.selectedSet, state.setName, state.namingSet = draft.selectedSet, draft.setName, draft.namingSet
	state.savedSet = draft.saved
	a.fillSnippetValues(state)
}
