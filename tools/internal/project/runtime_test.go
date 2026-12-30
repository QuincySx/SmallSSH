package project

import (
	"slices"
	"strings"
	"testing"

	"sshclient/internal/model/proxyconfig"
)

func TestProxyCoreBuildTags(t *testing.T) {
	for _, tc := range []struct {
		extra string
		core  bool
	}{
		{"preview_qa", proxyconfig.CoreAvailable},
		{"with_proxy_core,preview_qa", true},
		{"with_proxy_core with_quic,preview_qa", true},
	} {
		t.Run(tc.extra, func(t *testing.T) {
			tags := strings.Split(Tags(tc.extra), ",")
			if !slices.Contains(tags, "preview_qa") {
				t.Fatalf("lost additional tag in %v", tags)
			}
			for _, tag := range []string{"with_proxy_core", "with_utls", "with_quic"} {
				if slices.Contains(tags, tag) != tc.core {
					t.Errorf("core enabled = %v, got tags %v", tc.core, tags)
				}
			}
			slices.Sort(tags)
			if len(slices.Compact(tags)) != len(tags) {
				t.Errorf("duplicate tags for %q", tc.extra)
			}
		})
	}
}
