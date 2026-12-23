// SPDX-License-Identifier: Apache-2.0

package web

import (
	"testing"

	"github.com/asterfield-dev/kit/kittest"
)

// TestMotion holds the site to the rhythm of the kit: app.css has its tokens,
// and no file of the site moves by a duration or a curve of its own. The
// skeleton's pulse (skeleton.css) is outside it: it paints before the sheet is
// there and stops when the page takes over.
func TestMotion(t *testing.T) {
	kittest.Tokens(t, "app/app.css")
	kittest.Styles(t, "app/app.css")
	kittest.Scripts(t, "app/src/*.js")
}
