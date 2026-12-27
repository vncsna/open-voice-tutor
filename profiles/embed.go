// Package profiles embeds the built-in tutoring profiles that ship inside the
// voice-tutor binary.
package profiles

import "embed"

// Builtin contains every built-in profile JSON file.
//
//go:embed *.json
var Builtin embed.FS
