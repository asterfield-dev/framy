// SPDX-License-Identifier: Apache-2.0

package web

import (
	"html"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/i18n"
)

const testSite = "https://framy.example"

// agentSite is a Server with the generated app on it, for a site at origin.
func agentSite(t *testing.T, origin string) *site {
	t.Helper()
	var opts []AppOption
	if origin != "" {
		opts = append(opts, WithSite(origin))
	}
	app, err := NewApp(opts...)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{R2Endpoint: testR2, CSPExtra: app.CSP()})
	if err != nil {
		t.Fatal(err)
	}
	app.Mount(srv)
	return &site{Server: srv}
}

// The page of /agents is served as the site's pages are: the policy of the
// pages with no inline script or style of its own, a revalidated cache and
// the prompt of the button with the configured address in it.
func TestAgentsPage(t *testing.T) {
	s := agentSite(t, testSite)
	rr := s.get(t, "/agents")
	body := rr.Body.String()
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("status %d, type %q", rr.Code, rr.Header().Get("Content-Type"))
	}
	csp := rr.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe") || strings.Contains(csp, "nonce") {
		t.Errorf("csp %q", csp)
	}
	// What the policy would refuse is not on the page: no inline script, no inline style, no handler.
	for _, bad := range []string{"<style", "style=", " onclick=", " onload="} {
		if strings.Contains(body, bad) {
			t.Errorf("the page has %q, which the policy refuses", bad)
		}
	}
	for _, m := range regexp.MustCompile(`<script[^>]*>`).FindAllString(body, -1) {
		if !strings.Contains(m, ` src="/assets/`) {
			t.Errorf("an inline script: %s", m)
		}
	}
	if rr.Header().Get("Cache-Control") != cacheNoCache || rr.Header().Get("ETag") == "" {
		t.Errorf("cache %q, etag %q", rr.Header().Get("Cache-Control"), rr.Header().Get("ETag"))
	}
	if rr2 := s.do(t, req{target: "/agents", header: map[string]string{"If-None-Match": rr.Header().Get("ETag")}}); rr2.Code != http.StatusNotModified {
		t.Errorf("revalidation: status %d", rr2.Code)
	}
	if rr2 := s.do(t, req{method: http.MethodHead, target: "/agents"}); rr2.Code != 200 || rr2.Body.Len() != 0 {
		t.Errorf("HEAD: status %d, %d bytes", rr2.Code, rr2.Body.Len())
	}

	// The prompt is the English line of the button, with the site's address and the same bytes.
	pre := regexp.MustCompile(`(?s)<pre class="aprompt" id="prompt">(.*?)</pre>`).FindStringSubmatch(body)
	if pre == nil {
		t.Fatal("no prompt on the page")
	}
	prompt := html.UnescapeString(pre[1])
	want := strings.ReplaceAll(i18n.T("en", "web.agent.prompt"), "{site}", testSite)
	if prompt != want {
		t.Errorf("the prompt is\n%s\nwant\n%s", prompt, want)
	}
	for _, line := range []string{agentapi.InstallShCommand(testSite), agentapi.InstallPS1Command(testSite), "framy skill install", "framy login"} {
		if !strings.Contains(prompt, line) {
			t.Errorf("the prompt lacks %q", line)
		}
	}
	// The commands and the steps are on it, with their <id> and <run> escaped.
	for _, c := range agentCommands {
		if !strings.Contains(body, "<code>"+html.EscapeString(c.Cmd)+"</code>") {
			t.Errorf("the page lacks the command %q", c.Cmd)
		}
	}
	if n := strings.Count(body, "<li>"); n != len(agentSteps) {
		t.Errorf("%d steps, want %d", n, len(agentSteps))
	}
	if strings.Contains(body, "{{") || strings.Contains(body, "[web.") {
		t.Errorf("the page has a placeholder left")
	}
	// Every file it names is served.
	for _, ref := range regexp.MustCompile(`/assets/[^"']+`).FindAllString(body, -1) {
		if r := s.get(t, ref); r.Code != 200 {
			t.Errorf("%s: status %d", ref, r.Code)
		}
	}
}

