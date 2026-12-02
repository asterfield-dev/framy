// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// KeyInfo is what OpenRouter says of a key at GET /key, which costs nothing:
// the command shows it before a cent is spent, so the owner sees whose key
// it is about to spend.
type KeyInfo struct {
	// Last4 are the key's last four characters, the only part ever shown.
	Last4 string
	// UsageUSD is what the key has spent; LimitUSD its cap, nil for none, and
	// RemainingUSD what is left of it, nil when there is no cap.
	UsageUSD     float64
	LimitUSD     *float64
	RemainingUSD *float64
}

// Last4Of is the last four characters of a key, and nothing for a shorter one.
func Last4Of(key string) string {
	if len(key) < 8 {
		return ""
	}
	return key[len(key)-4:]
}

// ReadKeyInfo asks OpenRouter about the key. An error never carries the key.
func ReadKeyInfo(ctx context.Context, h *http.Client, base, key, userAgent string) (KeyInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/key", nil)
	if err != nil {
		return KeyInfo{}, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := h.Do(req)
	if err != nil {
		return KeyInfo{}, redact(err, key)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return KeyInfo{}, fmt.Errorf("OpenRouter's key check answered %s", resp.Status)
	}
	var body struct {
		Data struct {
			Usage          float64  `json:"usage"`
			Limit          *float64 `json:"limit"`
			LimitRemaining *float64 `json:"limit_remaining"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return KeyInfo{}, errors.New("OpenRouter's key check answered something else than JSON")
	}
	return KeyInfo{Last4: Last4Of(key), UsageUSD: body.Data.Usage, LimitUSD: body.Data.Limit, RemainingUSD: body.Data.LimitRemaining}, nil
}

// String is the line the command prints.
func (k KeyInfo) String() string {
	line := fmt.Sprintf("key ending in %s: spent $%.4f", k.Last4, k.UsageUSD)
	switch {
	case k.LimitUSD == nil:
		return line + ", no limit"
	case k.RemainingUSD == nil:
		return line + fmt.Sprintf(" of a limit of $%.4f", *k.LimitUSD)
	}
	return line + fmt.Sprintf(" of a limit of $%.4f, $%.4f left", *k.LimitUSD, *k.RemainingUSD)
}
