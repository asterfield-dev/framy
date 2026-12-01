// SPDX-License-Identifier: Apache-2.0

package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/i18n"
)

// What framy tells an agent about itself: the page /agents for a person who
// sets an agent up and for the agent, and /llms.txt for an agent that was
// given only the site's address. Both are English, as the CLI is, and both
// are made from the same tables, which follow docs/agents.md ("Why agents",
// "Commands" and "The skill"): change them together.

// need is a row of "What framy gives an agent": what an agent needs, and what
// framy gives it.
type need struct{ Need, Gives string }

// command is a row of the table of commands.
type command struct{ Cmd, What string }

var agentNeeds = []need{
	{"Know what exists and what it can do", "`framy models` and the model card: every input, field, value, default and price, from data synced every hour"},
	{"One way to say one thing", "One vocabulary of fields, the same name for the same idea on every model"},
	{"Not waste the person's money", "A price before every run, a dry run, the payer named before and after"},
	{"Long runs", "Runs that go on without the agent, one wait for many, a heartbeat under command limits"},
	{"See results without spending context", "A contact sheet with every result"},
}

var agentCommands = []command{
	{"framy login", "Sign in through the browser: it prints a link that the person confirms"},
	{"framy logout", "Sign out"},
	{"framy status", "Who is signed in, what is left of the free allowance and when it frees, the connected keys with their spending"},
	{"framy fields", "The vocabulary of fields, with meanings"},
	{"framy models", "The model list, with filters"},
	{"framy model <id>", "A model's card"},
	{"framy pick", "Models that fit a need, best first, with why"},
	{"framy quote", "A plan and its price without running; `--models a,b,c` prices the same run on several"},
	{"framy image", "Make an image, or edit one with `--ref`: the prompt, `--model`, the inputs, the fields, `--pay`, `--count`, `--dry-run`, `--no-wait`, `--out`"},
	{"framy video", "Make a video with the same flags; `--source` edits a video and `--continue` goes on from one"},
	{"framy wait <run>…", "Wait for runs, with a heartbeat; it stops waiting after 100 s by default, the runs go on, and it is safe to call again"},
	{"framy get <run>", "A run's state, and its files"},
	{"framy jobs", "The person's recent runs"},
	{"framy cancel <run>", "Cancel a run's queued jobs"},
	{"framy again", "Repeat a run"},
	{"framy vary", "Repeat a run with new seeds"},
	{"framy sheet", "A contact sheet on demand"},
	{"framy open <run>", "Open the run's page on the site, and print its link"},
	{"framy skill install", "Install or update the skill that teaches the agent to use framy"},
	{"framy update", "Replace the binary and the skill with the server's version"},
	{"framy doctor", "Check the install, the token, the server, the version, the skill"},
	{"framy config", "`get`, `set`, `list`: the default payer, the output folder, the sheet"},
	{"framy version", "The version"},
}

// agentSteps is the pipeline an agent follows, in the words of the skill.
var agentSteps = []string{
	"`framy status`: who is signed in, what is left of the free allowance, which keys are connected.",
	"`framy pick` or `framy models`: the models that fit the job.",
	"`framy model <id>`: the model's card, with every input, field, value, default and price. A run on a model whose card was not shown is refused until it is.",
	"`--dry-run`: the plan, its price and who pays, without running.",
	"`framy image` or `framy video` for the run, with `--no-wait` for a long video, then `framy wait`, as often as it takes: a wait that times out leaves the runs going.",
	"Look at the contact sheet first, then at the files.",
	"`framy again`, `framy vary`, `--continue`, or one field changed.",
	"Tell the person what was made, where it is, what it cost and who paid.",
}

// agentsData is what the template of the page is filled with.
type agentsData struct {
	Site     string
	Prompt   string
	Needs    []need
	Commands []command
	Steps    []string
}

// agentsFuncs set the text between backticks as code, so a line of the
// tables reads the way it does in docs/agents.md.
var agentsFuncs = template.FuncMap{"words": func(s string) template.HTML {
	var b strings.Builder
	for i, part := range strings.Split(s, "`") {
		if i%2 == 1 {
			b.WriteString("<code>" + html.EscapeString(part) + "</code>")
		} else {
			b.WriteString(html.EscapeString(part))
		}
	}
	return template.HTML(b.String())
}}

