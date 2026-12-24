package compose

import "fmt"

// Issue is one validation error or lint warning, at a 1-based line and
// column of compose.yaml (0 when the position is unknown).
type Issue struct {
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Code    string `json:"code,omitempty"` // lint code for warnings ("privileged", "host-mount", …)
	Message string `json:"message"`
}

// Text is the issue on one line, with the file and line it is about.
func (i Issue) Text() string {
	switch {
	case i.Line > 0 && i.Code == CodeEnv:
		return fmt.Sprintf(".env line %d: %s", i.Line, i.Message)
	case i.Line > 0:
		return fmt.Sprintf("compose.yaml line %d: %s", i.Line, i.Message)
	}
	return i.Message
}

// Result is the answer of POST /api/hosts/{h}/stacks/validate: errors block
// saving, warnings never do.
type Result struct {
	Errors   []Issue  `json:"errors"`
	Warnings []Issue  `json:"warnings"`
	Services []string `json:"services"`
	Images   []string `json:"images"`
}
