// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

// framy open (docs/agents.md, Commands): show a run's page on the site, or
// a file the CLI downloaded, to the person at this machine.
//
// What it opens is its own to decide, never a server's or a result's:
//
//   - a run: the page /r/<id> of the server the CLI talks to, built here
//     from the server's address and the id of a run of the person's (asked
//     of the server, so an id that is none of theirs is not_found). The
//     "url" a run carries is never used, so no answer can send the browser
//     elsewhere;
//   - a file: a local regular file of a type framy makes (a picture, a clip,
//     a sound), opened by its absolute path so that no name can be read as
//     an option. Anything else, a program or a script included, is refused.
//
// Nothing is opened over SSH, on Linux without a display, or with
// --no-browser, as framy login decides it (hasDisplay): the link or the path
// is printed and the command succeeds with opened false. opened true says
// the system's opener was launched, not that it showed the file: its own
// errors come after the command has ended.

var openCmd = &Command{
	Name:    "open",
	Summary: "Open a run's page on the site, or a downloaded file, on this machine; prints the link; nothing opens over SSH or without a display",
	Usage:   "framy open <run | file> [--no-browser]",
	Example: "framy open 812",
	MinArgs: 1,
	MaxArgs: 1,
	// It reads, and shows a page.
	Repeat: true,
	Setup: func(fs *flag.FlagSet) Runner {
		noBrowser := fs.Bool("no-browser", false, "print the link or the path and open nothing")
		return func(ctx context.Context, x *Exec) (any, error) {
			return openCommand(ctx, x, *noBrowser)
		}
	},
}

func openCommand(ctx context.Context, x *Exec, noBrowser bool) (any, error) {
	arg := x.Args[0]
	if id, err := strconv.ParseInt(strings.TrimPrefix(arg, "#"), 10, 64); err == nil && id > 0 {
		return openRun(ctx, x, id, noBrowser)
	}
	return openFile(x, arg, noBrowser)
}

func openRun(ctx context.Context, x *Exec, id int64, noBrowser bool) (any, error) {
	c, err := x.SignedIn()
	if err != nil {
		return nil, err
	}
	// The server says which run it is: a job's id finds its run.
	var r agentapi.Run
	if err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: runPath(id, ""), Auth: client.Bearer}, &r); err != nil {
		if client.IsCode(err, agentapi.ErrNotFound) {
			f := x.failure(err)
			f.Hint = "framy jobs"
			return nil, f
		}
		return nil, err
	}
	if r.ID <= 0 {
		return nil, fail(agentapi.ErrBadResponse, "framy sent run %d with no id", id)
	}
	srv, err := x.Server()
	if err != nil {
		return nil, err
	}
	// The link is the server's own by construction: its address and a number.
	// Nothing the server sent, the run's own url above all, goes into it.
	link := strings.TrimRight(srv, "/") + "/r/" + strconv.FormatInt(r.ID, 10)
	out := agentapi.OpenResult{Run: r.ID, URL: link}
	switch {
	case noBrowser:
		out.Why = "--no-browser"
	case !hasDisplay(x.Env.GOOS, x.Env.Getenv):
		out.Why = "there is no display here (SSH, or no X11 or Wayland)"
	default:
		if err := x.Env.OpenURL(x.Env.GOOS, link); err != nil {
			out.Why = "the system could not open it: " + err.Error()
		} else {
			out.Opened = true
		}
	}
	return openOut{out}, nil
}

// openable are the file endings framy makes: what framy open shows.
func openable(path string) bool {
	e := strings.ToLower(filepath.Ext(path))
	return e != "" && slices.Contains(allExtensions(), e)
}

func allExtensions() []string {
	out := make([]string, 0, len(extensions))
	for _, e := range extensions {
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

func openFile(x *Exec, arg string, noBrowser bool) (any, error) {
	bad := func(format string, a ...any) (any, error) {
		f := usageError(format, a...)
		f.Field = "file"
		return nil, f
	}
	// A network path is refused before it is looked at: on Windows, looking
	// at one connects to its host, with the person's credentials, and an
	// agent can be handed such a path in a prompt.
	if x.Env.GOOS == "windows" && (strings.HasPrefix(arg, `\\`) || strings.HasPrefix(arg, "//")) {
		return bad("%s is a network path, and framy open opens no file that is not on this machine's own disks; give a run, such as 812, or a file framy downloaded", arg)
	}
	info, err := os.Stat(arg)
	switch {
	case errors.Is(err, fs.ErrNotExist) && strings.Contains(arg, "://"):
		return bad("%q is a link, and framy open opens no link it was given; give a run, such as 812, or a file framy downloaded", arg)
	case errors.Is(err, fs.ErrNotExist):
		return bad("%s: there is no such file; give a run, such as 812, or a file framy downloaded", arg)
	case err != nil:
		return bad("%s: %v", arg, err)
	case !info.Mode().IsRegular():
		return bad("%s is not a file", arg)
	}
	// By what it is as well as by its name: a link to a program is one. What
	// was checked is what is opened: the resolved path, absolute, so that
	// neither a link retargeted since nor a name that starts with - (an
	// option of the program that opens it) changes what is shown.
	abs, err := filepath.Abs(arg)
	if err != nil {
		return bad("%s: %v", arg, err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return bad("%s: %v", arg, err)
	}
	if !openable(arg) || !openable(real) {
		return bad("%s is not a picture, a clip or a sound of the types framy makes (%s), and framy open opens nothing else", arg, strings.Join(allExtensions(), " "))
	}
	abs = real
	out := agentapi.OpenResult{File: abs}
	switch {
	case noBrowser:
		out.Why = "--no-browser"
	case !hasDisplay(x.Env.GOOS, x.Env.Getenv):
		out.Why = "there is no display here (SSH, or no X11 or Wayland)"
	default:
		if err := x.Env.OpenURL(x.Env.GOOS, abs); err != nil {
			out.Why = "the system could not open it: " + err.Error()
		} else {
			out.Opened = true
		}
	}
	return openOut{out}, nil
}

// openOut is what framy open did, for a person.
type openOut struct{ agentapi.OpenResult }

func (o openOut) writeText(w io.Writer) {
	what := o.URL
	if what == "" {
		what = o.File
	}
	fmt.Fprintln(w, what)
	if o.Opened {
		fmt.Fprintln(w, "launched on this machine")
	} else {
		fmt.Fprintf(w, "not opened: %s\n", o.Why)
	}
}
