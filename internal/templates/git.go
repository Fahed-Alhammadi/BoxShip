package templates

// The one-time fetch of a stack template's compose file. There is no Git
// client (no binary, no library, no clone): the file is read over HTTPS
// from the forge's raw-file address, through the guarded client.
//
//   - github.com: https://raw.githubusercontent.com/<owner>/<repo>/<ref|HEAD>/<file>
//   - gitlab.com and unknown hosts: https://<host>/<namespace>/<repo>/-/raw/<ref|HEAD>/<file>
//   - codeberg.org, and unknown hosts after a GitLab-style 404:
//     https://<host>/api/v1/repos/<owner>/<repo>/raw/<file>[?ref=<ref>] (Gitea, Forgejo)

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/safefetch"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// rawURLs lists the addresses to try, in order; each later one only after
// a 404 from the one before.
func rawURLs(r validate.RepoRef) []string {
	ref := r.Ref
	if ref == "" {
		ref = "HEAD"
	}
	file := escapePath(r.File)
	ns := escapePath(r.Namespace)
	repo := url.PathEscape(r.Repo)
	gitlab := "https://" + r.Host + "/" + ns + "/" + repo + "/-/raw/" + escapePath(ref) + "/" + file
	gitea := "https://" + r.Host + "/api/v1/repos/" + ns + "/" + repo + "/raw/" + file
	if r.Ref != "" {
		gitea += "?ref=" + url.QueryEscape(r.Ref)
	}
	switch r.Host {
	case "github.com", "www.github.com":
		return []string{"https://raw.githubusercontent.com/" + ns + "/" + repo + "/" + escapePath(ref) + "/" + file}
	case "gitlab.com":
		return []string{gitlab}
	case "codeberg.org":
		return []string{gitea}
	}
	return []string{gitlab, gitea}
}

func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// FetchError is a failed compose file fetch, with a message for the user.
type FetchError struct {
	Host string
	Err  error
}

func (e *FetchError) Error() string {
	return fmt.Sprintf("could not fetch the compose file from %s (%v); paste it into a new stack instead", e.Host, e.Err)
}

func (e *FetchError) Unwrap() error { return e.Err }

// FetchStackFile fetches r's compose file once (o.MaxBytes is the stack
// file limit) and returns it as text: UTF-8, no NUL. Every failure is a
// *FetchError.
func FetchStackFile(ctx context.Context, r Repo, o safefetch.Options) (string, error) {
	return fetchStackFile(ctx, r, o, defaultFetch)
}

func fetchStackFile(ctx context.Context, r Repo, o safefetch.Options, fetch Fetcher) (string, error) {
	raw := r.URL
	if r.Ref != "" {
		raw += "#" + r.Ref
	}
	ref, err := validate.TemplateRepo(raw, r.Stackfile)
	if err != nil {
		host := r.URL
		if u, perr := url.Parse(r.URL); perr == nil && u.Host != "" {
			host = u.Host
		}
		return "", &FetchError{Host: host, Err: err}
	}
	if o.MaxBytes <= 0 {
		return "", &FetchError{Host: ref.Host, Err: errors.New("no size limit")}
	}
	var lastErr error
	for _, u := range rawURLs(ref) {
		data, err := fetch(ctx, u, o)
		if err == nil {
			if err := validate.StackText(string(data), o.MaxBytes); err != nil {
				return "", &FetchError{Host: ref.Host, Err: fmt.Errorf("the file %v", err)}
			}
			if strings.TrimSpace(string(data)) == "" {
				return "", &FetchError{Host: ref.Host, Err: errors.New("the file is empty")}
			}
			return string(data), nil
		}
		lastErr = err
		var se *safefetch.StatusError
		if !errors.As(err, &se) || se.Status != 404 {
			break
		}
	}
	return "", &FetchError{Host: ref.Host, Err: lastErr}
}
