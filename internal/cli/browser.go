// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"net/url"
	"os/exec"
	"strings"
)

// hasDisplay says a browser opened here would be in front of the person.
// Over SSH it would open on the far machine's screen, or nowhere; on Linux
// and the BSDs only with X11 or Wayland.
func hasDisplay(goos string, getenv func(string) string) bool {
	if getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != "" {
		return false
	}
	switch goos {
	case "darwin", "windows":
		return true
	}
	return getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
}

// sameSite says link is a page of the server, so that a server's answer
// cannot make the CLI open anything else.
func sameSite(link, server string) bool {
	l, err := url.Parse(link)
	if err != nil {
		return false
	}
	s, err := url.Parse(server)
	if err != nil {
		return false
	}
	return l.Scheme == s.Scheme && strings.EqualFold(l.Host, s.Host)
}

// openURL opens a page in the person's browser and does not wait for it.
func openURL(goos, link string) error {
	var cmd *exec.Cmd
	switch goos {
	case "darwin":
		cmd = exec.Command("open", link)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", link)
	default:
		cmd = exec.Command("xdg-open", link)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
