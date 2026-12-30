package desktop

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/snippet"
	"sshclient/internal/ui/desktop/components"
)

func (a *app) snippetDialog(c *ui.Context) {
	if !a.snippetOpen {
		return
	}
	width, height := c.Size()
	compact := width < 640
	components.Dialog(c, &a.snippetOpen, components.DialogOptions{Title: tr(c, "编辑命令"), Width: 760}, func() {
		ui.Scroll(c).FillWidth().MaxHeight(max(90, height-164)).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					ui.Column(c).Grow(2).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, tr(c, "命令名称")).FontSize(12)
						ui.TextInput(c, &a.snippetForm.Name).Label(tr(c, "命令名称")).FillWidth().AutoFocus()
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, tr(c, "分类")).FontSize(12)
						components.EditableChoice(c, &a.snippetForm.Group, a.snippetGroups(), tr(c, "分类"), false).FillWidth()
					})
				})
				ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, tr(c, "系统模板")).Bold().Grow(1)
					if components.Button(c, tr(c, "添加模板"), components.ButtonOptions{Variant: components.Quiet}).Label(tr(c, "添加系统命令")).Disabled(!a.canAddSnippetVariant()).Clicked() {
						a.addSnippetVariant()
						a.snippetVariant = len(a.snippetForm.Variants)
					}
				})
				a.snippetTemplateEditor(c, compact)
				if len(a.snippetForm.Args) == 0 && snippet.PlaceholderCount(a.snippetForm) > 0 {
					ui.Row(c).FillWidth().Children(func() {
						if components.Button(c, tr(c, "识别占位符")).Clicked() {
							a.syncSnippetArgs()
						}
					})
				}
				if len(a.snippetForm.Args) > 0 {
					ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border)
					ui.Text(c, tr(c, "共享参数")).Bold()
					a.snippetParameterEditor(c, compact)
				}
				if a.snippetError != "" {
					ui.Text(c, a.snippetError).FillWidth().FontSize(12).TextColor(c.Theme().Danger).Label(tr(c, "命令错误"))
				}
			})
		})
	}, func() {
		ask := !a.snippetForm.SkipConfirm
		if ui.Checkbox(c, &ask, tr(c, "发送时询问")).Changed() {
			a.snippetForm.SkipConfirm = !ask
		}
		ui.Spacer(c).Grow(1)
		if components.Button(c, tr(c, "取消")).Clicked() {
			a.snippetOpen = false
		}
		if components.Button(c, tr(c, "保存命令"), components.ButtonOptions{Variant: components.Primary, Busy: a.snippetSaving}).Clicked() {
			a.saveSnippetForm()
		}
	})
	if !a.snippetOpen {
		a.snippetForm, a.snippetOriginal, a.snippetError = snippet.Command{}, snippet.Command{}, ""
	}
}

