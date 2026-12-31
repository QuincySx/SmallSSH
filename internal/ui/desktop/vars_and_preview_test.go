package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/snippet"
	"sshclient/internal/ui/desktop/components"
)

func TestTemplateVariablesHierarchyPersistenceAndDialog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	a := &app{
		dir:    dir,
		online: true,
		appConnections: appConnections{
			connections: []vault.Summary{
				{ID: "srv-prod", Name: "Prod Web", Group: "Production", Host: "10.0.1.5", Port: 22, User: "deploy"},
			},
		},
	}
	a.templateVars = templateVariablesStore{
		Version: 1,
		Global:  map[string]string{"app_dir": "/opt/app", "env": "dev"},
		Groups:  map[string]map[string]string{"Production": {"env": "prod-group"}},
		Hosts:   map[string]map[string]string{"srv-prod": {"env": "prod-host"}},
	}
	if err := a.saveTemplateVariables(); err != nil {
		t.Fatal(err)
	}

	b := &app{dir: dir, appConnections: appConnections{connections: a.connections}}
	b.loadTemplateVariables()
	s := &session{host: "srv-prod", name: "Prod Web"}
	resolved, rendered, missing := b.resolveSnippetVariables(s, "cd {{app_dir}} && echo {{env}} {{host}} {{override}}", map[string]string{"override": "ok"})
	if missing {
		t.Fatal("expected all variables resolved")
	}
	if rendered != "cd /opt/app && echo prod-host 10.0.1.5 ok" {
		t.Fatalf("unexpected rendered command: %q", rendered)
	}
	if len(resolved) != 4 || resolved[0].Scope != snippet.ScopeGlobal || resolved[1].Scope != snippet.ScopeHost || resolved[2].Scope != snippet.ScopeBuiltIn || resolved[3].Scope != snippet.ScopeOverride {
		t.Fatalf("unexpected resolved scopes: %+v", resolved)
	}

	a.openTemplateVarsDialog()
	tt := ui.NewTester(func(c *ui.Context) {
		components.ApplyTheme(c, false)
		a.promptForHost(c, dialogHostMain)
	}, 820, 640)
	if !tt.HasText("命令模板变量") || !tt.HasText("{{app_dir}}") {
		t.Fatal("template variables dialog did not render saved variables")
	}
}

func TestDetectEditorLanguageAndImagePreview(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{"nginx.conf", "server {}\n"},
		{"my-script", "#!/usr/bin/env python3\nprint(1)\n"},
		{"payload", `{"ok": true}`},
		{"app.service", "[Unit]\nDescription=Test\n"},
	}
	for _, tc := range cases {
		if got := detectEditorLanguage(tc.name, []byte(tc.data)); got == nil {
			t.Errorf("detectEditorLanguage(%q) returned nil", tc.name)
		}
	}

	// Generate a tiny PNG and verify decode + UI rendering.
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	img.Set(0, 0, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	preview, err := decodeEditorImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if preview.width != 16 || preview.height != 12 || preview.format != "PNG" {
		t.Fatalf("unexpected decoded image metadata: %+v", preview)
	}

	pngFile := filepath.Join(t.TempDir(), "sample.png")
	if err := os.WriteFile(pngFile, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	a := &app{online: true}
	a.editPath = pngFile
	a.editLocal = true
	a.editImage = preview
	tt := ui.NewTester(func(c *ui.Context) {
		components.ApplyTheme(c, false)
		ui.Column(c).Fill().Children(func() { a.editorStage(c) })
	}, 800, 500)
	if _, ok := tt.Find("图片预览视图"); !ok {
		t.Fatal("image preview did not render in editorStage")
	}
	if !tt.HasText("PNG · 16 × 12") {
		t.Fatal("image dimensions header missing")
	}
}

func TestRenderSnippetWithVarsPreventsBidirectionalDoubleExpansion(t *testing.T) {
	a := &app{
		online: true,
		templateVars: templateVariablesStore{
			Version: 1,
			Global:  map[string]string{"tag": "v1-$1-${1}"},
		},
	}
	s := &session{host: "h1", name: "Host"}
	cmd := snippet.Command{
		Name: "Deploy",
		Body: "echo {{tag}} $1",
		Args: []snippet.Arg{{Name: "msg"}},
	}
	_, rendered, err := a.renderSnippetWithVars(s, cmd, snippet.OSDefault, []string{"{{tag}}"}, nil)
	if err != nil {
		t.Fatalf("renderSnippetWithVars error: %v", err)
	}
	want := "echo v1-$1-${1} {{tag}}"
	if rendered != want {
		t.Fatalf("renderSnippetWithVars double-expanded: got %q, want %q", rendered, want)
	}
}
