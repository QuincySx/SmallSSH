package desktop

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/snippet"
	"sshclient/internal/ui/desktop/components"
)

// The command filter uses values no owner-typed group can take.
const (
	snippetAllGroups  = "\x00all"
	snippetNoGroup    = "\x00none"
	snippetRPCTimeout = 30 * time.Second
)

type snippetRunState struct {
	destination    terminalDestination
	drafts         map[string]snippetVariantDraft
	detached       bool
	command        snippet.Command
	target         *session
	label          string
	system         string
	values         []string
	histories      [][]string
	historyLoad    uint64
	sets           []snippet.ParameterSet
	savedSet       snippet.ParameterSet
	setName        string
	selectedSet    string
	namingSet      bool
	choosingSystem bool
	writingSet     bool
	detected       string
	manualSystem   bool
	error          string
	skip           bool
	varOverrides   map[string]string
}

type snippetVariantDraft struct {
	values               []string
	selectedSet, setName string
	namingSet            bool
	saved                snippet.ParameterSet
}

func (s *snippetRunState) draft() snippetVariantDraft {
	return snippetVariantDraft{
		values: s.values, selectedSet: s.selectedSet, setName: s.setName, namingSet: s.namingSet, saved: s.savedSet,
	}
}

func (d snippetVariantDraft) changed(command snippet.Command, system string) bool {
	if d.setName != "" && d.setName != d.saved.Name {
		return true
	}
	baseline := snippet.PresetValues(command, system)
	if slices.Equal(d.values, baseline) {
		return false
	}
	// Applying an existing parameter set is reversible. Private arguments
	// aren't part of that set and still need draft protection.
	for i, value := range d.saved.Values {
		if i >= 0 && i < len(baseline) {
			baseline[i] = value
		}
	}
	return !slices.Equal(d.values, baseline)
}

func (s *snippetRunState) hasDraft() bool {
	if s.writingSet || s.draft().changed(s.command, s.system) {
		return true
	}
	for system, draft := range s.drafts {
		if draft.changed(s.command, system) {
			return true
		}
	}
	return false
}

func (a *app) snippetGroups() []string {
	seen := map[string]bool{}
	for _, command := range a.snippets {
		if group := strings.TrimSpace(command.Group); group != "" {
			seen[group] = true
		}
	}
	groups := make([]string, 0, len(seen))
	for group := range seen {
		groups = append(groups, group)
	}
	sort.Strings(groups)
	return groups
}

func (a *app) hasUngroupedSnippets() bool {
	for _, command := range a.snippets {
		if strings.TrimSpace(command.Group) == "" {
			return true
		}
	}
	return false
}

// snippetGroupChoices puts the two built-in filters before owner groups. Keys
// are stable; labels are localized for the popup.
func (a *app) snippetGroupChoices(c *ui.Context) (keys, labels []string) {
	keys = append(keys, snippetAllGroups)
	labels = append(labels, tr(c, "全部"))
	if a.hasUngroupedSnippets() {
		keys = append(keys, snippetNoGroup)
		labels = append(labels, tr(c, "未分组"))
	}
	for _, group := range a.snippetGroups() {
		keys = append(keys, group)
		labels = append(labels, group)
	}
	return keys, labels
}

func (a *app) snippetGroupLabel(c *ui.Context, key string) string {
	switch key {
	case snippetAllGroups:
		return tr(c, "全部")
	case snippetNoGroup:
		return tr(c, "未分组")
	}
	return reviewText(key)
}

func (a *app) newSnippet() {
	group := a.snippetGroup
	if group == snippetAllGroups || group == snippetNoGroup {
		group = ""
	}
	a.snippetDraft++
	a.snippetForm = snippet.Command{ID: vault.ShortID(), Group: group}
	a.snippetVariant = 0
	a.snippetError = ""
	a.snippetOriginal = a.snippetForm.Clone()
	a.snippetOpen = true
	a.snippetDetached = a.toolsWindowFocused()
	a.invalidateWindows()
}

