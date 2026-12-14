// Command notices writes the license texts of the Go code built into the
// boxship binary: the Go standard library and every module the command
// imports. The image build runs it before `go build`, so the text is
// embedded with the web UI and shown under About → Third-party licenses:
//
//	go run ./scripts/notices > internal/webui/dist/licenses/go.txt
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const pkg = "./cmd/boxship"

var licenseFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents)(\.[a-z]+)?$`)

type module struct{ path, version, dir string }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func run() error {
	mods, err := modules()
	if err != nil {
		return err
	}
	goroot := strings.TrimSpace(output("go", "env", "GOROOT"))
	all := append([]module{{path: "Go standard library", version: runtime.Version(), dir: goroot}}, mods...)

	w := bufio.NewWriter(os.Stdout)
	rule := strings.Repeat("=", 72)
	fmt.Fprintf(w, "Server: %d components\n", len(all))
	for _, m := range all {
		texts, err := licenseTexts(m.dir)
		if err != nil {
			return err
		}
		if len(texts) == 0 {
			return fmt.Errorf("%s: no license file in %s", m.path, m.dir)
		}
		fmt.Fprintf(w, "\n%s\n\n%s %s\n\n%s\n", rule, m.path, m.version, strings.Join(texts, "\n\n"))
	}
	return w.Flush()
}

// modules lists the modules (not the main one) that provide packages to the command.
func modules() ([]module, error) {
	out := output("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}", pkg)
	seen := map[string]module{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 3 {
			continue
		}
		if f[2] == "" {
			return nil, fmt.Errorf("%s: module not downloaded (run go mod download)", f[0])
		}
		seen[f[0]] = module{f[0], f[1], f[2]}
	}
	mods := make([]module, 0, len(seen))
	for _, m := range seen {
		mods = append(mods, m)
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].path < mods[j].path })
	return mods, nil
}

func licenseTexts(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, e := range entries {
		if e.IsDir() || !licenseFile.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		texts = append(texts, string(bytes.TrimSpace(b)))
	}
	return texts, nil
}

func output(name string, args ...string) string {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "notices: %s %s: %v\n", name, strings.Join(args, " "), err)
		os.Exit(1)
	}
	return string(out)
}
