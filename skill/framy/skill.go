// SPDX-License-Identifier: Apache-2.0

// Package framy holds the skill that teaches an AI agent to use the framy
// command line program (docs/agents.md, The skill): SKILL.md, embedded in
// the binary, and the stamp that says which binary wrote an installed copy.
//
// The skill is written for Claude Code, Codex and any agent that reads
// the Agent Skills format (https://agentskills.io): a folder named framy
// with a SKILL.md whose frontmatter has a name and a description. The stamp
// is a key of its metadata map, which the format keeps for the author's own
// data, so no agent reads it as an instruction.
package framy

import (
	"bytes"
	_ "embed"
	"strings"
)

// Name is the skill's name and the name of its folder.
const Name = "framy"

// FileName is the one file of the skill.
const FileName = "SKILL.md"

// stampKey is the key of the metadata map that holds the version of the
// binary that wrote the file.
const stampKey = "framy-version"

// placeholder is where the source file leaves the version for Render.
const placeholder = "{{version}}"

//go:embed SKILL.md
var source []byte

// Render is the skill as the binary of this version writes it: the source
// with the version in its stamp, and line ends as "\n" whatever the
// checkout made of them (a Windows checkout may turn them into "\r\n").
func Render(version string) []byte {
	b := bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(b, []byte(placeholder), []byte(cleanVersion(version)))
}

// cleanVersion keeps a version that is safe inside a quoted YAML string; a
// development build says "dev".
func cleanVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.IndexFunc(v, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(".-+_", r))
	}) >= 0 {
		return "dev"
	}
	return v
}

// Stamp is the version a binary wrote into content. ok is false for a file
// that has no stamp: one written by hand, or by another tool, which framy
// never overwrites without --force.
func Stamp(content []byte) (version string, ok bool) {
	lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", false
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			break
		}
		// Indented, as a key of metadata is; the quotes may have been
		// dropped or changed by a tool that wrote the YAML again.
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			continue
		}
		k, v, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found || strings.TrimSpace(k) != stampKey {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if v == "" {
			return "", false
		}
		return v, true
	}
	return "", false
}