func (a *app) editSnippet(command snippet.Command) {
	a.snippetDraft++
	a.snippetForm = command.Clone()
	a.snippetVariant = 0
	if len(command.Variants) > 0 {
		a.snippetVariant = 1
	}
	a.snippetError = ""
	a.snippetOriginal = a.snippetForm.Clone()
	a.snippetOpen = true
	a.snippetDetached = a.toolsWindowFocused()
	a.invalidateWindows()
}

func (a *app) commandsView(c *ui.Context) {
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(8).Gap(8).Children(func() {
		keys, labels := a.snippetGroupChoices(c)
		if !slices.Contains(keys, a.snippetGroup) {
			a.snippetGroup = snippetAllGroups
		}
		selected := slices.Index(keys, a.snippetGroup)
		if selected < 0 {
			selected, a.snippetGroup = 0, keys[0]
		}
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			tabs := ui.TabsBase(c, &selected, len(keys))
			tabs.List.Grow(1).MinWidth(0).Height(30).Gap(0).AlignItems(ui.Center).Label(tr(c, "命令分组")).Children(func() {
				for i, label := range labels {
					tab := tabs.Tab(i).Height(30).Padding(0, 10).Radius(8).Label(fmt.Sprintf(tr(c, "分组：%s"), label)).
						TextColor(c.Theme().TextMuted)
					if i == selected {
						tab.TextColor(c.Theme().Accent).Background(c.Theme().Accent.Alpha(.10))
					} else if tab.Hovered() {
						tab.TextColor(c.Theme().Text).Background(c.Theme().Border.Alpha(.35))
					}
					tab.Children(func() { components.HeaderLabel(c, label) })
				}
			})
			if tabs.List.Changed() && selected >= 0 && selected < len(keys) {
				a.snippetGroup = keys[selected]
				a.snippetSelected = -1
			}
			search := ui.TextInput(c, &a.snippetSearch).Width(150).Height(30).
				Label(tr(c, "搜索常用命令")).Placeholder(tr(c, "搜索命令"))
			if search.Changed() {
				a.snippetSelected = -1
			}
			if components.Button(c, tr(c, "变量"), components.ButtonOptions{Variant: components.Quiet}).Height(30).Label(tr(c, "命令模板变量设置")).Clicked() {
				a.openTemplateVarsDialog()
			}
			if components.IconButton(c, "＋", tr(c, "新建常用命令")).Clicked() {
				a.newSnippet()
			}
		})
		items := a.filteredSnippets()
		if len(items) == 0 {
			ui.Column(c).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				// An empty state offers the action that ends it, rather than
				// leaving the user to find the small ＋ in the toolbar.
				if len(a.snippets) == 0 {
					ui.Text(c, tr(c, "暂无常用命令")).FontSize(11).TextColor(c.Theme().TextMuted)
					if components.Button(c, tr(c, "新建命令")).Clicked() {
						a.newSnippet()
					}
				} else {
					ui.Text(c, tr(c, "没有符合条件的命令")).FontSize(11).TextColor(c.Theme().TextMuted)
					if a.snippetSearch != "" && components.Button(c, tr(c, "清除搜索")).Clicked() {
						a.snippetSearch, a.snippetSelected = "", -1
					}
				}
			})
			return
		}
		a.snippetGrid.Selected = &a.snippetSelected
		a.snippetGrid.Key = func(i int) any {
			if i < len(items) {
				return items[i].ID
			}
			return fmt.Sprintf("empty-%d", i)
		}
		a.snippetGrid.Label = func(i int) string {
			if i < len(items) {
				return items[i].Name
			}
			return ""
		}
		layout := components.ResourceLayout{MinimumWidth: 150, MaximumColumns: 6}
		width := max(0, a.statusPaneWidth(c)-statusScrollGutter-16)
		// Keep the natural column count even when a tab has one command, so a
		// single command never stretches across the whole panel. Empty cells
		// only reserve the column width; they cannot be run.
		columns := components.ResourceColumns(width, layout.MinimumWidth, layout.MaximumColumns)
		renderCount := max(len(items), columns)
		grid := layout.CardGrid(c, &a.snippetGrid, width, renderCount, 60, func(i int) {
			if i < len(items) {
				a.commandCard(c, items[i], i)
				return
			}
			ui.Column(c).FillHeight()
		}).FillWidth().Grow(1).MinHeight(0).Padding(0, statusScrollGutter, 0, 0).Label(tr(c, "常用命令列表"))
		if grid.Submitted() && a.snippetSelected >= 0 && a.snippetSelected < len(items) {
			a.runSnippet(items[a.snippetSelected])
		}
	})
}

