package desktop

import (
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/sshconfig"
	"sshclient/internal/ui/desktop/components"
)

type sshConfigPreviewItem struct {
	entry     sshconfig.Entry
	exists    bool
	selected  bool
	hasKey    bool
	keyReason string
}

type dataBackupState struct {
	busy    bool
	message string
	errMsg  string

	// SSH Config import preview
	sshSourcePath  string
	sshItems       []sshConfigPreviewItem
	sshDiagnostics []string

	// Encrypted backup export
	exportMasterPass string
	exportBackupPass string

	// Encrypted backup restore
	restorePath      string
	restorePass      string
	restoreOverwrite bool
	restoreData      *vault.BackupData
	restorePlan      *vault.BackupRestorePlan
}

func (s *dataBackupState) clearSensitive() {
	s.exportMasterPass = ""
	s.exportBackupPass = ""
	s.restorePass = ""
	s.restoreData = nil
	s.restorePlan = nil
}

func (a *app) dataBackupSettings(c *ui.Context) {
	st := &a.dataBackup

	// Section 1: ~/.ssh/config Import & Export
	settingsGroup(c).Padding(12, 16).Gap(10).Label(tr(c, "SSH Config 导入导出设置")).Children(func() {
		ui.Text(c, tr(c, "SSH Config 导入与导出")).FontSize(13).Bold()
		ui.Text(c, tr(c, "从 OpenSSH 配置文件导入主机，或导出仅含主机信息的配置（不含密码与私钥）。")).
			FillWidth().FontSize(12).TextColor(c.Theme().TextMuted)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if components.Button(c, tr(c, "读取 ~/.ssh/config"), components.ButtonOptions{Disabled: st.busy}).Clicked() {
				a.previewDefaultSSHConfig()
			}
			if components.Button(c, tr(c, "选择文件导入…"), components.ButtonOptions{Variant: components.Quiet, Disabled: st.busy}).Clicked() {
				a.chooseSSHConfigImport()
			}
			if components.Button(c, tr(c, "导出 SSH Config…"), components.ButtonOptions{Variant: components.Quiet, Disabled: st.busy || len(a.connections) == 0}).Clicked() {
				a.chooseSSHConfigExport()
			}
		})

		if len(st.sshItems) > 0 || len(st.sshDiagnostics) > 0 {
			ui.Divider(c)
			if st.sshSourcePath != "" {
				ui.Text(c, tr(c, "来源：")+reviewText(st.sshSourcePath)).FontSize(11).TextColor(c.Theme().TextMuted).SingleLine()
			}
			selectedCount := 0
			for i := range st.sshItems {
				item := &st.sshItems[i]
				if item.selected {
					selectedCount++
				}
				c.Key(fmt.Sprintf("sshcfg:%d:%s", i, item.entry.Alias))
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					label := fmt.Sprintf("%s  (%s@%s:%d)", reviewText(item.entry.Alias), reviewText(item.entry.User), reviewText(item.entry.HostName), item.entry.Port)
					ui.Checkbox(c, &item.selected, label).Grow(1)
					badge := tr(c, "新增")
					badgeColor := c.Theme().Accent
					if item.exists {
						badge = tr(c, "已存在")
						badgeColor = c.Theme().TextMuted
					} else if item.hasKey {
						badge = tr(c, "含私钥") + " · " + reviewText(filepath.Base(item.entry.IdentityFile))
					}
					ui.Text(c, badge).FontSize(11).TextColor(badgeColor).Shrink(0)
				})
			}
			if len(st.sshDiagnostics) > 0 {
				shown := min(len(st.sshDiagnostics), 4)
				for i := 0; i < shown; i++ {
					ui.Text(c, "• "+reviewText(st.sshDiagnostics[i])).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
				}
				if len(st.sshDiagnostics) > shown {
					ui.Text(c, fmt.Sprintf(tr(c, "另有 %d 条跳过提示"), len(st.sshDiagnostics)-shown)).FontSize(11).TextColor(c.Theme().TextMuted)
				}
			}
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if components.Button(c, fmt.Sprintf(tr(c, "导入选中主机 (%d)"), selectedCount), components.ButtonOptions{Variant: components.Primary, Disabled: st.busy || selectedCount == 0}).Clicked() {
					a.applySSHConfigImport()
				}
				if components.Button(c, tr(c, "取消预览"), components.ButtonOptions{Variant: components.Quiet, Disabled: st.busy}).Clicked() {
					st.sshItems, st.sshDiagnostics, st.sshSourcePath = nil, nil, ""
				}
			})
		}
	})

	// Section 2: Encrypted Local Backup & Restore
	settingsGroup(c).Padding(12, 16).Gap(10).Label(tr(c, "加密备份与恢复设置")).Children(func() {
		ui.Text(c, tr(c, "加密本地备份与恢复")).FontSize(13).Bold()
		ui.Text(c, tr(c, "导出或恢复服务器、线路、常用命令与备注；不包含活跃会话、授权票据或本机审计链。")).
			FillWidth().FontSize(12).TextColor(c.Theme().TextMuted)

		// Export sub-block
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, tr(c, "导出加密备份")).FontSize(12).Bold()
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c, &st.exportMasterPass).Password().Grow(1).MinWidth(0).Height(components.FormHeight).
					Placeholder(tr(c, "当前主密码")).Label(tr(c, "备份导出主密码"))
				ui.TextInput(c, &st.exportBackupPass).Password().Grow(1).MinWidth(0).Height(components.FormHeight).
					Placeholder(tr(c, "备份加密密码（至少 12 位）")).Label(tr(c, "备份加密密码"))
			})
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				disabled := st.busy || st.exportMasterPass == "" || len(st.exportBackupPass) < 12
				if components.Button(c, tr(c, "导出加密备份…"), components.ButtonOptions{Disabled: disabled}).Clicked() {
					a.chooseBackupExport()
				}
			})
		})

		ui.Divider(c)

		// Restore sub-block
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, tr(c, "从加密备份恢复")).FontSize(12).Bold()
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if components.Button(c, tr(c, "选择备份文件…"), components.ButtonOptions{Variant: components.Quiet, Disabled: st.busy}).Clicked() {
					a.chooseBackupRestoreFile()
				}
				if st.restorePath != "" {
					ui.Text(c, reviewText(filepath.Base(st.restorePath))).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().Grow(1)
				}
			})
			if st.restorePath != "" {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c, &st.restorePass).Password().Grow(1).MinWidth(0).Height(components.FormHeight).
						Placeholder(tr(c, "输入备份密码")).Label(tr(c, "恢复备份密码"))
					if components.Button(c, tr(c, "解密并预览"), components.ButtonOptions{Disabled: st.busy || st.restorePass == ""}).Clicked() {
						a.previewBackupRestore()
					}
				})
			}
			if st.restoreData != nil {
				plan := vault.PlanBackupRestore(*st.restoreData, a.connections, a.routes, a.snippets, st.restoreOverwrite)
				st.restorePlan = &plan
				summary := fmt.Sprintf(
					tr(c, "预览：服务器新增 %d / 已有 %d · 线路新增 %d / 已有 %d · 命令新增 %d / 已有 %d · 备注 %d"),
					plan.NewProfiles, plan.ConflictProfiles,
					plan.NewRoutes, plan.ConflictRoutes,
					plan.NewSnippets, plan.ConflictSnippets,
					plan.NotesCount,
				)
				ui.Text(c, summary).FillWidth().FontSize(12).TextColor(c.Theme().Text)
				ui.Checkbox(c, &st.restoreOverwrite, tr(c, "覆盖同名/同 ID 的已有项")).Label(tr(c, "恢复备份覆盖已有项"))
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					total := len(plan.Profiles) + len(plan.Routes) + len(plan.Snippets) + len(plan.Notes)
					if components.Button(c, tr(c, "确认恢复"), components.ButtonOptions{Variant: components.Primary, Disabled: st.busy || total == 0}).Clicked() {
						a.applyBackupRestore()
					}
					if components.Button(c, tr(c, "取消恢复"), components.ButtonOptions{Variant: components.Quiet, Disabled: st.busy}).Clicked() {
						st.restoreData, st.restorePlan, st.restorePass, st.restorePath = nil, nil, "", ""
					}
				})
			}
		})
	})

	if st.message != "" {
		ui.Text(c, reviewText(st.message)).FillWidth().FontSize(12).TextColor(c.Theme().Accent)
	}
	if st.errMsg != "" {
		ui.Text(c, reviewText(st.errMsg)).FillWidth().FontSize(12).TextColor(c.Theme().Danger)
	}
}

