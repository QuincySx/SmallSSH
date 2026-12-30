package project

import (
	"slices"
	"strings"
	"unicode"
)

// ProxyTransportTags leaves out with_grpc: sing-box then carries VLESS gRPC over its
// own HTTP/2 transport (v2raygrpclite) instead of google.golang.org/grpc.
const ProxyTransportTags = "with_utls,with_quic"
const RuntimeLinkFlags = "-checklinkname=0"
const ReleaseLinkFlags = "-s -w " + RuntimeLinkFlags

func Tags(extra string) string {
	// A caller can select the core before the tools package or in test/check's
	// additional tags. Both paths must enable the same upstream transports.
	tags := strings.FieldsFunc(RuntimeTags+","+extra, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
	if slices.Contains(tags, "with_proxy_core") {
		tags = append(tags, strings.Split(ProxyTransportTags, ",")...)
	}
	var unique []string
	for _, tag := range tags {
		if !slices.Contains(unique, tag) {
			unique = append(unique, tag)
		}
	}
	return strings.Join(unique, ",")
}

// MyGo preserves GOFLAGS tags but appends its own linker flags, so its explicit
// MYGO_LDFLAGS extension is needed as well. All task paths use the same features.
func RuntimeEnv(base []string) []string {
	result := make([]string, 0, len(base)+2)
	for _, entry := range base {
		if !strings.HasPrefix(entry, "GOFLAGS=") && !strings.HasPrefix(entry, "MYGO_LDFLAGS=") {
			result = append(result, entry)
		}
	}
	return append(result, "GOFLAGS=-tags="+RuntimeTags, "MYGO_LDFLAGS="+RuntimeLinkFlags)
}