// commandCard is a compact tile: the full command belongs in the run dialog,
// not in every row. The grid supplies selection, keyboard navigation and the
// double-click/Enter Submitted event.
func (a *app) commandCard(c *ui.Context, command snippet.Command, index int) {
	target := a.workspaceCommandTarget()
	card := components.Surface(c, tr(c, "命令")+" "+command.Name).FillHeight().Padding(8, 12).Gap(3).Justify(ui.Center)
	if a.snippetSelected == index {
		card.Background(c.Theme().Accent.Alpha(.10))
	}
	card.Children(func() {
		ui.Text(c, reviewText(command.Name)).FontSize(13).Bold().FillWidth().MinWidth(0).SingleLine().Tooltip(command.Name)
		if a.snippetGroup == snippetAllGroups {
			group := strings.TrimSpace(command.Group)
			if group == "" {
				group = tr(c, "未分组")
			}
			ui.Text(c, reviewText(group)).FontSize(10).FillWidth().MinWidth(0).SingleLine().TextColor(c.Theme().TextMuted)
		}
	})
	card.ContextMenu(func(m *ui.Menu) {
		if m.Item(tr(c, "执行")).Chosen() {
			a.runSnippetFor(command, target)
		}
		if m.Item(tr(c, "编辑")).Chosen() {
			a.editSnippet(command)
		}
		if m.Item(tr(c, "删除")).Disabled(a.snippetSaving).Chosen() {
			a.ask(tr(c, "删除常用命令？"), command.Name, tr(c, "仅删除命令库中的这条记录。"), "", "", tr(c, "删除"), func(string) { a.persistSnippet(command, true, nil) })
		}
		m.Separator()
		if m.Item(tr(c, "执行前确认")).Disabled(a.snippetSaving).Checked(!command.SkipConfirm).Chosen() {
			command.SkipConfirm = !command.SkipConfirm
			a.persistSnippet(command, false, nil)
		}
	})
}

func (a *app) filteredSnippets() []snippet.Command {
	query := strings.ToLower(strings.TrimSpace(a.snippetSearch))
	items := make([]snippet.Command, 0, len(a.snippets))
	for _, command := range a.snippets {
		switch a.snippetGroup {
		case snippetAllGroups:
		case snippetNoGroup:
			if strings.TrimSpace(command.Group) != "" {
				continue
			}
		default:
			if command.Group != a.snippetGroup {
				continue
			}
		}
		if query != "" {
			var bodies strings.Builder
			bodies.WriteString(command.Name)
			bodies.WriteString(" ")
			bodies.WriteString(command.Group)
			bodies.WriteString(" ")
			bodies.WriteString(command.Body)
			for _, variant := range command.Variants {
				bodies.WriteString(" ")
				bodies.WriteString(variant.Body)
			}
			if !strings.Contains(strings.ToLower(bodies.String()), query) {
				continue
			}
		}
		items = append(items, command)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Group != items[j].Group {
			return items[i].Group < items[j].Group
		}
		return items[i].Name < items[j].Name
	})
	return items
}

func (a *app) canAddSnippetVariant() bool {
	return len(a.snippetForm.Variants) < snippet.MaxVariants
}

func (a *app) addSnippetVariant() {
	used := map[string]bool{}
	for _, variant := range a.snippetForm.Variants {
		used[variant.OS] = true
	}
	for _, system := range snippet.SystemKeys() {
		if !used[system] {
			a.snippetForm.Variants = append(a.snippetForm.Variants, snippet.Variant{OS: system})
			return
		}
	}
	if a.canAddSnippetVariant() {
		a.snippetForm.Variants = append(a.snippetForm.Variants, snippet.Variant{OS: snippet.OSDebian})
	}
}