func currentLocalUsername() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		if i := strings.LastIndexAny(u.Username, `\/`); i >= 0 {
			return u.Username[i+1:]
		}
		return u.Username
	}
	return "root"
}

func (a *app) previewDefaultSSHConfig() {
	home, err := os.UserHomeDir()
	if err != nil {
		a.dataBackup.errMsg = err.Error()
		return
	}
	a.loadSSHConfigPreview(filepath.Join(home, ".ssh", "config"))
}

func (a *app) chooseSSHConfigImport() {
	st := &a.dataBackup
	parent := a.settingsDialogParent()
	a.work(&st.busy, func() (func(), error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: tr(nil, "选择 SSH Config 文件")})
		return func() {
			if len(paths) > 0 {
				a.loadSSHConfigPreview(paths[0])
			}
		}, err
	})
}

func readRegularFileLimited(path string, maxBytes int64) ([]byte, error) {
	// Lstat BEFORE Open so FIFOs, sockets, device nodes, and symlinks cannot
	// block the worker goroutine or escape the expected path.
	linfo, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !linfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%s", tr(nil, "只支持读取普通文件"))
	}
	if linfo.Size() > maxBytes {
		return nil, fmt.Errorf("%s", tr(nil, "文件过大，已拒绝读取"))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s", tr(nil, "只支持读取普通文件"))
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%s", tr(nil, "文件过大，已拒绝读取"))
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%s", tr(nil, "文件过大，已拒绝读取"))
	}
	return raw, nil
}

