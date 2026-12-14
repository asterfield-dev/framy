// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

// Downloads (docs/agents.md, Results): each result of a run goes into the
// folder of --out as <run>-<n>.<ext>, and the joined clip of a continuation
// as <run>-joined.<ext>. A file comes from the presigned link the run
// carries, which is the bucket's and gets no token; a link that ran out (it
// is good for minutes) is had anew from GET runs/{id} once. A file that is
// there already with the size of the result is not fetched again, so a
// wait run again only fetches what is missing. A file is written beside
// its name, as .<name>.part, and renamed when whole, so a name is never
// half a file; a download cut off keeps its part, and the next wait or get
// asks the bucket for the rest (Range) instead of the whole file again.

// extensions are the file name endings of the types framy makes.
var extensions = map[string]string{
	"image/png":       ".png",
	"image/jpeg":      ".jpg",
	"image/webp":      ".webp",
	"image/gif":       ".gif",
	"image/avif":      ".avif",
	"image/svg+xml":   ".svg",
	"video/mp4":       ".mp4",
	"video/webm":      ".webm",
	"video/quicktime": ".mov",
	"audio/mpeg":      ".mp3",
	"audio/mp4":       ".m4a",
	"audio/wav":       ".wav",
	"audio/x-wav":     ".wav",
	"audio/wave":      ".wav",
	"audio/ogg":       ".ogg",
	"audio/opus":      ".opus",
	"audio/flac":      ".flac",
	"audio/aac":       ".aac",
}

// extOf is the ending of a file of type ct; .bin for a type framy does not
// make.
func extOf(ct string) string {
	if t, _, err := mime.ParseMediaType(ct); err == nil {
		ct = t
	}
	if e, ok := extensions[ct]; ok {
		return e
	}
	return ".bin"
}

// resultName is the file name of a run's nth result.
func resultName(run int64, n int, ct string) string {
	return strconv.FormatInt(run, 10) + "-" + strconv.Itoa(n) + extOf(ct)
}

// joinedName is the file name of a run's joined clip.
func joinedName(run int64, ct string) string {
	return strconv.FormatInt(run, 10) + "-joined" + extOf(ct)
}

// resultNumber is the number a run's i-th result has in a file's name: its
// own, or its place when the server left it at 0. Whatever names a result
// (the files, the sidecars, framy sheet 812-2) takes it from here.
func resultNumber(i int, f agentapi.File) int {
	if f.N > 0 {
		return f.N
	}
	return i + 1
}

// fetchRun downloads a run's results and its joined clip into dir and
// gives their paths, those it got even when one failed.
func (x *Exec) fetchRun(ctx context.Context, c *client.Client, r agentapi.Run, dir string) (files []string, joined string, err error) {
	type want struct {
		file agentapi.File
		path string
		// side is the sidecar to write beside a result; nil for the joined
		// clip, which belongs to no result.
		side *agentapi.Sidecar
	}
	var all []want
	for i, f := range r.Results {
		n := resultNumber(i, f)
		side := sidecarOf(r, f, n)
		all = append(all, want{f, filepath.Join(dir, resultName(r.ID, n, f.ContentType)), &side})
	}
	if r.Joined != nil {
		all = append(all, want{*r.Joined, filepath.Join(dir, joinedName(r.ID, r.Joined.ContentType)), nil})
	}
	if len(all) == 0 {
		return []string{}, "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return []string{}, "", folderFailure(dir, err)
	}
	files = []string{}
	fresh := false
	for i := 0; i < len(all); i++ {
		wf := all[i]
		err := x.saveFile(ctx, c, wf.file, wf.path)
		if !fresh && staleLink(err) {
			// The link ran out, or the run came without one: the run asked
			// again has links good for minutes more.
			fresh = true
			var again agentapi.Run
			if gerr := c.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "runs/" + strconv.FormatInt(r.ID, 10), Auth: client.Bearer}, &again); gerr != nil {
				return files, joined, gerr
			}
			links := map[int64]string{}
			for _, f := range again.Results {
				links[f.ID] = f.URL
			}
			if again.Joined != nil {
				links[again.Joined.ID] = again.Joined.URL
			}
			for j := i; j < len(all); j++ {
				all[j].file.URL = links[all[j].file.ID]
			}
			err = x.saveFile(ctx, c, all[i].file, wf.path)
		}
		if err != nil {
			return files, joined, downloadFailure(err, filepath.Base(wf.path))
		}
		if wf.side != nil {
			// The sidecar goes where the file is, whether this command
			// fetched it or found it.
			if err := writeSidecar(filepath.Join(dir, sidecarName(r.ID, wf.side.Result)), *wf.side); err != nil {
				return files, joined, err
			}
		}
		if r.Joined != nil && i == len(all)-1 {
			joined = wf.path
		} else {
			files = append(files, wf.path)
		}
	}
	return files, joined, nil
}

// errNoLink is a file the run gave no link for.
var errNoLink = errors.New("no link")

