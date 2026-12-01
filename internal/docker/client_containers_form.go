package docker

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

func (s *sdkClient) CreateRequestOf(ctx context.Context, id string) (CreateRequest, error) {
	res, err := s.c.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return CreateRequest{}, mapErr(err)
	}
	c := res.Container
	req := CreateRequest{Name: strings.TrimPrefix(c.Name, "/"), Config: c.Config, Host: c.HostConfig}
	if c.NetworkSettings != nil && len(c.NetworkSettings.Networks) > 0 {
		req.Networking = &network.NetworkingConfig{EndpointsConfig: c.NetworkSettings.Networks}
	}
	return req, nil
}

func (s *sdkClient) ImageConfig(ctx context.Context, ref string) (*container.Config, error) {
	res, err := s.c.ImageInspect(ctx, ref)
	if err != nil {
		return nil, mapErr(err)
	}
	cfg := &container.Config{}
	if res.Config == nil {
		return cfg, nil
	}
	// The image config (OCI ImageConfig plus Docker's healthcheck) uses the
	// same JSON field names as a container Config.
	b, err := json.Marshal(res.Config)
	if err == nil {
		err = json.Unmarshal(b, cfg)
	}
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func (s *sdkClient) ConnectEndpoint(ctx context.Context, netID, containerID string, ep *network.EndpointSettings) error {
	_, err := s.c.NetworkConnect(ctx, netID, client.NetworkConnectOptions{Container: containerID, EndpointConfig: ep})
	return mapErr(err)
}