func (a *app) snippetTemplateEditor(c *ui.Context, compact bool) {
	a.snippetVariant = min(max(a.snippetVariant, 0), len(a.snippetForm.Variants))
	choices := make([]string, len(a.snippetForm.Variants)+1)
	choices[0] = tr(c, "默认模板")
	for i, v := range a.snippetForm.Variants {
		choices[i+1] = snippetSystemLabel(c, v.OS)
		if v.Version != "" {
			choices[i+1] += " " + v.Version
		}
	}
	list := func() {
		// Keep the default beneath the more specific templates.
		for i := 1; i <= len(choices); i++ {
			n := i % len(choices)
			button := components.Button(c, choices[n], components.ButtonOptions{Variant: components.Quiet}).FillWidth().Justify(ui.Start)
			if a.snippetVariant == n {
				button.Background(c.Theme().Accent.Alpha(.10)).TextColor(c.Theme().Accent)
			}
			if button.Clicked() {
				a.snippetVariant = n
			}
		}
	}
	content := func() {
		n := a.snippetVariant
		body, label := &a.snippetForm.Body, tr(c, "命令内容")
		if n > 0 {
			v := &a.snippetForm.Variants[n-1]
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Text(c, tr(c, "系统")).FontSize(12)
					snippetSystemSelect(c, &v.OS, snippet.SystemKeys(), fmt.Sprintf(tr(c, "系统选择 %d"), n)).FillWidth().MinWidth(0)
				})
				ui.Column(c).Width(90).Gap(4).Children(func() {
					ui.Text(c, tr(c, "版本")).FontSize(12)
					ui.TextInput(c, &v.Version).FillWidth().Label(fmt.Sprintf(tr(c, "系统版本 %d"), n)).Placeholder(tr(c, "版本（可选）"))
				})
				if components.SVGButton(c, components.CloseIcon, tr(c, "删除系统命令")).Clicked() {
					a.snippetForm.Variants = slices.Delete(a.snippetForm.Variants, n-1, n)
					a.snippetVariant = min(n, len(a.snippetForm.Variants))
					if len(a.snippetForm.Args) > 0 {
						a.syncSnippetArgs()
					}
					c.Invalidate()
				}
			})
			if n > len(a.snippetForm.Variants) {
				return
			}
			body, label = &a.snippetForm.Variants[n-1].Body, fmt.Sprintf(tr(c, "系统命令 %d"), n)
		}
		ui.Text(c, tr(c, "模板正文")).FontSize(12)
		c.Key(fmt.Sprintf("snippet-body-%d-%d", a.snippetDraft, n))
		if ui.TextArea(c, body).Label(label).Height(70).FillWidth().Placeholder(tr(c, "命令内容，用 $1、$2 表示参数")).Changed() {
			a.syncSnippetArgs()
		}
	}
	if compact {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for i, label := range choices {
				if slices.Contains(choices[:i], label) {
					choices[i] = fmt.Sprintf("%s (%d)", label, i)
				}
			}
			selected := choices[a.snippetVariant]
			if ui.Select(c, &selected, choices).FillWidth().Label(tr(c, "系统模板")).Changed() {
				a.snippetVariant = slices.Index(choices, selected)
			}
			content()
		})
		return
	}
	ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
		ui.Scroll(c).Width(160).MaxHeight(160).Children(func() { ui.Column(c).FillWidth().Gap(2).Children(list) })
		ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(content)
	})
}

func (a *app) snippetParameterEditor(c *ui.Context, compact bool) {
	if !compact {
		ui.Row(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, tr(c, "参数")).Width(28).FontSize(12)
			ui.Text(c, tr(c, "名称")).Grow(1).Basis(0).FontSize(12)
			ui.Text(c, tr(c, "类型")).Width(72).FontSize(12)
			ui.Text(c, tr(c, "默认值")).Grow(1).Basis(0).FontSize(12)
			ui.Text(c, tr(c, "发送时")).Width(118).FontSize(12)
			ui.Text(c, tr(c, "记录历史")).Width(58).FontSize(12)
		})
	}
	for i := range a.snippetForm.Args {
		arg := &a.snippetForm.Args[i]
		fields := func() {
			ui.Text(c, fmt.Sprintf("$%d", i+1)).Width(28).FontSize(12)
			ui.TextInput(c, &arg.Name).Grow(1).Basis(0).MinWidth(0).Label(fmt.Sprintf(tr(c, "参数 %d 名称"), i+1)).Placeholder(tr(c, "名称"))
			snippetTypeSelect(c, &arg.Type, fmt.Sprintf(tr(c, "参数 %d 类型"), i+1)).MinWidth(0).Width(72)
			ui.TextInput(c, &arg.Preset).Grow(1).Basis(0).MinWidth(0).Label(fmt.Sprintf(tr(c, "参数 %d 默认值"), i+1)).Placeholder(tr(c, "默认值"))
		}
		mode := func() {
			choices := []string{tr(c, "发送时填写"), tr(c, "使用固定值")}
			selected := choices[0]
			if arg.SkipPrompt {
				selected = choices[1]
			}
			if ui.Select(c, &selected, choices).MinWidth(0).Width(118).Label(fmt.Sprintf(tr(c, "参数 %d 发送时"), i+1)).Changed() {
				arg.SkipPrompt = selected == choices[1]
			}
			label := fmt.Sprintf(tr(c, "参数 %d 记录历史"), i+1)
			remember := !arg.SkipPrompt && !arg.NoHistory
			caption := ""
			if compact {
				caption = tr(c, "记录历史")
			}
			if ui.Checkbox(c, &remember, caption).Disabled(arg.SkipPrompt).Label(label).Tooltip(tr(c, "记录输入历史")).MinWidth(58).Changed() && !arg.SkipPrompt {
				arg.NoHistory = !remember
			}
		}
		c.Key(fmt.Sprintf("snippet-arg-%d", i))
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			fields()
			if !compact {
				mode()
			}
		})
		if compact {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(mode)
		}
	}
}
