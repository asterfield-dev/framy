// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// Once sends a request that starts something, a run that may cost money,
// with an Idempotency-Key. The key is kept on this machine only while the
// outcome is unknown: when no answer was read (no answer, a reset, a
// timeout, the command stopped), or the answer was a 5xx or a 2xx that
// could not be read, the server may have started it, so the key is kept
// for agentapi.IdempotencyKeyLife under a hash of the server, the person's
// token, the route and the body. The same command run again within it
// sends the same key, and the server answers with the run the first one
// started instead of starting another. Any answer read, a 2xx or a 4xx,
// forgets the key: the same command run again on purpose starts a new run.
// A command that must start something new each time (framy again, framy
// vary) sends client.NewKey() instead, and is not Repeat.
func (x *Exec) Once(ctx context.Context, c *client.Client, req client.Request, out any) error {
	dir, hash := x.keyOf(c.Base(), req)
	now := x.Env.Now()
	key, made, kept := "", now, false
	if dir != "" {
		key, made, kept = config.KeptKey(dir, hash, now, agentapi.IdempotencyKeyLife)
	}
	if !kept {
		key, made = client.NewKey(), now
	}
	if req.Header == nil {
		req.Header = http.Header{}
	} else {
		req.Header = req.Header.Clone()
	}
	req.Header.Set("Idempotency-Key", key)
	err := c.Do(ctx, req, out)
	switch {
	case dir == "":
	case outcomeUnknown(err):
		if !kept {
			_ = config.KeepKey(dir, hash, key, made)
		}
	case kept:
		_ = config.ForgetKey(dir, hash)
	}
	return err
}

// outcomeUnknown says no answer to the request was read, so the server may
// have started it: no answer, a reset or a timeout (network), the command
// stopped while it was sent (interrupted), a 5xx, or a 2xx whose body could
// not be read. An error before anything was sent, a 3xx or a 4xx is known.
func outcomeUnknown(err error) bool {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return false
	}
	switch {
	case ce.Status >= 500:
		return true
	case ce.Status == 0:
		return ce.Code == agentapi.ErrNetwork || ce.Code == agentapi.ErrInterrupted
	default:
		return ce.Status < 300 && ce.Code == agentapi.ErrBadResponse
	}
}

// keyOf is the keys folder and the hash of req; no folder when the cache
// cannot keep one, which still makes the client's own retries safe.
func (x *Exec) keyOf(server string, req client.Request) (dir, hash string) {
	body, _ := json.Marshal(req.Body)
	tok := sha256.Sum256([]byte(x.authState().token))
	h := sha256.New()
	for _, part := range [][]byte{[]byte(server), tok[:], []byte(req.Method), []byte(req.Path), []byte(req.Query.Encode()), body} {
		h.Write(part)
		h.Write([]byte{0})
	}
	p, err := x.Paths()
	if err != nil {
		return "", ""
	}
	return p.Keys(), hex.EncodeToString(h.Sum(nil))
}
