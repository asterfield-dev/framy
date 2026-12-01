// SPDX-License-Identifier: Apache-2.0
package config

import (
	"encoding/json"
	"os"
	"time"
)

// Seen is seen.json in the cache folder: the version of every model card
// the CLI printed whole on this machine, per server address and model id,
// for the inspect gate (docs/agents.md, Inspect before a run).
//
// The file is the CLI's to lose. A missing, unreadable or corrupt file is
// read as empty, so the worst it costs is one more inspect_first, and the
// next record writes it whole again. Two commands that record at once may
// lose one record between them, which costs the same and no more: the file
// is read again just before it is written, and it is replaced at once,
// never left half written.
type Seen struct {
	Servers map[string]map[string]SeenCard `json:"servers"`
}

// SeenCard is one model's card as it was printed.
type SeenCard struct {
	// ShortID lets a run that names the model by its short id find it.
	ShortID     string    `json:"short_id,omitempty"`
	CardVersion string    `json:"card_version"`
	SeenAt      time.Time `json:"seen_at"`
}

// LoadSeen reads seen.json, empty when it is missing, unreadable or not
// what this CLI writes. It never fails.
func LoadSeen(path string) *Seen {
	s := &Seen{}
	data, err := os.ReadFile(path)
	if err == nil && json.Unmarshal(data, s) != nil {
		s = &Seen{}
	}
	if s.Servers == nil {
		s.Servers = map[string]map[string]SeenCard{}
	}
	return s
}

// Lookup finds the card printed for model on server, by its id or by its
// short id.
func (s *Seen) Lookup(server, model string) (SeenCard, bool) {
	cards := s.Servers[server]
	if c, ok := cards[model]; ok {
		return c, true
	}
	for _, c := range cards {
		if c.ShortID != "" && c.ShortID == model {
			return c, true
		}
	}
	return SeenCard{}, false
}

// RecordSeen adds cards printed for server, keyed by model id, to the file
// at path: it reads the file again, so a record another command made in
// between is kept, and replaces it at once.
func RecordSeen(path, server string, cards map[string]SeenCard) error {
	if len(cards) == 0 {
		return nil
	}
	s := LoadSeen(path)
	m := s.Servers[server]
	if m == nil {
		m = map[string]SeenCard{}
		s.Servers[server] = m
	}
	for id, c := range cards {
		// A short id moves to another model only when the overlay says so;
		// the record under the old id must not answer for the new one.
		for other, o := range m {
			if other != id && c.ShortID != "" && o.ShortID == c.ShortID {
				o.ShortID = ""
				m[other] = o
			}
		}
		m[id] = c
	}
	return writeJSON(path, s, 0o600)
}