func (a *app) syncSnippetArgs() {
	needed := snippet.PlaceholderCount(a.snippetForm)
	if needed > snippet.MaxArgs {
		needed = snippet.MaxArgs
	}
	for len(a.snippetForm.Args) < needed {
		a.snippetForm.Args = append(a.snippetForm.Args, snippet.Arg{})
	}
	if len(a.snippetForm.Args) > needed {
		a.snippetForm.Args = a.snippetForm.Args[:needed]
	}
	for i := range a.snippetForm.Args {
		a.snippetForm.Args[i].Type = snippet.NormalizeType(a.snippetForm.Args[i].Type)
	}
}

func (a *app) saveSnippetForm() {
	if len(a.snippetForm.Args) > 0 {
		a.syncSnippetArgs()
	}
	command := a.snippetForm
	command.Name = strings.TrimSpace(command.Name)
	command.Group = strings.TrimSpace(command.Group)
	variants := make([]snippet.Variant, 0, len(command.Variants))
	for _, variant := range command.Variants {
		if strings.TrimSpace(variant.Body) != "" {
			variants = append(variants, variant)
		}
	}
	command.Variants = variants
	if err := snippet.Validate(command); err != nil {
		a.snippetError = err.Error()
		return
	}
	a.snippetError = ""
	a.persistSnippet(command, false, &snippetEditorSave{sequence: a.snippetDraft, form: a.snippetForm.Clone(), run: a.snippetRun})
}

func snippetSystemLabel(c *ui.Context, key string) string {
	if os, version, ok := strings.Cut(key, "@"); ok {
		return snippetSystemLabel(c, os) + " " + version
	}
	switch key {
	case "":
		return tr(c, "请选择模板")
	case "ubuntu":
		return "Ubuntu"
	case "debian-linux":
		return "Debian GNU/Linux"
	case "linuxmint":
		return "Linux Mint"
	case "rhel":
		return "Red Hat Enterprise Linux"
	case "fedora":
		return "Fedora"
	case "centos":
		return "CentOS"
	case "rocky":
		return "Rocky Linux"
	case "almalinux":
		return "AlmaLinux"
	case "amzn":
		return "Amazon Linux"
	case "opensuse-leap":
		return "openSUSE Leap"
	case "sles":
		return "SUSE Linux Enterprise"
	case snippet.OSDebian:
		return tr(c, "Debian / Ubuntu（apt）")
	case snippet.OSRedHat:
		return tr(c, "RHEL / Fedora（dnf 或 yum）")
	case snippet.OSSUSE:
		return tr(c, "SUSE（zypper）")
	case snippet.OSArch:
		return tr(c, "Arch（pacman）")
	case snippet.OSAlpine:
		return tr(c, "Alpine（apk）")
	case snippet.OSMacOS:
		return tr(c, "macOS")
	case snippet.OSWindows:
		return tr(c, "Windows")
	}
	return tr(c, "默认")
}

func snippetSystemSelect(c *ui.Context, selected *string, keys []string, label string) ui.Element {
	display := snippetSystemLabel(c, *selected)
	labels := make([]string, len(keys))
	for i, key := range keys {
		labels[i] = snippetSystemLabel(c, key)
	}
	control := ui.Select(c, &display, labels).Label(label)
	if control.Changed() {
		for i, value := range labels {
			if value == display {
				*selected = keys[i]
				break
			}
		}
	}
	return control
}

func snippetTypeLabel(c *ui.Context, kind string) string {
	switch snippet.NormalizeType(kind) {
	case snippet.TypeInt:
		return tr(c, "整数")
	case snippet.TypeNumber:
		return tr(c, "数字")
	}
	return tr(c, "文本")
}

func snippetTypeSelect(c *ui.Context, kind *string, label string) ui.Element {
	keys := []string{snippet.TypeText, snippet.TypeInt, snippet.TypeNumber}
	labels := make([]string, len(keys))
	for i, key := range keys {
		labels[i] = snippetTypeLabel(c, key)
	}
	display := snippetTypeLabel(c, *kind)
	control := ui.Select(c, &display, labels).Label(label)
	if control.Changed() {
		for i, value := range labels {
			if value == display {
				*kind = keys[i]
				break
			}
		}
	}
	return control
}

func (a *app) snippetDetectedSystem(s *session) string {
	if s != nil && s.target.Kind != "docker-terminal" && s.stats != nil && s.stats.Inventory != nil {
		i := s.stats.Inventory
		return snippet.DetectedSystem(i.OS, i.OSID, i.OSVersion)
	}
	return ""
}

