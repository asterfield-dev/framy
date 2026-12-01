// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"flag"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// durationValue is a flag of a time span: "100" is seconds, as agents write
// it and as docs/agents.md says it, and "90s", "2m" or "1m30s" work too. A
// span must be above 0 and at most a day: zero, a negative span, NaN or an
// infinity is refused, never quietly the default.
type durationValue struct{ d *time.Duration }

func (v durationValue) String() string {
	if v.d == nil || *v.d == 0 {
		return ""
	}
	return v.d.String()
}

func (v durationValue) Set(s string) error {
	d, err := parseDuration(s)
	if err != nil {
		return err
	}
	*v.d = d
	return nil
}

const maxDuration = 24 * time.Hour

func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		// NaN fails every comparison, so it is named; an infinity is past
		// a day.
		if math.IsNaN(n) || n <= 0 || n > maxDuration.Seconds() {
			return 0, fmt.Errorf("%q is not a number of seconds above 0 and up to a day", s)
		}
		if d := time.Duration(n * float64(time.Second)); d > 0 {
			return d, nil
		}
		return 0, fmt.Errorf("%q is shorter than a nanosecond", s)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a time: give seconds, 100, or 90s, 2m", s)
	}
	if d <= 0 || d > maxDuration {
		return 0, fmt.Errorf("%q is not a time above 0 and up to a day", s)
	}
	return d, nil
}

// durationFlag declares a time flag on fs: --timeout 100 or --timeout 2m.
// Its help names it "seconds".
func durationFlag(fs *flag.FlagSet, p *time.Duration, name string, value time.Duration, usage string) {
	*p = value
	fs.Var(durationValue{p}, name, strings.Replace(usage, "seconds", "`seconds`", 1))
}

// IsSet says the command line gave the flag, whatever its value: a field
// the agent did not set stays unset, so the model's default applies.
func (x *Exec) IsSet(name string) bool {
	set := false
	if x.Flags != nil {
		x.Flags.Visit(func(f *flag.Flag) {
			if f.Name == name {
				set = true
			}
		})
	}
	return set
}
