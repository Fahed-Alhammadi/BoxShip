package docker

import (
	"context"

	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
)

func (s *sdkClient) RegistryLogin(ctx context.Context, a AuthConfig) (string, error) {
	res, err := s.c.RegistryLogin(ctx, client.RegistryLoginOptions{
		Username: a.Username, Password: a.Password, ServerAddress: a.ServerAddress,
	})
	if err != nil {
		return "", mapErr(err)
	}
	return res.Auth.Status, nil
}

// registryAuthConfigs converts build logins to the SDK's type (sent as the
// X-Registry-Config header). The map key is the registry address.
func registryAuthConfigs(in map[string]AuthConfig) map[string]registry.AuthConfig {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]registry.AuthConfig, len(in))
	for k, a := range in {
		addr := a.ServerAddress
		if addr == "" {
			addr = k
		}
		out[k] = registry.AuthConfig{Username: a.Username, Password: a.Password, ServerAddress: addr}
	}
	return out
}
