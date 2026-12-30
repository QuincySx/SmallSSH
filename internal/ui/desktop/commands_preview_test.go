//go:build preview_qa

package desktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/monitor"
	"sshclient/internal/model/snippet"
	"sshclient/internal/ui/desktop/components"
)

// Opt-in, offline snapshots for the saved-command panel and dialogs. They
// never start a window, a terminal or a broker.
func serviceCommandPreview() snippet.Command {
	return snippet.Command{ID: "service-start", Name: "启动服务", Group: "运维", Variants: []snippet.Variant{
		{OS: "ubuntu", Version: "24.04", Body: "sudo systemctl $1 $2@$3.service"},
		{OS: "ubuntu", Version: "22.04", Body: "sudo service $2-$3 $1"},
		{OS: snippet.OSAlpine, Version: "3.20", Body: "sudo rc-service $2-$3 $1"}},
		Args: []snippet.Arg{{Name: "动作", Preset: "start", SkipPrompt: true}, {Name: "服务名", Preset: "orders"}, {Name: "实例", Preset: "blue"}}}
}

func TestSavedCommandSnapshotsWithoutWindows(t *testing.T) {
	if os.Getenv("SSH_CLIENT_PREVIEW_QA") != "1" {
		t.Skip("opt-in offline snapshots")
	}
	dir := os.Getenv("SSH_CLIENT_UI_SNAPSHOT_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("absolute snapshot directory required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	commands := []snippet.Command{
		{ID: "update", Name: "更新系统", Group: "运维", Body: "sudo apt update && sudo apt upgrade -y $1",
			Variants: []snippet.Variant{{OS: "fedora", Version: "41", Body: "sudo dnf upgrade -y $1"}},
			Args:     []snippet.Arg{{Type: snippet.TypeText, Name: "软件包", Preset: "nginx"}}},
		{ID: "deploy", Name: "发布前端", Group: "发布", Body: "cd /srv/app && ./deploy.sh"},
		{ID: "disk", Name: "磁盘占用", Body: "df -h"},
	}
	for _, variant := range []string{"panel", "panel-narrow", "panel-filter", "empty", "editor", "editor-mode", "editor-compact", "editor-legacy", "run", "run-fixed", "run-dark", "run-history", "run-narrow", "run-suggestion", "run-suggestion-en", "run-no-history", "run-many"} {
		t.Run(variant, func(t *testing.T) {
			a := &app{online: true, appSnippets: appSnippets{snippets: commands, snippetSelected: 0}}
			width, height, view := 760, 380, a.commandsView
			dark := variant == "run-dark"
			switch variant {
			case "panel-narrow":
				width = 380
			case "empty":
				a.snippets = nil
				width = 620
			case "panel-filter":
				a.snippetGroup = "运维"
			case "editor", "editor-mode", "editor-compact":
				a.editSnippet(serviceCommandPreview())
				view, width, height = a.snippetDialog, 720, 687
				if variant == "editor-compact" {
					width = 430
				}
			case "editor-legacy":
				a.newSnippet()
				a.snippetForm.Name, a.snippetForm.Body = "字段统计", "awk '{print $1}' access.log | sort | uniq -c"
				view, width, height = a.snippetDialog, 640, 620
			case "run", "run-dark", "run-fixed", "run-history", "run-narrow", "run-suggestion", "run-suggestion-en", "run-no-history", "run-many":
				command := snippet.Command{ID: "inspect", Name: "查看容器", Body: "pct config $1", Args: []snippet.Arg{{Name: "ContainerID", Type: snippet.TypeInt, Preset: "100"}}}
				if variant == "run-fixed" {
					command.Args[0].SkipPrompt = true
				}
				if variant == "run-no-history" {
					command.Args[0].NoHistory = true
				}
				if variant == "run-many" {
					command.Body = "pct set $1 -hostname $2 -memory $3 -cores $4"
					command.Args = append(command.Args, snippet.Arg{Name: "名称", Preset: "web"}, snippet.Arg{Name: "内存 MiB", Type: snippet.TypeInt, Preset: "1024"}, snippet.Arg{Name: "CPU 核心", Type: snippet.TypeInt, Preset: "2"})
				}
				state := &snippetRunState{command: command, label: "PVE 测试节点 · example@192.0.2.10:22", system: snippet.OSDefault}
				if variant == "run" {
					state.target = &session{host: "example", name: "Web 生产环境", stats: &monitor.Stats{Inventory: &monitor.Inventory{OSID: "ubuntu", OSVersion: "22.04.5"}}}
					state.command.Variants = []snippet.Variant{{OS: "ubuntu", Version: "22.04", Body: "pct config $1"}}
					state.detected = a.snippetDetectedSystem(state.target)
					state.system = snippet.ChooseSystem(state.command, state.detected)
				}
				a.fillSnippetValues(state)
				state.sets = []snippet.ParameterSet{{Name: "生产 Web", Values: map[int]string{0: "101"}}, {Values: map[int]string{0: "200"}}}
				a.snippetRun = state
				view, width, height = a.snippetRunDialog, 620, 640
				if variant == "run" {
					width, height = 960, 660
				}
				if variant == "run-narrow" || variant == "run-suggestion" || variant == "run-suggestion-en" {
					width = 420
					state.target = &session{host: "example", name: "PVE 测试节点"}
					state.target.target.Endpoint = "example@192.0.2.10:22"
					if variant != "run-narrow" {
						state.command.Variants = []snippet.Variant{{OS: "ubuntu", Version: "22.04", Body: "pct status $1"}}
						state.target.stats = &monitor.Stats{Inventory: &monitor.Inventory{OSID: "ubuntu", OSVersion: "22.04.5"}}
					}
					if variant == "run-suggestion-en" {
						t.Setenv("MYGO_LOCALE", "en")
						width, height = 560, 560
						state.command.Name = "Inspect container"
						state.target.name = "PVE staging"
						state.target.target.Endpoint = "deployment-manager@containers-01.infrastructure.staging.example.invalid:2222"
					}
				}
				if variant == "run-many" {
					height = 740
				}
			}
			tt := ui.NewTester(func(c *ui.Context) { components.ApplyTheme(c, false); view(c) }, width, height)
			if variant == "run-suggestion-en" {
				tt.SetLocale("en")
			}
			tt.SetDark(dark)
			if variant == "editor-mode" {
				if err := tt.Click("参数 2 发送时"); err != nil {
					t.Fatal(err)
				}
			}
			if variant == "run-history" {
				if err := tt.Click("选择参数组"); err != nil {
					t.Fatal(err)
				}
			}
			file, err := os.OpenFile(filepath.Join(dir, "commands-"+variant+".png"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(file, tt.Image())
			closeErr := file.Close()
			if err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
		})
	}
}
