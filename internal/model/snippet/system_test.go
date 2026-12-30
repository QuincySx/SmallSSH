package snippet

import "testing"

func TestVersionedTemplatesPreferSpecificOSAndNumericVersion(t *testing.T) {
	c := Command{ID: "start", Name: "start", Body: "fallback", Variants: []Variant{
		{OS: "ubuntu", Version: "22", Body: "major"}, {OS: "ubuntu", Version: "22.04", Body: "release"},
		{OS: "ubuntu", Body: "ubuntu"}, {OS: OSDebian, Body: "family"}, {OS: "debian-linux", Version: "12", Body: "debian"},
	}}
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, id, version, want string }{
		{"", "ubuntu", "22.04.5", "release"}, {"", "ubuntu", "22.040", "major"}, {"Ubuntu 24.04 LTS", "", "", "ubuntu"},
		{"Debian GNU/Linux 12", "debian", "12", "debian"}, {"Debian GNU/Linux 11", "debian", "11", "family"},
		{"Fedora Linux 41", "", "", "fallback"}, {"", "", "", "fallback"},
	} {
		key := ChooseSystem(c, DetectedSystem(tc.name, tc.id, tc.version))
		if body, _ := BodyFor(c, key); body != tc.want {
			t.Fatalf("%+v matched %q => %q", tc, key, body)
		}
	}
	c.Body = ""
	if ChooseSystem(c, "fedora@41") != "" {
		t.Fatal("unmatched template selected")
	}
	c.Variants = append(c.Variants, c.Variants[0])
	if Validate(c) == nil {
		t.Fatal("duplicate version accepted")
	}
}

func TestCaptureSetOnlyUsesEditableActiveParameters(t *testing.T) {
	c := Command{Body: "echo $2 $3 $4 $5", Args: []Arg{{Type: TypeInt}, {Name: "label"}, {SkipPrompt: true, Preset: "fixed"}, {NoHistory: true}, {Type: TypeInt}}}
	values := []string{"", "", "fixed", "private", " 3 "}
	g, err := CaptureSet(c, OSDefault, values)
	if err != nil || len(g.Values) != 2 || g.Values[4] != "3" {
		t.Fatal(g, err)
	}
	if v, ok := g.Values[1]; !ok || v != "" {
		t.Fatal("explicit empty input lost")
	}
	if _, err := Render(c, OSDefault, values); err != nil {
		t.Fatal("unused integer should not prevent sending", err)
	}
}
