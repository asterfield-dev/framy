// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"strings"
	"unicode/utf8"
)

// agentName is the coding agent the CLI runs under, told by what each agent
// puts in the environment of the commands it runs, or "" when none is
// known. The order matters only when one agent runs inside another's
// terminal: the agents' own markers come before Cursor's terminal, which is
// also a person's.
//
//   - Claude Code sets CLAUDECODE=1 in its Bash tool's shell (seen in Claude
//     Code 2.1.333, which also sets AI_AGENT=claude-code_<version>_agent).
//   - Codex gives its commands CODEX_THREAD_ID, and CODEX_SANDBOX=seatbelt
//     inside its sandbox on macOS (both names are in the binary of Codex
//     CLI 0.172.0 among its shell environment's, and @vercel/detect-agent
//     reads them).
//   - Gemini CLI sets GEMINI_CLI=1 for every command of its shell tool
//     (https://geminicli.com/docs/tools/shell/).
//   - Cursor's agent sets CURSOR_AGENT=1, or CURSOR_EXTENSION_HOST_ROLE=
//     agent-exec in the editor; CURSOR_TRACE_ID is in any terminal of
//     Cursor's. These are what @vercel/detect-agent 1.2.7 reads; Cursor
//     does not document them.
//   - AI_AGENT is the name any tool may set, as proposed by
//     @vercel/detect-agent (https://www.npmjs.com/package/@vercel/detect-agent).
func agentName(getenv func(string) string) string {
	switch {
	case getenv("CLAUDECODE") != "":
		return "Claude Code"
	case getenv("CODEX_THREAD_ID") != "" || getenv("CODEX_SANDBOX") != "":
		return "Codex"
	case getenv("GEMINI_CLI") != "":
		return "Gemini CLI"
	case getenv("CURSOR_AGENT") != "" || getenv("CURSOR_EXTENSION_HOST_ROLE") == "agent-exec":
		return "Cursor"
	}
	if name := cleanName(getenv("AI_AGENT"), 32); name != "" {
		return name
	}
	if getenv("CURSOR_TRACE_ID") != "" {
		return "Cursor"
	}
	return ""
}

// agentRuns says a coding agent runs this command, by its own marker in
// the environment, AI_AGENT with any value among them. Cursor's
// CURSOR_TRACE_ID is not one: every terminal of Cursor's has it, a
// person's too. It decides by the markers, never by the name agentName
// makes of them, so AI_AGENT=Cursor is an agent as AI_AGENT=cursor is.
func agentRuns(getenv func(string) string) bool {
	return agentName(func(k string) string {
		if k == "CURSOR_TRACE_ID" {
			return ""
		}
		return getenv(k)
	}) != ""
}

// loginLabel names a sign-in for the person's list of sessions: "Claude
// Code on MacBook-Pro", or "framy CLI on <host>" when no agent is known.
func loginLabel(getenv func(string) string, hostname func() (string, error)) string {
	who := agentName(getenv)
	if who == "" {
		who = "framy CLI"
	}
	host := ""
	if h, err := hostname(); err == nil {
		// The first label is the name a person gave the machine:
		// MacBook-Pro.local, ip-10-0-0-1.ec2.internal.
		h, _, _ = strings.Cut(h, ".")
		host = cleanName(h, 40)
	}
	if host == "" {
		return who
	}
	return who + " on " + host
}

// cleanName keeps the letters, digits, spaces and the few marks a name
// has, cut to n characters.
func cleanName(s string, n int) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" ._-'", r) {
			b.WriteRune(r)
		}
		if utf8.RuneCountInString(b.String()) >= n {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