func writePrivateFileAtomic(dest string, data []byte) error {
	if linfo, err := os.Lstat(dest); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
			return fmt.Errorf("%s", tr(nil, "只支持写入普通文件，不会覆盖符号链接"))
		}
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".smallssh-export-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (a *app) loadSSHConfigPreview(path string) {
	st := &a.dataBackup
	st.message, st.errMsg = "", ""
	home, _ := os.UserHomeDir()
	defaultUser := currentLocalUsername()
	existing := append([]vault.Summary(nil), a.connections...)

	a.work(&st.busy, func() (func(), error) {
		raw, err := readRegularFileLimited(path, 4<<20)
		if err != nil {
			return func() { st.errMsg = err.Error() }, nil
		}
		res, err := sshconfig.Parse(strings.NewReader(string(raw)), defaultUser, home)
		if err != nil {
			return func() { st.errMsg = err.Error() }, nil
		}
		items := buildSSHConfigPreviewItems(res.Entries, existing)
		return func() {
			st.sshSourcePath = path
			st.sshItems = items
			st.sshDiagnostics = res.Diagnostics
			if len(items) == 0 {
				st.message = tr(nil, "未在配置中找到可导入的具体主机")
			}
		}, nil
	})
}

func buildSSHConfigPreviewItems(entries []sshconfig.Entry, existing []vault.Summary) []sshConfigPreviewItem {
	items := make([]sshConfigPreviewItem, 0, len(entries))
	for _, entry := range entries {
		exists := false
		for _, cur := range existing {
			if cur.IsFTP() {
				continue
			}
			if strings.EqualFold(cur.Name, entry.Alias) || (strings.EqualFold(cur.Host, entry.HostName) && cur.Port == entry.Port && cur.User == entry.User) {
				exists = true
				break
			}
		}
		hasKey := false
		keyReason := ""
		if entry.IdentityFile != "" {
			if raw, err := readRegularFileLimited(entry.IdentityFile, 1<<20); err == nil && len(raw) > 0 && strings.Contains(string(raw), "PRIVATE KEY") {
				hasKey = true
			} else {
				keyReason = "missing-or-unreadable"
			}
		}
		items = append(items, sshConfigPreviewItem{
			entry:     entry,
			exists:    exists,
			selected:  !exists,
			hasKey:    hasKey,
			keyReason: keyReason,
		})
	}
	return items
}