func (a *app) runSnippet(command snippet.Command) {
	a.runSnippetFor(command, a.workspaceCommandTarget())
}

func (a *app) workspaceCommandTarget() *session {
	if a.renderingWorkspaceTool != nil {
		return a.workspaceToolSource(a.renderingWorkspaceTool)
	}
	return a.currentTerminal()
}

func (a *app) runSnippetFor(command snippet.Command, target *session) {
	if target == nil || !a.hasSession(target) || target.term == nil || target.closed {
		a.status = tr(nil, "请先打开终端")
		return
	}
	options := snippet.Options(command)
	if len(options) == 0 {
		a.status = tr(nil, "该命令没有可执行的版本")
		return
	}
	detected := a.snippetDetectedSystem(target)
	system := snippet.ChooseSystem(command, detected)
	rawBody, _ := snippet.BodyFor(command, system)
	_, _, missingVars := a.resolveSnippetVariables(target, rawBody, nil)
	if !missingVars && !snippetRunNeedsDialog(command, system, detected, command.SkipConfirm) {
		_, body, err := a.renderSnippetWithVars(target, command, system, snippet.PresetValues(command, system), nil)
		if err != nil {
			a.status = err.Error()
			return
		}
		if err = a.sendSnippetCommand(target, body); err != nil {
			a.status = err.Error()
		}
		return
	}

	state := &snippetRunState{detached: a.toolsWindowFocused(), command: command.Clone(), target: target, label: terminalTargetLabel(target), system: system, detected: detected, skip: command.SkipConfirm}
	state.destination = destinationOf(target)
	a.fillSnippetValues(state)
	a.snippetRun = state
	a.contentFocus = false
	a.invalidateWindows()
}

// snippetRunNeedsDialog keeps the double click one step: a dropped
// confirmation only sends commands that need no choice or value. A command
// with only a variant for another detected system still asks once, so it
// cannot run on the wrong system just because the reminder was dropped.
func snippetRunNeedsDialog(command snippet.Command, system, detected string, skip bool) bool {
	if !skip || system == "" || snippet.ChooseSystem(command, detected) != system || (detected == "" && len(command.Variants) > 0) {
		return true
	}
	used := snippet.UsedArgs(command, system)
	for i, arg := range snippet.ArgsFor(command, system) {
		if used[i] && !arg.SkipPrompt {
			return true
		}
	}
	return false
}

func (a *app) fillSnippetValues(state *snippetRunState) {
	args := snippet.ArgsFor(state.command, state.system)
	values := make([]string, len(args))
	for i := range args {
		if i < len(state.values) {
			values[i] = state.values[i]
		} else {
			values[i] = args[i].Preset
		}
	}
	state.values = values
	a.loadSnippetHistory(state)
}

func (a *app) executeSnippetRun(state *snippetRunState) {
	a.submitSnippetRun(state, true)
}

func (a *app) submitSnippetRun(state *snippetRunState, execute bool) {
	_, body, err := a.renderSnippetWithVars(state.target, state.command, state.system, state.values, state.varOverrides)
	a.sendSnippetPreview(state, body, err, execute)
}

func (a *app) sendSnippetPreview(state *snippetRunState, body string, err error, execute bool) {
	if state.system == "" {
		state.error = tr(nil, "请选择模板")
		return
	}
	if err != nil {
		state.error = err.Error()
		return
	}
	if !execute && strings.ContainsAny(body, "\r\n") {
		state.error = tr(nil, "多行命令请使用发送并执行")
		return
	}
	if a.snippetRun != state || state.destination.session != nil && state.destination != destinationOf(state.target) {
		state.error = tr(nil, "目标终端已变化，请重新选择。")
		return
	}
	if execute && state.skip != state.command.SkipConfirm && a.snippetSaving {
		state.error = tr(nil, "正在保存其他更改，请稍后重试")
		return
	}
	if err = a.sendSnippetInput(state.target, body, execute); err != nil {
		state.error = err.Error()
		return
	}
	a.recordSnippetHistory(state)
	if execute && state.skip != state.command.SkipConfirm {
		command := state.command.Clone()
		command.SkipConfirm = state.skip
		a.persistSnippet(command, false, nil)
	}
	a.snippetRun = nil
	a.page = 1
	a.activateTerminal(state.target, true)
}

