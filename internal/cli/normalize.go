// SPDX-License-Identifier: Apache-2.0
package cli

import "github.com/asterfield-dev/framy/internal/agentapi"

// A list of the contract is never null (docs/agents.md, Output): an agent
// reads [] for none. What the CLI decodes from the server and prints goes
// through the norm function of its type where it is decoded, so a list the
// server left out or sent as null is printed as [], and a card is recorded
// as it was printed.

func normFields(v *agentapi.Fields) {
	v.Fields = list(v.Fields)
	v.Roles = list(v.Roles)
	for i := range v.Fields {
		v.Fields[i].Kinds = list(v.Fields[i].Kinds)
	}
	for i := range v.Roles {
		v.Roles[i].Media = list(v.Roles[i].Media)
	}
}

func normSummary(s *agentapi.ModelSummary) {
	s.Roles = list(s.Roles)
	s.FieldNames = list(s.FieldNames)
}

func normModels(m *agentapi.Models) {
	m.Models = list(m.Models)
	for i := range m.Models {
		normSummary(&m.Models[i])
	}
}

func normPicks(p *agentapi.Picks) {
	p.Picks = list(p.Picks)
	for i := range p.Picks {
		normSummary(&p.Picks[i].ModelSummary)
	}
}

func normCard(c *agentapi.Card) {
	c.Pay = list(c.Pay)
	c.Inputs = list(c.Inputs)
	c.Fields = list(c.Fields)
}

func normPlan(p *agentapi.Plan) {
	p.Fields = list(p.Fields)
}

func normQuote(q *agentapi.Quote) {
	normPlan(&q.Plan)
	for i := range q.Compare {
		normPlan(&q.Compare[i])
	}
}

// list is s, or an empty list for nil.
func list[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
