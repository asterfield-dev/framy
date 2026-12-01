// SPDX-License-Identifier: Apache-2.0
package client

import (
	"strconv"
	"strings"
)

// version is a semantic version of framy, "0.1.0-alpha.12" or
// "v0.1.0-alpha.12"; build metadata after "+" is ignored.
type version struct {
	core [3]int
	pre  []string
}

func parseVersion(s string) (version, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var v version
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return version{}, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" {
			return version{}, false
		}
		v.core[i] = n
	}
	if hasPre {
		if pre == "" {
			return version{}, false
		}
		v.pre = strings.Split(pre, ".")
		for _, id := range v.pre {
			if id == "" {
				return version{}, false
			}
		}
	}
	return v, true
}

// CompareVersions orders two versions as semantic versioning does, so
// 0.1.0-alpha.9 < 0.1.0-alpha.12 < 0.1.0-rc.1 < 0.1.0. ok is false when
// either is not a version (a development build, "dev").
func CompareVersions(a, b string) (cmp int, ok bool) {
	va, okA := parseVersion(a)
	vb, okB := parseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range va.core {
		if c := compareInt(va.core[i], vb.core[i]); c != 0 {
			return c, true
		}
	}
	// A pre-release is older than its release.
	switch {
	case len(va.pre) == 0 && len(vb.pre) == 0:
		return 0, true
	case len(va.pre) == 0:
		return 1, true
	case len(vb.pre) == 0:
		return -1, true
	}
	for i := 0; i < len(va.pre) && i < len(vb.pre); i++ {
		if c := comparePre(va.pre[i], vb.pre[i]); c != 0 {
			return c, true
		}
	}
	return compareInt(len(va.pre), len(vb.pre)), true
}

// IsVersion says v is a released version rather than a development build.
func IsVersion(v string) bool {
	_, ok := parseVersion(v)
	return ok
}

func comparePre(a, b string) int {
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	switch {
	case errA == nil && errB == nil:
		return compareInt(na, nb)
	case errA == nil:
		return -1 // numeric identifiers sort before alphanumeric ones
	case errB == nil:
		return 1
	}
	return strings.Compare(a, b)
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
