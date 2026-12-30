package tasks

import (
	"slices"
	"strings"
	"testing"
)

func TestPipelineTestBuildTagsEnablesFastKDFOnlyForInProcessTests(t *testing.T) {
	t.Setenv("SSH_CLIENT_TEST_DAEMON", "")
	t.Setenv("SSH_CLIENT_TEST_CLI", "")

	hasTag := func(tags, want string) bool {
		return slices.Contains(strings.Split(tags, ","), want)
	}

	p := &pipeline{}
	got, err := p.testBuildTags()
	if err != nil || !hasTag(got, "test_fast_kdf") {
		t.Fatalf("expected default test tags to include test_fast_kdf, got %q err=%v", got, err)
	}
	pProd := &pipeline{prodKDF: true}
	got, err = pProd.testBuildTags()
	if err != nil || hasTag(got, "test_fast_kdf") {
		t.Fatalf("prodKDF must not enable test_fast_kdf, got %q err=%v", got, err)
	}
	if _, err := (&pipeline{prodKDF: true, tags: "test_fast_kdf"}).testBuildTags(); err == nil {
		t.Fatal("accepted conflicting -prod-kdf and -tags test_fast_kdf")
	}
	if _, err := (&pipeline{tags: "service_integration,test_fast_kdf"}).testBuildTags(); err == nil {
		t.Fatal("accepted conflicting service_integration and test_fast_kdf")
	}
	for _, extra := range []string{"service_integration", "preview_qa", "with_proxy_core,service_integration"} {
		pExt := &pipeline{tags: extra}
		got, err = pExt.testBuildTags()
		if err != nil || hasTag(got, "test_fast_kdf") {
			t.Fatalf("tags=%q must keep production KDF, got %q err=%v", extra, got, err)
		}
	}
	t.Setenv("SSH_CLIENT_TEST_DAEMON", "/tmp/smallsshd")
	got, err = (&pipeline{}).testBuildTags()
	if err != nil || hasTag(got, "test_fast_kdf") {
		t.Fatalf("SSH_CLIENT_TEST_DAEMON must keep production KDF, got %q err=%v", got, err)
	}
}

func TestForbidFastTestKDFBuildRejectsGOFLAGS(t *testing.T) {
	t.Setenv("GOFLAGS", "")
	if err := forbidFastTestKDFBuild(); err != nil {
		t.Fatalf("clean GOFLAGS rejected: %v", err)
	}
	t.Setenv("GOFLAGS", "-tags=with_proxy_core,test_fast_kdf")
	if err := forbidFastTestKDFBuild(); err == nil {
		t.Fatal("accepted GOFLAGS containing test_fast_kdf")
	}
}
