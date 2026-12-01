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
// with an Idempotency-Key this machine keeps for
// agentapi.IdempotencyKeyLife, made from the server, the person's token,
// the route and the body: the same command run again within it sends the
// same key, and the server answers with the run the first one started,
// whether that one's answer was lost (exit 6) or not. A 4xx answer forgets
// the key, since nothing started. A command that must start something new
// each time (framy again, framy vary) sends client.NewKey() instead, and is
// not Repeat.
func (x *Exec) Once(ctx context.Context, c *client.Client, req client.Request, out any) error {
	key, file := x.idempotencyKey(c.Base(), req)
	if req.Header == nil {
		req.Header = http.Header{}
	} else {
		req.Header = req.Header.Clone()
	}
	req.Header.Set("Idempotency-Key", key)
	err := c.Do(ctx, req, out)
	var ce *client.Error
	if file != "" && errors.As(err, &ce) && ce.Status >= 400 && ce.Status < 500 {
		_ = config.ForgetKey(file)
	}
	return err
}

// idempotencyKey is the key kept for req, and its file; a fresh key and no
// file when the cache folder cannot keep one, which still makes the
// client's own retries safe.
func (x *Exec) idempotencyKey(server string, req client.Request) (string, string) {
	body, _ := json.Marshal(req.Body)
	tok := sha256.Sum256([]byte(x.authState().token))
	h := sha256.New()
	for _, part := range [][]byte{[]byte(server), tok[:], []byte(req.Method), []byte(req.Path), []byte(req.Query.Encode()), body} {
		h.Write(part)
		h.Write([]byte{0})
	}
	p, err := x.Paths()
	if err != nil {
		return client.NewKey(), ""
	}
	key, file, err := config.IdempotencyKey(p.Keys(), hex.EncodeToString(h.Sum(nil)), x.Env.Now(), agentapi.IdempotencyKeyLife, client.NewKey)
	if err != nil {
		return key, ""
	}
	return key, file
}
