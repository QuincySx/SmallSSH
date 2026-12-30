//go:build !with_proxy_core

package proxyconfig

// CoreAvailable reports whether this build includes the embedded proxy runtime.
const CoreAvailable = false
