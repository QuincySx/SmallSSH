package snippet

import (
	"regexp"
	"strings"
)

// Old templates used package-manager families. A distribution can now have
// its own templates while still inheriting those family-wide defaults.
var distributions = []struct{ key, family, id, display string }{
	{"ubuntu", OSDebian, "ubuntu", "ubuntu"},
	{"debian-linux", OSDebian, "debian", "debian"},
	{"linuxmint", OSDebian, "linuxmint", "linux mint"},
	{"rhel", OSRedHat, "rhel", "red hat"},
	{"fedora", OSRedHat, "fedora", "fedora"},
	{"centos", OSRedHat, "centos", "centos"},
	{"rocky", OSRedHat, "rocky", "rocky"},
	{"almalinux", OSRedHat, "almalinux", "alma"},
	{"amzn", OSRedHat, "amzn", "amazon linux"},
	{"opensuse-leap", OSSUSE, "opensuse-leap", "opensuse leap"},
	{"sles", OSSUSE, "sles", "suse linux enterprise"},
}

var numericVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
var displayVersion = regexp.MustCompile(`\b[vV]?([0-9]+(?:\.[0-9]+)*)\b`)

func systemKey(os, version string) string {
	if version == "" {
		return os
	}
	return os + "@" + version
}

func ValidSystemKey(key string) bool {
	os, version, qualified := strings.Cut(key, "@")
	return knownSystem(os) && (!qualified || (len(version) <= 32 && numericVersion.MatchString(version)))
}

func DetectedSystem(name, id, version string) string {
	os := SystemFor(name)
	name = strings.ToLower(name)
	for _, d := range distributions {
		if (id != "" && id == d.id) || (id == "" && strings.Contains(name, d.display)) {
			os = d.key
			break
		}
	}
	if os == "" && knownSystem(id) {
		os = id
	}
	if os == "" {
		return ""
	}
	if version == "" {
		if m := displayVersion.FindStringSubmatch(name); m != nil {
			version = m[1]
		}
	}
	if len(version) > 32 || !numericVersion.MatchString(version) {
		version = ""
	}
	return systemKey(os, version)
}

// Try progressively shorter numeric versions, then the unversioned template.
// A match for 2.1 never includes 2.10. Distribution rules precede family rules.
func ChooseSystem(command Command, detected string) string {
	os, version, _ := strings.Cut(detected, "@")
	family := ""
	for _, d := range distributions {
		if d.key == os {
			family = d.family
			break
		}
	}
	for _, candidate := range []string{os, family} {
		if candidate == "" {
			continue
		}
		for v := version; ; {
			for _, rule := range command.Variants {
				if rule.OS == candidate && rule.Version == v && strings.TrimSpace(rule.Body) != "" {
					return systemKey(candidate, v)
				}
			}
			if v == "" {
				break
			}
			if i := strings.LastIndexByte(v, '.'); i >= 0 {
				v = v[:i]
			} else {
				v = ""
			}
		}
	}
	if strings.TrimSpace(command.Body) != "" {
		return OSDefault
	}
	return ""
}
