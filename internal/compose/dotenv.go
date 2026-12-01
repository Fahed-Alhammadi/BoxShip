package compose

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/dotenv"
)

// ParseEnv parses a stack's .env with compose-go's dotenv parser, exactly
// as `docker compose` reads it, but never looks anything up outside the
// file: a bare "NAME" line (inherit from the environment) stays unset, and
// ${VAR} refers only to earlier lines. A syntax error is returned as one
// Issue (with its line when the parser names it) and a nil map.
//
// Written in Phase A so the template area can build .env files; area B2
// owns this file.
func ParseEnv(env string) (map[string]string, []Issue) {
	vars, err := dotenv.UnmarshalWithLookup(env, func(string) (string, bool) { return "", false })
	if err != nil {
		return nil, []Issue{envIssue(err)}
	}
	return vars, nil
}

var reEnvErrLine = regexp.MustCompile(`^line (\d+): `)

func envIssue(err error) Issue {
	msg := err.Error()
	is := Issue{Message: ".env: " + msg}
	if m := reEnvErrLine.FindStringSubmatch(msg); m != nil {
		is.Line, _ = strconv.Atoi(m[1])
		is.Message = ".env: " + msg[len(m[0]):]
	}
	return is
}

// QuoteEnv quotes v as a .env value (double quotes; `\`, `"` and `$`
// escaped) so that ParseEnv("NAME=" + QuoteEnv(v)) gives back exactly v.
// Values with a line break or NUL are refused: a template variable is one
// line.
func QuoteEnv(v string) (string, error) {
	if strings.ContainsAny(v, "\n\r\x00") {
		return "", errors.New("a value must not contain a line break or NUL")
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`)
	return `"` + r.Replace(v) + `"`, nil
}
