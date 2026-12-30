package desktop

import (
	"sshclient/internal/core/approval"
	"sshclient/internal/model/connectcfg"
)

// fileTarget captures the identity observed when opening a directory or
// choosing a destination. A saved connection ID alone can be edited in place.
type fileTarget struct {
	host, endpoint, fingerprint string
	route                       connectcfg.RouteSelection
}

func (a *app) fileTarget(host string, route connectcfg.RouteSelection, browser *directoryBrowser) fileTarget {
	if browser != nil && browser.target.host == host {
		return browser.target
	}
	target := fileTarget{host: host, route: route}
	for _, profile := range a.connections {
		if profile.ID == host {
			target.endpoint = profile.User + "@" + targetID(profile.Host, profile.Port)
			target.fingerprint = profile.Fingerprint
			break
		}
	}
	return target
}

func fileTargetFromOperation(op approval.Operation) fileTarget {
	return fileTarget{host: op.Host, endpoint: op.Endpoint, fingerprint: op.HostFingerprint, route: op.Route}
}

func (t fileTarget) bind(op approval.Operation) approval.Operation {
	op.Host, op.Endpoint, op.HostFingerprint, op.Route = t.host, t.endpoint, t.fingerprint, t.route
	return op
}

func (t fileTarget) matches(observed fileTarget) bool {
	return t.host == "" || observed.host == "" || (t.host == observed.host && t.route == observed.route &&
		(t.endpoint == "" || observed.endpoint == "" || t.endpoint == observed.endpoint) &&
		(t.fingerprint == "" || observed.fingerprint == "" || t.fingerprint == observed.fingerprint))
}
