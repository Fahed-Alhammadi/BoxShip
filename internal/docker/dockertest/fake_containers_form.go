package dockertest

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// FormState is the fake's state for the create form and recreate (M2 plan
// Tasks 8-9). It is embedded in FakeAPI.
type FormState struct {
	// ImageConfigs holds an image's own config by image ID (as AddImage
	// returned it). ImageConfig returns an empty config for a known image
	// without an entry.
	ImageConfigs map[string]*container.Config

	endpointConnects []EndpointConnectCall
}

// EndpointConnectCall is one recorded ConnectEndpoint call.
type EndpointConnectCall struct {
	Network   string
	Container string
	Endpoint  network.EndpointSettings
}

// EndpointConnects returns every ConnectEndpoint call so far, in order.
func (f *FakeAPI) EndpointConnects() []EndpointConnectCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.endpointConnects)
}

// CreateRequestOf implements docker.API: a deep copy of the container's
// stored create request (records "create-request-of <id>"). A container
// added without Req gets a minimal one from its Image and Labels.
// Errs["CreateRequestOf"] injects a failure.
func (f *FakeAPI) CreateRequestOf(_ context.Context, id string) (docker.CreateRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("create-request-of %s", id)
	if err := f.fail("CreateRequestOf"); err != nil {
		return docker.CreateRequest{}, err
	}
	c := f.lookup(id)
	if c == nil {
		return docker.CreateRequest{}, noSuchContainer(id)
	}
	req := cloneRequest(c.Req)
	req.Name = c.Name
	if req.Config == nil {
		req.Config = &container.Config{Image: c.Image, Labels: c.Labels}
	}
	if req.Host == nil {
		req.Host = &container.HostConfig{}
	}
	return req, nil
}

// ImageConfig implements docker.API: a copy of ImageConfigs[image ID] for a
// known image (by ID or tag), else "No such image". Records
// "image-config <ref>"; Errs["ImageConfig"] injects a failure.
func (f *FakeAPI) ImageConfig(_ context.Context, ref string) (*container.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("image-config %s", ref)
	if err := f.fail("ImageConfig"); err != nil {
		return nil, err
	}
	img := f.findImage(ref)
	if img == nil {
		return nil, docker.NewError(docker.ErrNotFound, "No such image: "+ref)
	}
	out := &container.Config{}
	if cfg := f.ImageConfigs[img.ID]; cfg != nil {
		b, err := json.Marshal(cfg)
		if err == nil {
			err = json.Unmarshal(b, out)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ConnectEndpoint implements docker.API: records
// "connect-endpoint <net> <container> aliases=a,b ipv4=x" and keeps a copy
// of the endpoint (EndpointConnects). Errs["ConnectEndpoint"] injects a
// failure.
func (f *FakeAPI) ConnectEndpoint(_ context.Context, netID, containerID string, ep *network.EndpointSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var e network.EndpointSettings
	if ep != nil {
		b, err := json.Marshal(ep)
		if err == nil {
			err = json.Unmarshal(b, &e)
		}
		if err != nil {
			return err
		}
	}
	ipv4 := ""
	if e.IPAMConfig != nil && e.IPAMConfig.IPv4Address.IsValid() {
		ipv4 = e.IPAMConfig.IPv4Address.String()
	}
	f.record("connect-endpoint %s %s aliases=%s ipv4=%s", netID, containerID, strings.Join(e.Aliases, ","), ipv4)
	if err := f.fail("ConnectEndpoint"); err != nil {
		return err
	}
	if f.strict() && f.lookup(containerID) == nil {
		return noSuchContainer(containerID)
	}
	f.endpointConnects = append(f.endpointConnects, EndpointConnectCall{Network: netID, Container: containerID, Endpoint: e})
	return nil
}