func (a *app) applySSHConfigImport() {
	st := &a.dataBackup
	owner, err := a.unlockedOwner()
	if err != nil {
		st.errMsg = err.Error()
		return
	}
	selected := make([]sshConfigPreviewItem, 0, len(st.sshItems))
	for _, item := range st.sshItems {
		if item.selected {
			selected = append(selected, item)
		}
	}
	if len(selected) == 0 {
		return
	}
	existing := append([]vault.Summary(nil), a.connections...)
	cli, ctx := a.client, a.operationContext()
	st.message, st.errMsg = "", ""

	a.work(&st.busy, func() (func(), error) {
		imported := 0
		var failures []string
		// Map alias -> saved profile ID so ProxyJump can resolve to Relay.
		aliasToID := map[string]string{}
		for _, cur := range existing {
			if !cur.IsFTP() {
				aliasToID[strings.ToLower(cur.Name)] = cur.ID
			}
		}
		// Pre-assign IDs for newly imported entries.
		newIDs := make([]string, len(selected))
		for i, item := range selected {
			id := vault.ShortID()
			newIDs[i] = id
			aliasToID[strings.ToLower(item.entry.Alias)] = id
		}
		// Topologically sort selected entries so multi-hop ProxyJump chains save parents first.
		aliasToIdx := map[string]int{}
		for i, item := range selected {
			aliasToIdx[strings.ToLower(item.entry.Alias)] = i
		}
		visited := make([]int, len(selected))
		order := make([]int, 0, len(selected))
		var visit func(i int)
		visit = func(i int) {
			if visited[i] != 0 {
				return
			}
			visited[i] = 1
			if jump := strings.ToLower(selected[i].entry.ProxyJump); jump != "" {
				if parentIdx, ok := aliasToIdx[jump]; ok && parentIdx != i {
					visit(parentIdx)
				}
			}
			visited[i] = 2
			order = append(order, i)
		}
		for i := range selected {
			visit(i)
		}

		for _, i := range order {
			item := selected[i]
			p := vault.Profile{
				ID:   newIDs[i],
				Name: item.entry.Alias,
				Host: item.entry.HostName,
				Port: item.entry.Port,
				User: item.entry.User,
				Auth: "password",
			}
			if item.entry.IdentityFile != "" {
				if raw, readErr := readRegularFileLimited(item.entry.IdentityFile, 1<<20); readErr == nil && len(raw) > 0 && strings.Contains(string(raw), "PRIVATE KEY") {
					p.Auth = "key"
					p.PrivateKey = string(raw)
				}
			}
			if item.entry.ProxyJump != "" {
				if relayID, ok := aliasToID[strings.ToLower(item.entry.ProxyJump)]; ok && relayID != p.ID {
					p.Network.Relay = relayID
				}
			}
			if err := cli.SaveConnection(ctx, vault.ProfileChange{Profile: p}, owner); err != nil {
				failures = append(failures, item.entry.Alias+": "+err.Error())
				continue
			}
			imported++
		}
		return func() {
			st.sshItems, st.sshDiagnostics, st.sshSourcePath = nil, nil, ""
			if imported > 0 {
				st.message = fmt.Sprintf(tr(nil, "已成功导入 %d 台主机"), imported)
				a.wakePoll()
			}
			if len(failures) > 0 {
				st.errMsg = strings.Join(failures, " · ")
			}
		}, nil
	})
}

func (a *app) exportSSHConfigText() string {
	idToName := map[string]string{}
	for _, s := range a.connections {
		if !s.IsFTP() {
			idToName[s.ID] = s.Name
		}
	}
	entries := make([]sshconfig.ExportEntry, 0, len(a.connections))
	for _, s := range a.connections {
		if s.IsFTP() {
			continue
		}
		entries = append(entries, sshconfig.ExportEntry{
			Alias:     s.Name,
			HostName:  s.Host,
			Port:      s.Port,
			User:      s.User,
			ProxyJump: idToName[s.Network.Relay],
		})
	}
	return sshconfig.Format(entries)
}

func (a *app) chooseSSHConfigExport() {
	st := &a.dataBackup
	content := a.exportSSHConfigText()
	parent := a.settingsDialogParent()
	st.message, st.errMsg = "", ""
	a.work(&st.busy, func() (func(), error) {
		dest, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, Title: tr(nil, "导出 SSH Config"), DefaultPath: "smallssh_config"})
		if err != nil || dest == "" {
			return nil, err
		}
		if err := writePrivateFileAtomic(dest, []byte(content)); err != nil {
			return func() { st.errMsg = err.Error() }, nil
		}
		return func() { st.message = tr(nil, "已导出 SSH Config（不含密码与私钥）") }, nil
	})
}

func (a *app) chooseBackupExport() {
	st := &a.dataBackup
	masterPass := []byte(st.exportMasterPass)
	backupPass := []byte(st.exportBackupPass)
	st.exportMasterPass = ""
	st.exportBackupPass = ""
	st.message, st.errMsg = "", ""
	vaultFile := vault.Path(a.dir)
	parent := a.settingsDialogParent()

	a.work(&st.busy, func() (func(), error) {
		defer wipe(masterPass)
		defer wipe(backupPass)
		dest, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, Title: tr(nil, "导出加密备份"), DefaultPath: "smallssh.backup"})
		if err != nil || dest == "" {
			return nil, err
		}
		blob, err := vault.ExportBackup(vaultFile, masterPass, backupPass)
		if err != nil {
			return func() { st.errMsg = err.Error() }, nil
		}
		if err := writePrivateFileAtomic(dest, blob); err != nil {
			return func() { st.errMsg = err.Error() }, nil
		}
		return func() { st.message = tr(nil, "加密备份已导出") }, nil
	})
}