// The two lines that install the CLI, for a site at site. They are the lines of the prompt in the
// translations (web.agent.prompt, with {site}), which a test holds to these, and of /llms.txt; the
// paths are the ones the site serves (agentapi). Windows PowerShell 5.1 offers TLS 1.0 and 1.1 only
// unless told otherwise, and the site refuses them, so the line enables TLS 1.2 (3072) first.
// TODO(#90): take the Windows line from the constant that PR puts beside agentapi.InstallPS1Path.
func installShLine(site string) string {
	return "curl -fsSL " + site + agentapi.InstallShPath + " | sh"
}
func installPS1Line(site string) string {
	return "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm " + site + agentapi.InstallPS1Path + " | iex"
}

// agentPrompt is the prompt a person hands to an agent, in English: the one
// the site's button gives in the page's language (web.agent.prompt).
func agentPrompt(site string) string {
	return strings.ReplaceAll(i18n.T("en", "web.agent.prompt"), "{site}", site)
}

// agentsPage is the page /agents of a site, filled in.
func (a *App) agentsPage(site string) ([]byte, error) {
	var b bytes.Buffer
	err := a.agents.Execute(&b, agentsData{Site: site, Prompt: agentPrompt(site), Needs: agentNeeds, Commands: agentCommands, Steps: agentSteps})
	return b.Bytes(), err
}

// llmsText is /llms.txt: the llms.txt convention, a title, a one-line
// summary, and short sections of lists with links.
func llmsText(site string) string {
	var b strings.Builder
	b.WriteString("# framy\n\n")
	b.WriteString("> framy makes images and videos with AI models from the command line, for AI agents: it knows every model's inputs, fields and price before a run, the free allowance and the person's own keys.\n\n")
	fmt.Fprintf(&b, "An agent runs the `framy` CLI. The person signs in once, by confirming in their browser the link that `framy login` prints. The site, %s, is where they sign in, connect their keys and see every run.\n\n", site)
	b.WriteString("## Install\n\n")
	fmt.Fprintf(&b, "- macOS and Linux: `%s`\n", installShLine(site))
	fmt.Fprintf(&b, "- Windows (PowerShell): `%s`\n", installPS1Line(site))
	b.WriteString("- It installs locally into ~/.local/bin (%LOCALAPPDATA%\\Programs\\framy on Windows), no sudo.\n")
	b.WriteString("- `framy skill install` teaches the agent to use framy; `framy login` prints the link the person confirms.\n\n")
	b.WriteString("## Commands\n\n")
	for _, c := range agentCommands {
		fmt.Fprintf(&b, "- `%s`: %s\n", c.Cmd, c.What)
	}
	b.WriteString("\n## Docs\n\n")
	fmt.Fprintf(&b, "- [framy for agents](%s/agents): what framy gives an agent, the prompt that hands it over, the commands and the pipeline\n", site)
	fmt.Fprintf(&b, "- [Install script](%s%s): macOS and Linux\n", site, agentapi.InstallShPath)
	fmt.Fprintf(&b, "- [Install script for Windows](%s%s): PowerShell\n", site, agentapi.InstallPS1Path)
	fmt.Fprintf(&b, "- [Latest CLI version](%s%s): the version the server runs, its files and checksums\n\n", site, agentapi.CLILatestPath)
	b.WriteString("## Optional\n\n")
	fmt.Fprintf(&b, "- [framy](%s/): the site: sign in, connect keys, create, and the library of every run\n", site)
	return b.String()
}

// origin is the site's address for a response: SITE_URL, or, on a server
// that has none (a developer's machine), the address the request came to.
func (a *App) origin(r *http.Request) string {
	if a.site != "" {
		return a.site
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// serveBody answers a body made for this request, with an ETag of its own so
// a browser asks again cheaply.
func serveBody(w http.ResponseWriter, r *http.Request, ctype string, body []byte, cache string) {
	sum := sha256.Sum256(body)
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:8])+`"`)
	if cache != "" {
		w.Header().Set("Cache-Control", cache)
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

// serveAgents answers /agents.
func (a *App) serveAgents(w http.ResponseWriter, r *http.Request) {
	body, err := a.agentsPage(a.origin(r))
	if err != nil {
		http.Error(w, "the page could not be made", http.StatusInternalServerError)
		return
	}
	serveBody(w, r, "text/html; charset=utf-8", body, "")
}

// serveLLMs answers /llms.txt.
func (a *App) serveLLMs(w http.ResponseWriter, r *http.Request) {
	serveBody(w, r, "text/plain; charset=utf-8", []byte(llmsText(a.origin(r))), cacheNoCache)
}
