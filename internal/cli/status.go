// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

var statusCmd = &Command{
	Name:    "status",
	Summary: "Who is signed in, the free runs left and when they free, the keys and what they spent",
	Usage:   "framy status",
	Example: "framy status --json",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		return status
	},
}

type statusOut struct {
	Server string `json:"server"`
	agentapi.Status
}

func status(ctx context.Context, x *Exec) (any, error) {
	c, err := x.SignedIn()
	if err != nil {
		return nil, err
	}
	var st agentapi.Status
	if err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "status", Auth: client.Bearer}, &st); err != nil {
		return nil, err
	}
	return statusOut{Server: c.Base(), Status: st}, nil
}

func (s statusOut) writeText(w io.Writer) {
	who := s.Name
	if who == "" {
		who = "user"
	}
	fmt.Fprintf(w, "%s (id %d) on %s\n\n", who, s.UserID, s.Server)
	fmt.Fprintf(w, "free images  %s\n", meterText(s.FreeImages))
	fmt.Fprintf(w, "free videos  %s\n", meterText(s.FreeVideos))
	if len(s.Connections) == 0 {
		fmt.Fprintln(w, "\nno keys connected; connect one in the settings on the site")
	} else {
		fmt.Fprintln(w)
		for _, k := range s.Connections {
			left := "the provider does not say what is left"
			if k.LeftUSD != nil {
				left = usd(*k.LeftUSD) + " left"
			}
			fmt.Fprintf(w, "%-10s ...%s  %s  spent %s, %s in 30 days, %s\n",
				k.Provider, k.Last4, k.Status, usd(k.SpentUSD), usd(k.Spent30d), left)
		}
	}
	files := "files not counted on this server"
	if s.Files != nil && s.Bytes != nil {
		files = fmt.Sprintf("files %d (%s)", *s.Files, bytesText(*s.Bytes))
	}
	fmt.Fprintf(w, "\n%s; a run without --pay is paid by %s\n", files, orDefault(s.Pay, agentapi.PayAuto))
}

func meterText(m *agentapi.Meter) string {
	if m == nil {
		return "not counted on this server"
	}
	t := fmt.Sprintf("%d of %d left", m.Left, m.Limit)
	if m.FreesAt != nil && m.Left < m.Limit {
		t += ", the next frees at " + utc(*m.FreesAt)
	}
	return t
}

// usd is a dollar amount for a person: cents, or a tenth of a cent below a
// dollar so that a few cents of spending do not read as nothing.
func usd(v float64) string {
	if v != 0 && v < 1 && v > -1 {
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("$%.3f", v), "0"), ".")
	}
	return fmt.Sprintf("$%.2f", v)
}

func bytesText(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
