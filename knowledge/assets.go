package knowledge

import "embed"

// Files packages only the reviewed research references, never runtime configuration.
//
//go:embed patrol-l1/canonical/*.md patrol-l1/digest/*.md patrol-l1/references/*.md
var Files embed.FS

// CalendarFiles contains manually verified official release schedules.
//
//go:embed calendar/*.json
var CalendarFiles embed.FS
