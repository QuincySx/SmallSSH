package desktop

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/daemon/sshconn"
)

func TestIdentityConfirmationFitsSmallDialogWithoutHidingTrustActions(t *testing.T) {
	for _, locale := range []string{"zh-Hans", "en"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("MYGO_LOCALE", locale)
			a := &app{ctx: context.Background(), online: true, page: 1}
			target := vault.Summary{Host: "2001:db8::10", Port: 22, User: "demo"}
			identity := sshconn.HostIdentity{Fingerprint: "SHA256:w1H85gE9C7qRE4zP0O4Wp5vM7Tg5J2Gr8RcbX6cVxfk"}
			a.showHostIdentityPrompt(target, identity, func() { t.Fatal("cancel accepted trust") })
			tt := ui.NewTester(a.view, 560, 480)
			tt.SetLocale(locale)
			dialog, ok := tt.Find(a.prompt.title + tr(nil, "对话框"))
			trust, found := tt.Find(a.prompt.accept)
			back, cancelFound := tt.Find(tr(nil, "取消"))
			fp, fpFound := tt.Find(a.prompt.message)
			if !ok || !found || !cancelFound || !fpFound || dialog.W != 480 || dialog.H >= 380 {
				t.Fatal("identity dialog oversized or missing content", dialog, trust, back, fp)
			}
			for _, r := range []ui.Rect{trust, back, fp} {
				if r.X < dialog.X || r.X+r.W > dialog.X+dialog.W+0.5 || r.Y < dialog.Y || r.Y+r.H > dialog.Y+dialog.H+0.5 {
					t.Fatal("identity content escaped dialog", r, dialog)
				}
			}
			if math.Abs(float64(trust.X+trust.W-(dialog.X+dialog.W-16))) > 0.5 || back.X+back.W > trust.X {
				t.Fatal("actions not grouped right", trust, back)
			}
			if err := tt.Click(tr(nil, "取消")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConnectionModalKeepsWorkspaceAndProtectsDraft(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := &app{
			ctx:    context.Background(),
			online: true,
			page:   1,
			appConnections: appConnections{
				sidebarWidth: 190,
				groups:       map[string]*bool{},
			},
			appLayout: appLayout{
				toolsHidden: true,
			},
			appTerminals: appTerminals{
				sessions: []*session{{name: "当前终端", host: "current"}},
			},
		}
		a.newConnection()
		tt := ui.NewTester(a.view, 1000, 760)
		tt.SetDark(dark)
		if !tt.HasText("当前终端") || !tt.Focused("名称输入") {
			t.Fatal("modal replaced the workspace or did not focus its first input", tt.Texts())
		}
		dialog, ok := tt.Find("新建连接对话框")
		save, found := tt.Find("保存连接")
		name, named := tt.Find("名称输入")
		if !ok || !found || !named || math.Abs(float64(dialog.X+dialog.W/2-500)) > 1 || math.Abs(float64(dialog.Y+dialog.H/2-380)) > 1 || name.Y < dialog.Y || save.Y+save.H > dialog.Y+dialog.H {
			t.Fatal("dialog is not centered or its footer escaped the window", dialog, save, name)
		}
		tt.Type("待保存")
		a.form.Password = "synthetic draft secret"
		tt.Frame()
		for range 14 {
			tt.Key(0, ui.KeyTab)
			if tt.Focused("工作台") || tt.Focused("授权中心") || tt.Focused("设置") || tt.Focused("锁定") || tt.Focused("关闭标签：当前终端") || tt.Focused("搜索连接") {
				t.Fatal("focus escaped to the terminal workspace")
			}
		}
		focused := ""
		for _, label := range tt.Texts() {
			if tt.Focused(label) {
				focused = label
			}
		}
		tt.Key(0, ui.KeyEscape)
		if !a.prompt.open || a.page != 0 || a.form.Password == "" {
			t.Fatal("Escape did not protect the draft", focused, a.page, a.prompt.open, a.form.Name, a.form.Password == "", a.connection.section)
		}
		tt.Key(0, ui.KeyEscape)
		if a.prompt.open || a.form.Name != "待保存" || a.form.Password == "" {
			t.Fatal("cancelling discard did not keep the draft")
		}
		if err := tt.Click("关闭新建连接"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("放弃并继续"); err != nil {
			t.Fatal(err)
		}
		if a.page != 1 || a.form.Password != "" || len(a.sessions) != 1 || !tt.HasText("当前终端") || tt.HasText("服务器地址输入") {
			t.Fatal("closing did not clear secrets and return to the same terminal")
		}
	}
}

func TestConnectionCloseFocusDoesNotConsumeEscapeBeforeDraftGuard(t *testing.T) {
	a := &app{ctx: context.Background(), online: true, page: 1, appConnections: appConnections{groups: map[string]*bool{}}, appLayout: appLayout{toolsHidden: true}}
	a.newConnection()
	tt := ui.NewTester(a.view, 1000, 760)
	tt.Type("未保存的服务器")
	a.form.Password = "synthetic draft secret"
	tt.Frame()
	for attempts := 0; attempts < 32 && !tt.Focused("关闭新建连接"); attempts++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused("关闭新建连接") {
		t.Fatal("keyboard navigation could not reach the modal close control")
	}
	tt.Key(0, ui.KeyEscape)
	if !a.prompt.open || a.prompt.title != "放弃未保存的连接？" || a.page != 0 || a.form.Password == "" {
		t.Fatal("focused close control swallowed Escape before protecting the draft")
	}
}

func TestConnectionModalAtomicSaveCannotBeDismissed(t *testing.T) {
	a := &app{ctx: context.Background(), online: true, page: 4, appConnections: appConnections{groups: map[string]*bool{}}, appLayout: appLayout{toolsHidden: true}}
	a.newConnection()
	a.form.Name, a.form.Password = "保存中", "synthetic draft secret"
	a.connection.phase = "save"
	tt := ui.NewTester(a.view, 1000, 760)
	for _, dismiss := range []func(){
		func() { tt.Key(0, ui.KeyEscape) },
		func() { tt.Click("关闭新建连接") },
		func() { tt.Press(10, 700); tt.Release(10, 700) },
	} {
		dismiss()
		if a.page != 0 || a.form.Password == "" || a.prompt.open || !tt.HasText("正在保存…") {
			t.Fatal("dismiss interrupted atomic encrypted save")
		}
	}
	a.connection.phase = ""
	a.cancelConnectionEditor()
	tt.Frame()
	if a.page != 4 || a.form.Password != "" || tt.HasText("服务器地址输入") {
		t.Fatal("close did not restore the underlying settings page")
	}
}

func TestConnectionPortAndReusableGroupsAreVisible(t *testing.T) {
	h := newConnectionFlowHarness(t)
	a := h.a
	a.connections = []vault.Summary{{ID: "a", Group: "生产"}, {ID: "b", Group: "测试"}, {ID: "c", Group: "生产"}}
	h.ui.Frame()
	host, ok := h.ui.Find("服务器地址输入")
	if !ok {
		t.Fatal("missing address")
	}
	port, ok := h.ui.Find("端口输入")
	if !ok || port.Y != host.Y || port.X <= host.X || a.port != "22" {
		t.Fatal("port must be visible beside host with default 22", host, port)
	}
	if h.ui.HasText("保险库主密码输入") || h.ui.HasText("端口与分组") {
		t.Fatal("redundant unlock or collapsed essentials")
	}
	h.click("分组输入")
	h.click("分组：生产")
	if a.form.Group != "生产" {
		t.Fatal("existing group was not selected", a.form.Group)
	}
	h.input("分组", "新的分组")
	h.click("分组：新建分组「新的分组」")
	if a.form.Group != "新的分组" {
		t.Fatal("new group not retained")
	}
	h.click("分组输入")
	h.click("分组：未分组")
	if a.form.Group != "" || len(a.connectionGroups()) != 2 {
		t.Fatal("group clear or dedup failed")
	}
}

func TestUnlockedSessionSavesWithoutPasswordAndCannotApproveOtherRequests(t *testing.T) {
	h := newConnectionFlowHarness(t)
	h.fillTarget()
	h.input("服务器密码", h.fixture.Profile().Password)
	h.ui.Frame()
	h.saveOnly()
	id := h.a.connections[0].ID
	// An unrelated external request must not inherit the desktop session.
	other := h.fixture.Profile()
	other.ID = "unrelated"
	if err := h.a.client.SaveConnection(h.ctx, vault.ProfileChange{Profile: other}, h.server.OwnerVault()); err != nil {
		t.Fatal(err)
	}
	pending, _, err := h.a.client.Request(h.ctx, approval.Operation{Host: other.ID, Kind: "exec", Command: "printf external", Client: "desktop spoof"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	h.a.selected = id
	h.a.editConnection()
	h.ui.Frame()
	h.wait(func() bool { return h.a.connection.notes != nil && !h.a.connection.notes.loading })
	if h.a.connection.notes == nil {
		t.Fatal("connection notes did not start")
	}
	if h.a.connection.notes.loadError != "" {
		t.Fatal("connection notes failed to load", h.a.connection.notes.loadError)
	}
	h.input("名称", "修改后")
	h.click("保存连接")
	h.wait(func() bool { return h.a.page == 1 || h.a.connection.phase == "" })
	if h.a.page != 1 || h.stored(id).Name != "修改后" || h.a.ownerPass != "" || h.a.pass != "" {
		t.Fatal("session reuse failed or retained master input")
	}
	state, err := h.a.client.Call(h.ctx, broker.Message{Action: "status", ID: pending.ID})
	if err != nil || state.Request == nil || state.Request.Status != "pending" {
		t.Fatal("external request was approved", err, state.Request)
	}
	owner, err := h.a.unlockedOwner()
	if err != nil {
		t.Fatal(err)
	}
	h.a.lock()
	if _, err = h.a.unlockedOwner(); err == nil {
		t.Fatal("locked UI returned signing session")
	}
	if _, err = owner.Proof([]byte("after-lock")); err == nil {
		t.Fatal("old signing key survived lock")
	}
	h.server.Close()
}

func TestEveryTabContainsCloseAndClosingInactivePreservesSelection(t *testing.T) {
	a := &app{ctx: context.Background(), online: true, appConnections: appConnections{selected: "sidebar-only"}, appEditor: appEditor{edit: &editor.State{Buffer: editor.NewBuffer("")}}, appTerminals: appTerminals{sessions: []*session{{name: "生产", host: "prod"}, {name: "测试", host: "test"}, {name: "开发", host: "dev"}}, active: 1}}
	tt := ui.NewTester(a.workspaceHeader, 900, 450)
	for _, name := range []string{"生产", "测试", "开发"} {
		tab, ok := tt.Find(name)
		if !ok {
			t.Fatal("missing tab", name)
		}
		close, ok := tt.Find("关闭标签：" + name)
		rightInset := tab.X + tab.W - (close.X + close.W)
		if !ok || close.X <= tab.X || rightInset < -.1 || rightInset > .1 || close.Y != tab.Y || close.H != tab.H || close.W < 24 || close.H < 24 {
			t.Fatal("close target is outside the tab surface", name, tab, close)
		}
	}
	if err := tt.Click("测试"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	if a.sessions[a.active].host != "dev" {
		t.Fatal("keyboard tab navigation failed")
	}
	tt.Key(0, ui.KeyLeft)
	// Updating live server data while a button is pressed must not recreate
	// the tab and lose the release event.
	r, _ := tt.Find("关闭标签：生产")
	tt.Press(r.X+r.W/2, r.Y+r.H/2)
	a.sessions[0].monitorStatus = "刚刚更新"
	tt.Frame()
	tt.Release(r.X+r.W/2, r.Y+r.H/2)
	if len(a.sessions) != 2 || a.sessions[a.active].host != "test" || a.selected != "sidebar-only" {
		t.Fatal("closing inactive tab changed active session")
	}
	if err := tt.Click("开发"); err != nil {
		t.Fatal(err)
	}
	if a.sessions[a.active].host != "dev" || a.selected != "sidebar-only" {
		t.Fatal("tab selection failed")
	}
	if err := tt.Click("关闭标签：开发"); err != nil {
		t.Fatal(err)
	}
	if len(a.sessions) != 1 || a.selected != "sidebar-only" {
		t.Fatal("active close did not choose remaining tab")
	}
	windows := fakeEditorFactory(a)
	a.installEditor(localEndpoint, "/tmp/example.txt", "", "")
	a.edit.Insert("unsaved")
	tt.Frame()
	if err := tt.Click("关闭标签：测试"); err != nil {
		t.Fatal(err)
	}
	if a.editShown || len(a.sessions) != 0 || a.editPath == "" || len(*windows) != 1 || (*windows)[0].hidden != 0 {
		t.Fatal("terminal close affected the standalone editor")
	}
	ed := ui.NewTester(a.editorWindowView, 900, 600)
	if err := ed.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	if !a.prompt.open || a.editPath == "" {
		t.Fatal("modified editor closed without confirmation")
	}
	if err := ed.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if a.prompt.open || a.editPath == "" || a.edit.Buffer.String() != "unsaved" || len(a.sessions) != 0 || (*windows)[0].hidden != 0 {
		t.Fatal("canceling editor close lost the document or changed terminal state")
	}
}
