package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/monitor"
	"sshclient/internal/model/snippet"
)

func TestSavedParametersAloneDoNotGateDeparture(t *testing.T) {
	a := &app{online: true, page: 1}
	command := snippet.Command{Body: "echo $1 $2", Args: []snippet.Arg{{Preset: "base"}, {NoHistory: true}}, Variants: []snippet.Variant{{OS: "ubuntu", Body: "echo other"}}}
	state := &snippetRunState{command: command, system: snippet.OSDefault}
	a.fillSnippetValues(state)
	state.sets = []snippet.ParameterSet{{Name: "saved", Values: map[int]string{0: "example"}}}
	a.snippetRun = state
	view := ui.NewTester(a.snippetRunDialog, 720, 600)
	for _, control := range []string{"选择参数组", "saved"} {
		if err := view.Click(control); err != nil {
			t.Fatal(err)
		}
	}
	if state.values[0] != "example" || len(a.unsavedWork()) != 0 {
		t.Fatal("using a saved set alone must not add a departure prompt", state.values, a.unsavedWork())
	}
	a.switchSnippetVariant(state, "ubuntu", true)
	if len(a.unsavedWork()) != 0 {
		t.Fatal("switching away from a saved set made it dirty")
	}
	a.switchSnippetVariant(state, snippet.OSDefault, true)
	state.values[1] = "private draft"
	a.switchSnippetVariant(state, "ubuntu", true)
	if len(a.unsavedWork()) != 1 {
		t.Fatal("a private input not stored with the set lost its draft protection")
	}
}

func TestLateSystemDoesNotReplaceCommandPreview(t *testing.T) {
	for _, edit := range []bool{false, true} {
		a := &app{}
		s := &session{host: "web", name: "Web"}
		c := snippet.Command{Body: "echo $1", Args: []snippet.Arg{{Type: snippet.TypeText, Preset: "preset"}}, Variants: []snippet.Variant{{OS: "ubuntu", Body: "echo ubuntu"}}}
		state := &snippetRunState{target: s, system: snippet.OSDefault, command: c}
		a.fillSnippetValues(state)
		a.snippetRun = state
		view := ui.NewTester(a.snippetRunDialog, 620, 590)
		want := "preset"
		if edit {
			state.values[0], want = "draft", "draft"
			view.Frame()
		}
		s.stats = &monitor.Stats{Inventory: &monitor.Inventory{OSID: "ubuntu"}}
		view.Frame()
		if state.system != snippet.OSDefault || len(state.values) != 1 || state.values[0] != want || !view.HasText("echo "+want) {
			t.Fatal("inventory replaced a visible preview", state.system, state.values, view.Texts())
		}
		state.selectedSet = "saved"
		if err := view.Click("改用 Ubuntu 模板"); err != nil {
			t.Fatal(err, view.Texts())
		}
		if !view.HasText("echo ubuntu") || state.system != "ubuntu" || state.hasDraft() != edit {
			t.Fatal("variant change lost a pending draft", state.system, state.drafts)
		}
		a.switchSnippetVariant(state, snippet.OSDefault, true)
		if state.values[0] != want || state.selectedSet != "saved" {
			t.Fatal("variant draft was not restored")
		}
		a.selectSnippetTarget(state, &session{host: "other"})
		if state.values[0] != "preset" || state.selectedSet != "" || len(state.drafts) != 0 {
			t.Fatal("switched target inherited another server's draft")
		}
	}
}