func (a *app) sendSnippetCommand(target *session, body string) error {
	return a.sendSnippetInput(target, body, true)
}

func (a *app) sendSnippetInput(target *session, body string, execute bool) error {
	if target == nil || a.sessionIndex(target) < 0 || target.closed || target.term == nil {
		return errors.New(tr(nil, "原终端已关闭，命令未发送"))
	}
	select {
	case <-target.term.Done():
		return errors.New(tr(nil, "终端已断开，请重新连接"))
	default:
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	if execute {
		body += "\r"
	}
	target.term.Send([]byte(body))
	a.status = tr(nil, "命令已发送到 ") + sessionDisplayName(nil, target)
	if !execute {
		a.status = tr(nil, "命令已填入终端：") + sessionDisplayName(nil, target)
	}
	return nil
}

// snippetEditorSave identifies the exact editor instance and content that
// requested a save, so a late completion cannot close a newer draft.
type snippetEditorSave struct {
	sequence uint64
	form     snippet.Command
	run      *snippetRunState
}

func (a *app) persistSnippet(command snippet.Command, remove bool, editor *snippetEditorSave) {
	if a.snippetSaving || !a.online {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		return
	}
	cli, gen, ctx, load := a.client, a.epoch.Load(), a.operationContext(), a.snippetLoad
	command = command.Clone()
	a.snippetSaving = true
	go func() {
		saveCtx, cancel := context.WithTimeout(ctx, snippetRPCTimeout)
		err := cli.SaveSnippet(saveCtx, command, remove, owner)
		cancel()
		if err != nil {
			a.postUI(func() {
				if a.epoch.Load() != gen {
					return
				}
				a.snippetSaving = false
				if load == a.snippetLoad {
					a.status = err.Error()
					if editor != nil && editor.sequence == a.snippetDraft {
						a.snippetError = err.Error()
					}
				}
			})
			return
		}
		listCtx, cancel := context.WithTimeout(ctx, snippetRPCTimeout)
		commands, listErr := cli.ListSnippets(listCtx, owner)
		cancel()
		a.postUI(func() {
			if a.epoch.Load() != gen {
				return
			}
			a.snippetSaving = false
			if load != a.snippetLoad {
				return
			}
			a.snippetLoad++
			if remove && a.snippetRun != nil && a.snippetRun.command.ID == command.ID {
				a.snippetRun = nil
			}
			if editor != nil && editor.sequence == a.snippetDraft && reflect.DeepEqual(editor.form, a.snippetForm.Clone()) {
				// Only the editor opened for this preview can replace its
				// template. A late preference save only refreshes the library.
				if run := a.snippetRun; run != nil && run == editor.run && run.command.ID == command.ID {
					run.command = command.Clone()
					run.skip = command.SkipConfirm
					a.resetSnippetPreview(run)
				}
				a.snippetOpen = false
				a.snippetForm, a.snippetOriginal, a.snippetError = snippet.Command{}, snippet.Command{}, ""
			}
			if listErr != nil {
				a.status = tr(nil, "常用命令已保存，但列表刷新失败：") + listErr.Error()
				return
			}
			a.snippets = commands
			a.status = tr(nil, "常用命令已加密保存")
		})
	}()
}

func (a *app) loadSnippets() {
	// Every save already reloads the library before its completion.
	if a.snippetSaving || !a.online || a.server == nil || (a.win == nil && a.dispatch == nil) {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		return
	}
	cli, gen, ctx := a.client, a.epoch.Load(), a.operationContext()
	a.snippetLoad++
	load := a.snippetLoad
	go func() {
		listCtx, cancel := context.WithTimeout(ctx, snippetRPCTimeout)
		commands, err := cli.ListSnippets(listCtx, owner)
		cancel()
		a.postUI(func() {
			if a.epoch.Load() != gen || load != a.snippetLoad {
				return
			}
			if err != nil {
				a.status = tr(nil, "无法加载常用命令：") + err.Error()
				return
			}
			a.snippets = commands
		})
	}()
}
