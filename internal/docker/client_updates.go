package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// DistributionInspect calls the engine itself instead of through the SDK:
// the SDK puts the reference into the path unchecked and decodes the answer
// without a bound. Here the reference is parsed first and the answer is
// read up to MaxDistributionAnswer.
func (s *sdkClient) DistributionInspect(ctx context.Context, ref string, o PullOptions) (DistributionInfo, error) {
	named, err := validate.ImageRef(ref)
	if err != nil {
		return DistributionInfo{}, NewError(ErrInvalid, "invalid image reference")
	}
	var hdr http.Header
	if o.RegistryAuth != "" {
		hdr = http.Header{registry.AuthHeader: {o.RegistryAuth}}
	}
	resp, err := s.engineGet(ctx, "/distribution/"+named.String()+"/json", nil, hdr)
	if err != nil {
		return DistributionInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return DistributionInfo{}, distributionError(resp)
	}
	return decodeDistribution(resp.Body)
}

// decodeDistribution reads the engine's answer (at most
// MaxDistributionAnswer bytes) and checks the digest.
func decodeDistribution(r io.Reader) (DistributionInfo, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxDistributionAnswer+1))
	if err != nil {
		return DistributionInfo{}, err
	}
	if len(b) > MaxDistributionAnswer {
		return DistributionInfo{}, ErrMessageTooLarge
	}
	var d registry.DistributionInspect
	if err := json.Unmarshal(b, &d); err != nil {
		return DistributionInfo{}, fmt.Errorf("engine distribution answer: %w", err)
	}
	info := DistributionInfo{Digest: d.Descriptor.Digest.String(), MediaType: d.Descriptor.MediaType}
	if !validate.Digest(info.Digest) {
		return DistributionInfo{}, errors.New("the engine reported an invalid digest")
	}
	if len(info.MediaType) > 256 {
		info.MediaType = ""
	}
	for _, p := range d.Platforms {
		if len(info.Platforms) >= MaxDistributionPlatforms {
			break
		}
		name := p.OS + "/" + p.Architecture
		if p.Variant != "" {
			name += "/" + p.Variant
		}
		if len(name) <= 64 && validate.LabelValue(name) {
			info.Platforms = append(info.Platforms, name)
		}
	}
	return info, nil
}

// distributionError maps an engine error answer of the distribution
// endpoint to an error kind, keeping the engine's message.
func distributionError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var m struct {
		Message string `json:"message"`
	}
	msg := strings.TrimSpace(string(b))
	if json.Unmarshal(b, &m) == nil && m.Message != "" {
		msg = m.Message
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	if len(msg) > 1024 {
		msg = strings.ToValidUTF8(msg[:1024], "")
	}
	msg = "Error response from daemon: " + msg
	return &kindError{kind: registryErrorKind(resp.StatusCode, msg), msg: msg}
}

// registryErrorKind classifies a registry answer by status and text.
func registryErrorKind(status int, msg string) error {
	low := strings.ToLower(msg)
	switch {
	case status == http.StatusTooManyRequests || strings.Contains(low, "toomanyrequests") || strings.Contains(low, "too many requests"):
		return ErrRateLimited
	case status == http.StatusUnauthorized || status == http.StatusForbidden ||
		strings.Contains(low, "unauthorized") || strings.Contains(low, "denied") || strings.Contains(low, "authentication required"):
		return ErrUnauthorized
	case status == http.StatusNotFound || strings.Contains(low, "manifest unknown") || strings.Contains(low, "not found"):
		return ErrNotFound
	case status == http.StatusBadRequest:
		return ErrInvalid
	}
	return errEngine
}

// errEngine is the kind of an engine error of no known kind.
var errEngine = errors.New("engine error")

// engineGet sends one GET to the engine through the SDK client's own
// dialer (the capped tunnel dialer for remote hosts), with the negotiated
// API version prefix.
func (s *sdkClient) engineGet(ctx context.Context, p string, q url.Values, hdr http.Header) (*http.Response, error) {
	_, _ = s.c.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true})
	base := ""
	if u, err := client.ParseHostURL(s.c.DaemonHost()); err == nil && u.Scheme == "tcp" {
		base = u.Path
	}
	if v := s.c.ClientVersion(); v != "" {
		p = "/v" + strings.TrimPrefix(v, "v") + p
	}
	u := url.URL{Scheme: "http", Host: "docker", Path: path.Join("/", base, p), RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	for k, vs := range hdr {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	dial := s.c.Dialer()
	hc := &http.Client{Transport: &http.Transport{
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableKeepAlives: true,
	}}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("engine: %w", err)
	}
	return resp, nil
}

func (s *sdkClient) ImageMeta(ctx context.Context, ref string) (ImageMeta, error) {
	res, err := s.c.ImageInspect(ctx, ref)
	if err != nil {
		return ImageMeta{}, mapErr(err)
	}
	m := ImageMeta{ID: res.ID, RepoTags: realTags(res.RepoTags), RepoDigests: realTags(res.RepoDigests),
		OS: res.Os, Arch: res.Architecture}
	if res.Config != nil {
		m.Labels = res.Config.Labels
	}
	return boundImageMeta(m), nil
}

func (s *sdkClient) ImageManifests(ctx context.Context, ref string) ([]ImageManifest, error) {
	res, err := s.c.ImageInspect(ctx, ref, client.ImageInspectWithManifests(true))
	if err != nil {
		if strings.Contains(err.Error(), "requires API version") {
			return nil, nil // an engine before API 1.48 has no manifests to report
		}
		return nil, mapErr(err)
	}
	var out []ImageManifest
	for _, m := range res.Manifests {
		if len(out) >= MaxImageManifests {
			break
		}
		im := ImageManifest{Digest: m.ID, Image: m.Kind == image.ManifestKindImage, Available: m.Available}
		if m.ImageData != nil {
			pl := m.ImageData.Platform
			im.Platform = Platform{OS: pl.OS, Arch: pl.Architecture, Variant: pl.Variant}
		}
		out = append(out, im)
	}
	return out, nil
}

func (s *sdkClient) ExecRun(ctx context.Context, id string, cmd []string) (int, error) {
	if err := validate.ExecCmd(cmd); err != nil {
		return 0, NewError(ErrInvalid, err.Error())
	}
	created, err := s.c.ExecCreate(ctx, id, client.ExecCreateOptions{Privileged: false, Cmd: cmd})
	if err != nil {
		return 0, mapErr(err)
	}
	if _, err := s.c.ExecStart(ctx, created.ID, client.ExecStartOptions{Detach: true}); err != nil {
		return 0, mapErr(err)
	}
	for {
		res, err := s.c.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
		if err != nil {
			return 0, mapErr(err)
		}
		if !res.Running {
			return res.ExitCode, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
