package vault

import (
	"path/filepath"
	"testing"

	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/snippet"
)

func TestBackupExportOpenAndRestorePlan(t *testing.T) {
	file := filepath.Join(t.TempDir(), "vault.json")
	masterPass := []byte("synthetic master vault password")
	backupPass := []byte("synthetic backup secret password")

	sess, err := New(masterPass)
	if err != nil {
		t.Fatal(err)
	}
	p1 := Profile{ID: "srv-1", Name: "Web 1", Host: "10.0.0.1", Port: 22, User: "root", Auth: "password", Password: "synthetic-password-1"}
	p2 := Profile{ID: "srv-2", Name: "DB 1", Host: "10.0.0.2", Port: 22, User: "db", Auth: "password", Password: "synthetic-password-2"}
	if err := sess.SaveProfile(file, p1); err != nil {
		t.Fatal(err)
	}
	if err := sess.SaveProfile(file, p2); err != nil {
		t.Fatal(err)
	}
	cmd := snippet.Command{ID: "cmd-1", Name: "Disk", Group: "Ops", Body: "df -h"}
	if err := sess.SaveSnippet(file, cmd, false); err != nil {
		t.Fatal(err)
	}
	if err := sess.SaveServerNote(file, "srv-1", ServerNote{Manual: "primary web"}); err != nil {
		t.Fatal(err)
	}
	sess.Close()

	blob, err := ExportBackup(file, masterPass, backupPass)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBackup(blob, []byte("wrong backup password 123")); err == nil {
		t.Fatal("expected wrong backup password to fail")
	}
	data, err := OpenBackup(blob, backupPass)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Profiles) != 2 || len(data.Snippets) != 1 || data.Notes["srv-1"].Manual != "primary web" {
		t.Fatalf("unexpected decrypted backup data: %+v", data)
	}

	// Skip-conflicts mode preserves existing srv-1 and imports srv-2 + snippet.
	planSkip := PlanBackupRestore(data, []Summary{{ID: "srv-1"}}, nil, nil, false)
	if planSkip.NewProfiles != 1 || planSkip.ConflictProfiles != 1 || len(planSkip.Profiles) != 1 || planSkip.Profiles[0].ID != "srv-2" {
		t.Fatalf("unexpected skip plan: %+v", planSkip)
	}
	// Overwrite mode includes both profiles and srv-1 note.
	planOverwrite := PlanBackupRestore(data, []Summary{{ID: "srv-1"}}, nil, nil, true)
	if planOverwrite.NewProfiles != 1 || planOverwrite.ConflictProfiles != 1 || len(planOverwrite.Profiles) != 2 || planOverwrite.NotesCount != 1 {
		t.Fatalf("unexpected overwrite plan: %+v", planOverwrite)
	}
}

func TestPlanBackupRestoreJointTopoSortProfileRouteDependencies(t *testing.T) {
	// Profile B -> SavedRoute R -> Profile A (jump host).
	// Joint topological sort must emit A, then R, then B.
	data := BackupData{
		Version: BackupVersion,
		Routes: []SavedRoute{
			{ID: "route-via-a", Name: "Via A", Relay: "prof-a"},
		},
		Profiles: []Profile{
			{ID: "prof-b", Name: "Target B", Host: "10.0.0.2", Port: 22, User: "root", Auth: "password", Network: connectcfg.Network{RouteID: "route-via-a"}},
			{ID: "prof-a", Name: "Jump A", Host: "10.0.0.1", Port: 22, User: "root", Auth: "password"},
		},
	}
	plan := PlanBackupRestore(data, nil, nil, nil, true)
	if len(plan.Steps) != 3 {
		t.Fatalf("expected 3 restore steps, got %d", len(plan.Steps))
	}
	if plan.Steps[0].Profile == nil || plan.Steps[0].Profile.ID != "prof-a" {
		t.Fatalf("step 0 should be prof-a, got %+v", plan.Steps[0])
	}
	if plan.Steps[1].Route == nil || plan.Steps[1].Route.ID != "route-via-a" {
		t.Fatalf("step 1 should be route-via-a, got %+v", plan.Steps[1])
	}
	if plan.Steps[2].Profile == nil || plan.Steps[2].Profile.ID != "prof-b" {
		t.Fatalf("step 2 should be prof-b, got %+v", plan.Steps[2])
	}
}
