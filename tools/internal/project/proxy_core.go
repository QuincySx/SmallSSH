//go:build with_proxy_core

package project

const (
	RuntimeTags   = "with_proxy_core," + ProxyTransportTags
	BundleDir     = "build/with_proxy_core"
	ArchiveSuffix = "-proxy-core"
)