// The site's address is the configured one, never a host written into the
// code; with none configured the address the request came to stands in.
func TestAgentsAndLLMsUseTheConfiguredSite(t *testing.T) {
	for _, c := range []struct{ site, host, want string }{
		{testSite, "other.test", testSite},
		{testSite + "/", "other.test", testSite},
		{"", "dev.test:8080", "http://dev.test:8080"},
	} {
		s := agentSite(t, c.site)
		for _, p := range []string{"/agents", "/llms.txt"} {
			rr := s.get(t, "http://"+c.host+p)
			body := rr.Body.String()
			if rr.Code != 200 || !strings.Contains(body, c.want+"/install.sh") || !strings.Contains(body, c.want+"/install.ps1") {
				t.Errorf("site %q, %s: status %d, does not name %s", c.site, p, rr.Code, c.want)
			}
			if strings.Contains(body, "asterfield.dev") || strings.Contains(body, "ws04.cc") {
				t.Errorf("site %q, %s: a host of the code", c.site, p)
			}
		}
		// The page of the site carries the address for the button, empty when none is configured.
		page := s.get(t, "/").Body.String()
		meta := `<meta name="framy-site" content="` + strings.TrimRight(c.site, "/") + `">`
		if !strings.Contains(page, meta) {
			t.Errorf("site %q: the page lacks %s", c.site, meta)
		}
	}
	if strings.Contains(agentPrompt(testSite), "{site}") {
		t.Error("the prompt keeps its placeholder")
	}
}

func TestLLMsTxt(t *testing.T) {
	s := agentSite(t, testSite)
	rr := s.get(t, "/llms.txt")
	body := rr.Body.String()
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("status %d, type %q", rr.Code, rr.Header().Get("Content-Type"))
	}
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" || rr.Header().Get("Cache-Control") != cacheNoCache || rr.Header().Get("ETag") == "" {
		t.Errorf("headers %v", rr.Header())
	}
	if rr2 := s.do(t, req{target: "/llms.txt", header: map[string]string{"If-None-Match": rr.Header().Get("ETag")}}); rr2.Code != http.StatusNotModified {
		t.Errorf("revalidation: status %d", rr2.Code)
	}
	// The convention: a title, a summary in a quote, then sections of lists.
	if !strings.HasPrefix(body, "# framy\n\n> ") {
		t.Errorf("starts with %q", body[:min(40, len(body))])
	}
	var heads []string
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "## ") {
			heads = append(heads, l)
		}
	}
	if strings.Join(heads, "|") != "## Install|## Commands|## Docs|## Optional" {
		t.Errorf("sections %v", heads)
	}
	for _, want := range []string{
		"`" + agentapi.InstallShCommand(testSite) + "`", "`" + agentapi.InstallPS1Command(testSite) + "`", "`framy skill install`", "`framy login`",
		"[framy for agents](" + testSite + "/agents)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("llms.txt lacks %s", want)
		}
	}
	for _, c := range agentCommands {
		if !strings.Contains(body, "- `"+c.Cmd+"`: ") {
			t.Errorf("llms.txt lacks the command %q", c.Cmd)
		}
	}
	// Every link goes to the site; nothing is a placeholder, nothing has an em dash.
	for _, m := range regexp.MustCompile(`\]\(([^)]*)\)`).FindAllStringSubmatch(body, -1) {
		if !strings.HasPrefix(m[1], testSite+"/") {
			t.Errorf("a link out of the site: %s", m[1])
		}
	}
	if strings.Contains(body, "—") || strings.Contains(body, "{") {
		t.Error("llms.txt has an em dash or a placeholder")
	}
	if rr := s.do(t, req{method: http.MethodPost, target: "/llms.txt", header: map[string]string{"Sec-Fetch-Site": "same-origin"}}); rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", rr.Code)
	}
}

// The prompt is the same in every language but for its words: the commands
// stay literal and each language has the site's address where the commands
// have it. The place of the address is the one {site} of the line, filled
// by the page, so the line in the translations file never has a host.
func TestAgentPromptKeepsItsCommands(t *testing.T) {
	commands := []string{"`" + agentapi.InstallShCommand("{site}") + "`", "`" + agentapi.InstallPS1Command("{site}") + "`", "`framy skill install`", "`framy login`", "sudo"}
	for _, code := range i18n.Codes() {
		line := i18n.T(code, "web.agent.prompt")
		for _, c := range commands {
			if !strings.Contains(line, c) {
				t.Errorf("[%s] the prompt lacks %s", code, c)
			}
		}
		if strings.Count(line, "{site}") != 2 || strings.Count(line, "`")%2 != 0 {
			t.Errorf("[%s] the prompt has %d addresses and %d backticks", code, strings.Count(line, "{site}"), strings.Count(line, "`"))
		}
		if strings.Contains(line, "http") {
			t.Errorf("[%s] a host in the prompt", code)
		}
		// The place is the installer's to choose, and it differs by system.
		if strings.Contains(line, "~/") || strings.Contains(line, "%LOCALAPPDATA%") {
			t.Errorf("[%s] a path in the prompt", code)
		}
		if n := len([]rune(line)); n > 620 {
			t.Errorf("[%s] the prompt is %d characters; it is meant to be short", code, n)
		}
	}
}

