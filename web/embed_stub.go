//go:build !embedweb

package web

import "io/fs"

// Dist returns nil unless built with -tags embedweb (after mise run build:web).
func Dist() fs.FS { return nil }