// staleLink says a download failed for its link: none, or one the bucket
// refuses (403, or 400 when its date is past) or no longer knows (404).
func staleLink(err error) bool {
	if errors.Is(err, errNoLink) {
		return true
	}
	var ce *client.Error
	if !errors.As(err, &ce) {
		return false
	}
	switch ce.Status {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound:
		return true
	}
	return false
}

// partName is where a file is written until it is whole.
func partName(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".part")
}

// saveFile downloads f to path, unless a file of its size is there. A part
// of it left by a download cut off is gone on from: only the bytes after it
// are asked. Each byte is written at its own place in the part, so two
// waits on the same run into one folder write the same file.
func (x *Exec) saveFile(ctx context.Context, c *client.Client, f agentapi.File, path string) error {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && f.Bytes > 0 && info.Size() == f.Bytes {
		return nil
	}
	return x.download(ctx, c, f, path)
}

// download fetches f to path, replacing what is there.
func (x *Exec) download(ctx context.Context, c *client.Client, f agentapi.File, path string) error {
	if f.URL == "" {
		return errNoLink
	}
	dir, name := filepath.Dir(path), filepath.Base(path)
	part := partName(path)
	var have int64
	if info, err := os.Stat(part); err == nil {
		if f.Bytes > 0 && info.Mode().IsRegular() && info.Size() <= f.Bytes {
			have = info.Size()
		} else if err := os.Remove(part); err != nil {
			return folderFailure(dir, err)
		}
	}
	if have > 0 && have == f.Bytes {
		return x.keepPart(part, path, dir)
	}
	req := client.Request{Method: http.MethodGet, Path: f.URL, Auth: client.Anonymous, Timeout: timeLeft(ctx)}
	if have > 0 {
		req.Header = http.Header{"Range": {"bytes=" + strconv.FormatInt(have, 10) + "-"}}
	}
	resp, err := c.Open(ctx, req)
	var ce *client.Error
	if have > 0 && errors.As(err, &ce) && ce.Status == http.StatusRequestedRangeNotSatisfiable {
		// The part is no beginning of the file: it is fetched whole.
		req.Header = nil
		resp, err = c.Open(ctx, req)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var at int64
	if resp.StatusCode == http.StatusPartialContent {
		start, ok := rangeStart(resp.Header.Get("Content-Range"))
		if !ok || start > have {
			return fail(agentapi.ErrStorageUnavailable, "the download of %s answered the bytes from %q, not from %d", name, resp.Header.Get("Content-Range"), have)
		}
		at = start
	}
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return folderFailure(dir, err)
	}
	if _, err := out.Seek(at, io.SeekStart); err != nil {
		out.Close()
		return folderFailure(dir, err)
	}
	n, err := io.Copy(out, resp.Body)
	if err == nil && f.Bytes <= 0 {
		// A file of unknown size is whole where the answer ends.
		err = out.Truncate(at + n)
	}
	cerr := out.Close()
	var werr *os.PathError
	switch {
	case err != nil && (ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded)):
		// The command's time ran out: the part waits for the next try.
		return &client.Error{Code: agentapi.ErrNetwork, Message: fmt.Sprintf("the download of %s was cut off at %d bytes", name, at+n), Err: context.DeadlineExceeded}
	case err != nil && errors.As(err, &werr):
		return folderFailure(dir, err)
	case err != nil:
		return &client.Error{Code: agentapi.ErrNetwork, Message: fmt.Sprintf("the download of %s broke from %s: %v", name, linkHost(f.URL), err), Err: err}
	case cerr != nil:
		return folderFailure(dir, cerr)
	}
	if f.Bytes > 0 {
		info, err := os.Stat(part)
		if err != nil {
			return folderFailure(dir, err)
		}
		if info.Size() != f.Bytes {
			// The whole answer came, and it is not the file the run named.
			os.Remove(part)
			return fail(agentapi.ErrStorageUnavailable, "the download of %s from %s came with %d bytes, not %d", name, linkHost(f.URL), info.Size(), f.Bytes)
		}
	}
	return x.keepPart(part, path, dir)
}

// keepPart gives a whole part its name.
func (x *Exec) keepPart(part, path, dir string) error {
	if err := os.Rename(part, path); err != nil {
		return folderFailure(dir, err)
	}
	x.Out.progress("saved " + path)
	return nil
}

// rangeStart is the first byte of a Content-Range, "bytes 100-199/200".
func rangeStart(v string) (int64, bool) {
	rest, ok := strings.CutPrefix(v, "bytes ")
	if !ok {
		return 0, false
	}
	first, _, ok := strings.Cut(rest, "-")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(first, 10, 64)
	return n, err == nil && n >= 0
}

// linkHost is the host of a presigned link, for a message: the bucket's,
// not framy's.
func linkHost(link string) string {
	if u, err := url.Parse(link); err == nil && u.Host != "" {
		return u.Host
	}
	return "the storage"
}

// downloadFailure is a download of name that failed, for the agent: the
// bucket's answers are not framy's, so any of them is storage_unavailable.
func downloadFailure(err error, name string) error {
	if errors.Is(err, errNoLink) {
		return fail(agentapi.ErrStorageUnavailable, "framy gave no link to download %s", name)
	}
	return bucketFailure(err, "the download of "+name)
}