// section is the lines of a "## name" section of docs/agents.md.
func docSection(t *testing.T, name string) []string {
	t.Helper()
	doc, err := os.ReadFile("../../docs/agents.md")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	for _, l := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(l, "## ") {
			in = l == "## "+name
			continue
		}
		if in {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		t.Fatalf("docs/agents.md has no section %q", name)
	}
	return out
}

// tableRows is the rows of the first table of a section, as their cells,
// without the header and the rule under it.
func tableRows(lines []string) [][]string {
	var rows [][]string
	for _, l := range lines {
		if !strings.HasPrefix(l, "|") {
			if len(rows) > 0 {
				break
			}
			continue
		}
		cells := strings.Split(strings.Trim(l, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	if len(rows) < 2 {
		return nil
	}
	return rows[2:]
}

// The tables of /agents and /llms.txt follow docs/agents.md, both ways: a
// command the contract lists is on the page, and a command on the page is one
// the contract lists. The first cell of a row names one or more commands,
// "`framy login`, `logout`" being two.
func TestAgentCommandsAreTheContracts(t *testing.T) {
	var want []string
	for _, row := range tableRows(docSection(t, "Commands")) {
		prefix := ""
		for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(row[0], -1) {
			words := strings.Fields(m[1])
			if words[0] == "framy" {
				prefix = "framy "
				words = words[1:]
			}
			want = append(want, prefix+words[0])
		}
	}
	var got []string
	for _, c := range agentCommands {
		f := strings.Fields(c.Cmd)
		got = append(got, f[0]+" "+f[1])
	}
	// "framy login" and "framy logout" are one row of the contract and two of the page;
	// "framy skill install", "show" and "path" are three of the contract and one of it.
	sort.Strings(want)
	want = slices.Compact(want)
	sort.Strings(got)
	if strings.Join(want, ", ") != strings.Join(got, ", ") {
		t.Errorf("the commands of docs/agents.md are\n%v\nthose of the page are\n%v", want, got)
	}
	for _, step := range agentSteps {
		if strings.Contains(step, "\u2014") {
			t.Errorf("an em dash in %q", step)
		}
	}
}

// What framy gives an agent is the table of "Why agents", word for word.
func TestAgentNeedsAreTheContracts(t *testing.T) {
	rows := tableRows(docSection(t, "Why agents"))
	if len(rows) != len(agentNeeds) {
		t.Fatalf("docs/agents.md has %d rows, the page %d", len(rows), len(agentNeeds))
	}
	for i, row := range rows {
		if row[0] != agentNeeds[i].Need || row[1] != agentNeeds[i].Gives {
			t.Errorf("row %d of docs/agents.md is %q | %q, the page's is %q | %q", i+1, row[0], row[1], agentNeeds[i].Need, agentNeeds[i].Gives)
		}
	}
}

// Every address /llms.txt gives answers 200 from the server: the pages, the scripts and the CLI's
// release, the paths of them being agentapi's. The scripts answer 503 without SITE_URL and the
// release 404 without builds of the CLI, so the site here has both.
func TestLLMsTxtPathsAnswer(t *testing.T) {
	dir := t.TempDir()
	writeCLI(t, dir, fakeBuild)
	app, err := NewApp(WithSite(testSite))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{R2Endpoint: testR2, CSPExtra: app.CSP()})
	if err != nil {
		t.Fatal(err)
	}
	app.Mount(srv)
	NewCLI(CLIConfig{Dir: dir, Version: "v0.1.0-alpha.12", SiteURL: testSite}).Mount(srv)
	s := &site{Server: srv}

	body := s.get(t, "/llms.txt").Body.String()
	named := map[string]bool{}
	for _, m := range regexp.MustCompile(regexp.QuoteMeta(testSite)+"(/[^\\s)`|;]*)").FindAllStringSubmatch(body, -1) {
		named[m[1]] = true
	}
	for _, want := range []string{"/", "/agents", agentapi.InstallShPath, agentapi.InstallPS1Path, agentapi.CLILatestPath} {
		if !named[want] {
			t.Errorf("llms.txt does not name %s (it names %v)", want, named)
		}
	}
	for path := range named {
		if rr := s.get(t, path); rr.Code != 200 {
			t.Errorf("llms.txt names %s, which answers %d", path, rr.Code)
		}
	}
	// The page names the same scripts, in the lines a person copies.
	page := s.get(t, "/agents").Body.String()
	for _, line := range []string{agentapi.InstallShCommand(testSite), agentapi.InstallPS1Command(testSite)} {
		if !strings.Contains(html.UnescapeString(page), line) {
			t.Errorf("/agents lacks %q", line)
		}
	}
}