func (a *app) chooseBackupRestoreFile() {
	st := &a.dataBackup
	st.message, st.errMsg = "", ""
	parent := a.settingsDialogParent()
	a.work(&st.busy, func() (func(), error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: tr(nil, "选择加密备份文件")})
		return func() {
			if len(paths) > 0 {
				st.restorePath = paths[0]
				st.restoreData = nil
				st.restorePlan = nil
			}
		}, err
	})
}

func (a *app) previewBackupRestore() {
	st := &a.dataBackup
	path := st.restorePath
	pass := []byte(st.restorePass)
	st.restorePass = ""
	st.message, st.errMsg = "", ""
	if path == "" || len(pass) == 0 {
		wipe(pass)
		return
	}
	a.work(&st.busy, func() (func(), error) {
		defer wipe(pass)
		raw, err := readRegularFileLimited(path, 16<<20)
		if err != nil {
			return func() { st.errMsg = err.Error() }, nil
		}
		data, err := vault.OpenBackup(raw, pass)
		if err != nil {
			return func() { st.errMsg = err.Error() }, nil
		}
		return func() {
			st.restoreData = &data
		}, nil
	})
}

func (a *app) applyBackupRestore() {
	st := &a.dataBackup
	if st.restoreData == nil {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		st.errMsg = err.Error()
		return
	}
	plan := vault.PlanBackupRestore(*st.restoreData, a.connections, a.routes, a.snippets, st.restoreOverwrite)
	cli, ctx := a.client, a.operationContext()
	st.message, st.errMsg = "", ""

	a.work(&st.busy, func() (func(), error) {
		restoredProfiles, restoredRoutes, restoredSnippets, restoredNotes := 0, 0, 0, 0
		var failures []string
		// Restore profiles and saved routes in exact joint topological order so
		// multi-hop Profile->Relay, Profile->SavedRoute, and SavedRoute->Relay
		// references all resolve cleanly.
		for _, step := range plan.Steps {
			if step.Route != nil {
				r := *step.Route
				if err := cli.SaveRoute(ctx, r, false, false, owner); err != nil {
					failures = append(failures, r.Name+": "+err.Error())
					continue
				}
				restoredRoutes++
				continue
			}
			if step.Profile != nil {
				p := *step.Profile
				if err := cli.SaveConnection(ctx, vault.ProfileChange{Profile: p}, owner); err != nil {
					failures = append(failures, p.Name+": "+err.Error())
					continue
				}
				// Preserve backed-up VNC settings when overwriting an existing profile.
				if p.VNC != (vault.VNCSettings{}) {
					_ = cli.SaveVNCSettings(ctx, p.ID, p.VNC, owner)
				}
				restoredProfiles++
			}
		}
		for _, cmd := range plan.Snippets {
			if err := cli.SaveSnippet(ctx, cmd, false, owner); err != nil {
				failures = append(failures, cmd.Name+": "+err.Error())
				continue
			}
			restoredSnippets++
		}
		for hostID, note := range plan.Notes {
			if err := cli.SaveServerNote(ctx, hostID, note, owner); err != nil {
				failures = append(failures, hostID+": "+err.Error())
				continue
			}
			restoredNotes++
		}
		routes, _ := cli.ListRoutes(ctx, owner)
		return func() {
			st.restoreData, st.restorePlan, st.restorePath, st.restorePass = nil, nil, "", ""
			st.message = fmt.Sprintf(tr(nil, "恢复完成：服务器 %d · 线路 %d · 命令 %d · 备注 %d"), restoredProfiles, restoredRoutes, restoredSnippets, restoredNotes)
			if len(failures) > 0 {
				st.errMsg = strings.Join(failures, " · ")
			}
			if routes != nil {
				a.routes = routes
			}
			a.wakePoll()
			a.loadSnippets()
		}, nil
	})
}

func (a *app) settingsDialogParent() *mygo.Window {
	if a.settingsOpen {
		if w, ok := a.settingsWin.handle.(*mygo.Window); ok {
			return w
		}
	}
	return a.win
}
