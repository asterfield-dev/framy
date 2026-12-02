// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKeyInfoReadsWhatTheKeyHasSpent(t *testing.T) {
	const key = "sk-or-v1-abcdef0123456789wxyz"
	var auth, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		fmt.Fprint(w, `{"data":{"label":"sk-or-v1-abc...xyz","usage":1.25,"limit":5,"limit_remaining":3.75,"is_free_tier":false}}`)
	}))
	defer srv.Close()
	info, err := ReadKeyInfo(context.Background(), srv.Client(), srv.URL, key, "framy-test")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/key" || auth != "Bearer "+key {
		t.Errorf("asked %q with %q", path, auth)
	}
	line := info.String()
	if line != "key ending in wxyz: spent $1.2500 of a limit of $5.0000, $3.7500 left" {
		t.Errorf("line %q", line)
	}
	if strings.Contains(line, key) || strings.Contains(line, "abcdef") {
		t.Errorf("the line shows more of the key than its end: %q", line)
	}
}

func TestKeyInfoWithNoLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":{"usage":0,"limit":null,"limit_remaining":null}}`)
	}))
	defer srv.Close()
	info, err := ReadKeyInfo(context.Background(), srv.Client(), srv.URL, "sk-or-v1-0000", "")
	if err != nil {
		t.Fatal(err)
	}
	if info.LimitUSD != nil || info.RemainingUSD != nil || info.String() != "key ending in 0000: spent $0.0000, no limit" {
		t.Errorf("%+v %q", info, info.String())
	}
}

func TestKeyInfoRefusedKeyAndNoKeyInTheError(t *testing.T) {
	const key = "sk-or-v1-secretsecretsecret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no "+key, http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := ReadKeyInfo(context.Background(), srv.Client(), srv.URL, key, "")
	if err == nil || strings.Contains(err.Error(), key) {
		t.Errorf("err %v", err)
	}
	// A server that is not there: the transport's error names the URL only,
	// and what is left of the key is taken out all the same.
	_, err = ReadKeyInfo(context.Background(), srv.Client(), "http://127.0.0.1:1/"+key, key, "")
	if err == nil || strings.Contains(err.Error(), key) {
		t.Errorf("err %v", err)
	}
}

func TestLast4OfAShortKeyIsNothing(t *testing.T) {
	if Last4Of("abcd") != "" || Last4Of("sk-or-1234") != "1234" {
		t.Error("Last4Of")
	}
}
