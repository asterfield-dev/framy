// SPDX-License-Identifier: Apache-2.0

package auth

import "strings"

// describeAgent names the browser and the system of a User-Agent for the
// list of sessions in the settings: ("Firefox", "macOS"), ("Safari",
// "iPhone"). Names only, the same in every language, and "" for what it
// cannot tell; the User-Agent itself is not kept.
func describeAgent(ua string) (browser, system string) {
	for _, b := range browsers {
		if strings.Contains(ua, b.token) {
			browser = b.name
			break
		}
	}
	// Safari is the last word of almost every User-Agent; only a Version/
	// beside it, with no other browser named before, is Safari itself.
	if browser == "Safari" && !strings.Contains(ua, "Version/") {
		browser = ""
	}
	for _, s := range systems {
		if strings.Contains(ua, s.token) {
			system = s.name
			break
		}
	}
	return browser, system
}

type uaName struct{ token, name string }

// browsers in the order to test them: each names the ones after it too.
var browsers = []uaName{
	{"Edg/", "Edge"},
	{"EdgA/", "Edge"},
	{"EdgiOS/", "Edge"},
	{"OPR/", "Opera"},
	{"YaBrowser/", "Yandex Browser"},
	{"SamsungBrowser/", "Samsung Internet"},
	{"Firefox/", "Firefox"},
	{"FxiOS/", "Firefox"},
	{"CriOS/", "Chrome"},
	{"Chrome/", "Chrome"},
	{"Safari/", "Safari"},
}

var systems = []uaName{
	{"iPhone", "iPhone"},
	{"iPad", "iPad"},
	{"Android", "Android"},
	{"CrOS", "ChromeOS"},
	{"Mac OS X", "macOS"},
	{"Macintosh", "macOS"},
	{"Windows", "Windows"},
	{"Linux", "Linux"},
}
