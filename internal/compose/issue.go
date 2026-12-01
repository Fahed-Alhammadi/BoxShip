package compose

// Issue is one validation error or lint warning, at a 1-based line and
// column of compose.yaml (0 when the position is unknown).
type Issue struct {
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Code    string `json:"code,omitempty"` // lint code for warnings ("privileged", "host-mount", …)
	Message string `json:"message"`
}

// Result is the answer of POST /api/hosts/{h}/stacks/validate: errors block
// saving, warnings never do.
type Result struct {
	Errors   []Issue  `json:"errors"`
	Warnings []Issue  `json:"warnings"`
	Services []string `json:"services"`
	Images   []string `json:"images"`
}
