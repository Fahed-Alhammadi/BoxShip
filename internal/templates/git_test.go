package templates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/safefetch"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

func TestRawURLs(t *testing.T) {
	for _, c := range []struct {
		url, ref, file string
		want           []string
	}{
		{"https://github.com/owner/repo", "", "compose.yaml",
			[]string{"https://raw.githubusercontent.com/owner/repo/HEAD/compose.yaml"}},
		{"https://github.com/owner/repo.git", "v1.0", "deploy/stack/compose.yml",
			[]string{"https://raw.githubusercontent.com/owner/repo/v1.0/deploy/stack/compose.yml"}},
		{"https://gitlab.com/group/sub/app", "feature/x", "compose.yaml",
			[]string{"https://gitlab.com/group/sub/app/-/raw/feature/x/compose.yaml"}},
		{"https://codeberg.org/owner/app", "", "c.yaml",
			[]string{"https://codeberg.org/api/v1/repos/owner/app/raw/c.yaml"}},
		{"https://codeberg.org/owner/app", "main", "dir/c.yaml",
			[]string{"https://codeberg.org/api/v1/repos/owner/app/raw/dir/c.yaml?ref=main"}},
		{"https://git.example.com:8443/team/app", "v2", "my file.yaml",
			[]string{
				"https://git.example.com:8443/team/app/-/raw/v2/my%20file.yaml",
				"https://git.example.com:8443/api/v1/repos/team/app/raw/my%20file.yaml?ref=v2",
			}},
	} {
		raw := c.url
		if c.ref != "" {
			raw += "#" + c.ref
		}
		r, err := validate.TemplateRepo(raw, c.file)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got := rawURLs(r); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %v\nwant %v", raw, got, c.want)
		}
	}
}

// recorder answers fetches from a map (missing → 404) and records them.
type b4Recorder struct {
	answers map[string]any // string body or error
	urls    []string
}

func (r *b4Recorder) fetch(_ context.Context, url string, _ safefetch.Options) ([]byte, error) {
	r.urls = append(r.urls, url)
	switch a := r.answers[url].(type) {
	case string:
		return []byte(a), nil
	case error:
		return nil, a
	}
	return nil, &safefetch.StatusError{Status: 404}
}

func TestFetchStackFileFallbackOrder(t *testing.T) {
	o := safefetch.Options{MaxBytes: 1024}
	repo := Repo{URL: "https://git.example.com/team/app", Stackfile: "compose.yaml"}
	gitlab := "https://git.example.com/team/app/-/raw/HEAD/compose.yaml"
	gitea := "https://git.example.com/api/v1/repos/team/app/raw/compose.yaml"

	// GitLab style first.
	r := &b4Recorder{answers: map[string]any{gitlab: "services: {}\n", gitea: "wrong"}}
	if got, err := fetchStackFile(context.Background(), repo, o, r.fetch); err != nil || got != "services: {}\n" || len(r.urls) != 1 {
		t.Fatalf("%q %v %v", got, err, r.urls)
	}
	// Gitea after a 404.
	r = &b4Recorder{answers: map[string]any{gitea: "services: {}\n"}}
	if got, err := fetchStackFile(context.Background(), repo, o, r.fetch); err != nil || got != "services: {}\n" || !reflect.DeepEqual(r.urls, []string{gitlab, gitea}) {
		t.Fatalf("%q %v %v", got, err, r.urls)
	}
	// Any other failure stops at once.
	r = &b4Recorder{answers: map[string]any{gitlab: &safefetch.StatusError{Status: 500}, gitea: "services: {}\n"}}
	if _, err := fetchStackFile(context.Background(), repo, o, r.fetch); err == nil || len(r.urls) != 1 {
		t.Fatalf("%v %v", err, r.urls)
	}
	// Both 404 → the paste message, naming the host.
	r = &b4Recorder{}
	_, err := fetchStackFile(context.Background(), repo, o, r.fetch)
	var fe *FetchError
	if !errors.As(err, &fe) || !strings.Contains(err.Error(), "could not fetch the compose file from git.example.com") ||
		!strings.Contains(err.Error(), "paste it into a new stack instead") || len(r.urls) != 2 {
		t.Fatalf("%v %v", err, r.urls)
	}
	// GitHub: one address, no fallback.
	r = &b4Recorder{}
	_, _ = fetchStackFile(context.Background(), Repo{URL: "https://github.com/o/r", Ref: "main", Stackfile: "a/b.yaml"}, o, r.fetch)
	if !reflect.DeepEqual(r.urls, []string{"https://raw.githubusercontent.com/o/r/main/a/b.yaml"}) {
		t.Fatal(r.urls)
	}
}

func TestFetchStackFileContentChecks(t *testing.T) {
	o := safefetch.Options{MaxBytes: 16}
	repo := Repo{URL: "https://github.com/o/r", Stackfile: "c.yaml"}
	u := "https://raw.githubusercontent.com/o/r/HEAD/c.yaml"
	for name, body := range map[string]string{
		"not UTF-8": "services: \xff\xfe",
		"NUL":       "services:\x00",
		"oversize":  strings.Repeat("a", 17),
		"empty":     "  \n",
	} {
		r := &b4Recorder{answers: map[string]any{u: body}}
		if _, err := fetchStackFile(context.Background(), repo, o, r.fetch); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// Invalid repositories never fetch.
	for _, bad := range []Repo{
		{URL: "http://github.com/o/r", Stackfile: "c.yaml"},
		{URL: "https://github.com/o/r", Stackfile: "../c.yaml"},
		{URL: "https://github.com/o/r", Ref: "a..b", Stackfile: "c.yaml"},
		{URL: "https://u:p@github.com/o/r", Stackfile: "c.yaml"},
	} {
		r := &b4Recorder{}
		if _, err := fetchStackFile(context.Background(), bad, o, r.fetch); err == nil || len(r.urls) != 0 {
			t.Errorf("%+v: %v %v", bad, err, r.urls)
		}
	}
	if _, err := fetchStackFile(context.Background(), repo, safefetch.Options{}, (&b4Recorder{}).fetch); err == nil {
		t.Error("no size limit accepted")
	}
}

// The real path goes through safefetch: a TLS test server playing a
// self-hosted Gitea (GitLab-style address 404, API address 200).
func TestFetchStackFileThroughSafefetch(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/repos/team/app/raw/compose.yaml" && r.URL.Query().Get("ref") == "v1" {
			_, _ = w.Write([]byte("services:\n  web:\n    image: nginx\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	restore := safefetch.SetTestConfig(safefetch.TestConfig{
		Roots:         srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		AllowLoopback: true,
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
	})
	defer restore()
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	got, err := FetchStackFile(context.Background(), Repo{URL: "https://example.com:" + port + "/team/app", Ref: "v1", Stackfile: "compose.yaml"},
		safefetch.Options{MaxBytes: 1024})
	if err != nil || !strings.Contains(got, "image: nginx") {
		t.Fatalf("%q %v", got, err)
	}
}
