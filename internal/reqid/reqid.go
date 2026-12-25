// Package reqid names the requests that one request leads to, so that sending it
// again after a crash asks for the same things.
package reqid

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// Child is the id of the request that parent makes for the step that parts name.
// Every part goes in with its length, so no two lists of parts are alike.
func Child(parent string, parts ...string) string {
	var b strings.Builder
	for _, s := range append([]string{parent}, parts...) {
		b.WriteString(strconv.Itoa(len(s)) + ":" + s)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "c-" + hex.EncodeToString(sum[:])[:40]
}
