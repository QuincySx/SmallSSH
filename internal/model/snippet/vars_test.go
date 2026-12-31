package snippet

import "testing"

func TestResolveVariablesHierarchyAndOverrides(t *testing.T) {
	body := "cd {{app_dir}} && systemctl restart {{service}} # host={{host}} env={{env}}"
	names := NamedVariables(body)
	if len(names) != 4 || names[0] != "app_dir" || names[1] != "service" || names[2] != "host" || names[3] != "env" {
		t.Fatalf("unexpected variable names: %v", names)
	}
	builtIn := map[string]string{"host": "10.0.0.5"}
	global := map[string]string{"app_dir": "/opt/app", "env": "dev", "service": "web"}
	group := map[string]string{"env": "staging", "app_dir": "/srv/staging"}
	host := map[string]string{"env": "prod"}
	override := map[string]string{"service": "api"}

	resolved, rendered, missing := ResolveVariables(body, builtIn, global, group, host, override)
	if missing {
		t.Fatal("expected all variables to resolve")
	}
	want := "cd /srv/staging && systemctl restart api # host=10.0.0.5 env=prod"
	if rendered != want {
		t.Fatalf("rendered = %q, want %q", rendered, want)
	}
	scopes := map[string]VariableScope{}
	for _, r := range resolved {
		scopes[r.Name] = r.Scope
	}
	if scopes["app_dir"] != ScopeGroup || scopes["service"] != ScopeOverride || scopes["host"] != ScopeBuiltIn || scopes["env"] != ScopeHost {
		t.Fatalf("unexpected scopes: %+v", scopes)
	}

	// Unresolved variable must be flagged.
	_, _, missing2 := ResolveVariables("echo {{unknown_var}}", nil, nil, nil, nil, nil)
	if !missing2 {
		t.Fatal("expected missing=true for unresolved variable")
	}
}
