package docker

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

func (s *sdkClient) ListNetworks(ctx context.Context) ([]NetworkSummary, error) {
	res, err := s.c.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return nil, mapErr(err)
	}
	// The list endpoint does not say which containers use a network; one
	// container list (instead of an inspect per network) does.
	counts := map[string]int{}
	if cl, err := s.c.ContainerList(ctx, client.ContainerListOptions{All: true}); err == nil {
		for _, c := range cl.Items {
			if c.NetworkSettings == nil {
				continue
			}
			for name, ep := range c.NetworkSettings.Networks {
				key := name
				if ep != nil && ep.NetworkID != "" {
					key = ep.NetworkID
				}
				counts[key]++
			}
		}
	}
	out := make([]NetworkSummary, 0, len(res.Items))
	for _, n := range res.Items {
		sum := networkSummaryOf(n.Network)
		if c, ok := counts[n.ID]; ok {
			sum.Containers = c
		} else {
			sum.Containers = counts[n.Name]
		}
		out = append(out, sum)
	}
	slices.SortFunc(out, func(a, b NetworkSummary) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func networkSummaryOf(n network.Network) NetworkSummary {
	sum := NetworkSummary{
		ID: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope,
		Internal: n.Internal, Attachable: n.Attachable, EnableIPv6: n.EnableIPv6,
		Predefined: PredefinedNetwork(n.Name), Created: n.Created.UTC(),
		Labels: n.Labels, Options: n.Options, Subnets: []IPAMConfig{},
	}
	for _, c := range n.IPAM.Config {
		ic := IPAMConfig{}
		if c.Subnet.IsValid() {
			ic.Subnet = c.Subnet.String()
		}
		if c.Gateway.IsValid() {
			ic.Gateway = c.Gateway.String()
		}
		if c.IPRange.IsValid() {
			ic.IPRange = c.IPRange.String()
		}
		sum.Subnets = append(sum.Subnets, ic)
	}
	return sum
}

func (s *sdkClient) InspectNetwork(ctx context.Context, netID string) (NetworkDetails, error) {
	res, err := s.c.NetworkInspect(ctx, netID, client.NetworkInspectOptions{})
	if err != nil {
		return NetworkDetails{}, mapErr(err)
	}
	d := NetworkDetails{Summary: networkSummaryOf(res.Network.Network), Raw: res.Raw, Containers: []NetworkEndpoint{}}
	for id, ep := range res.Network.Containers {
		e := NetworkEndpoint{ID: id, Name: ep.Name, MAC: ep.MacAddress.String()}
		if ep.IPv4Address.IsValid() {
			e.IPv4 = ep.IPv4Address.String()
		}
		if ep.IPv6Address.IsValid() {
			e.IPv6 = ep.IPv6Address.String()
		}
		d.Containers = append(d.Containers, e)
	}
	slices.SortFunc(d.Containers, func(a, b NetworkEndpoint) int { return cmp.Compare(a.Name, b.Name) })
	d.Summary.Containers = len(d.Containers)
	return d, nil
}

func (s *sdkClient) CreateNetwork(ctx context.Context, c NetworkCreate) (string, []string, error) {
	opts := client.NetworkCreateOptions{
		Driver: c.Driver, Internal: c.Internal, Attachable: c.Attachable,
		Options: c.Options, Labels: c.Labels,
	}
	if c.EnableIPv6 {
		v := true
		opts.EnableIPv6 = &v
	}
	if len(c.IPAM) > 0 {
		ipam := &network.IPAM{Driver: "default"}
		for _, p := range c.IPAM {
			var cfg network.IPAMConfig
			var err error
			if cfg.Subnet, err = parsePrefix(p.Subnet); err != nil {
				return "", nil, err
			}
			if cfg.IPRange, err = parsePrefix(p.IPRange); err != nil {
				return "", nil, err
			}
			if p.Gateway != "" {
				if cfg.Gateway, err = netip.ParseAddr(p.Gateway); err != nil {
					return "", nil, NewError(ErrInvalid, fmt.Sprintf("invalid gateway %q", p.Gateway))
				}
			}
			ipam.Config = append(ipam.Config, cfg)
		}
		opts.IPAM = ipam
	}
	res, err := s.c.NetworkCreate(ctx, c.Name, opts)
	if err != nil {
		return "", nil, mapErr(err)
	}
	return res.ID, res.Warning, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if s == "" {
		return netip.Prefix{}, nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, NewError(ErrInvalid, fmt.Sprintf("invalid subnet %q", s))
	}
	return p, nil
}

func (s *sdkClient) RemoveNetwork(ctx context.Context, netID string) error {
	_, err := s.c.NetworkRemove(ctx, netID, client.NetworkRemoveOptions{})
	// The engine answers 403 for "has active endpoints" and for built-in
	// networks; both are conflicts with the network's state.
	if err != nil && cerrdefs.IsPermissionDenied(err) {
		return &kindError{kind: ErrConflict, msg: err.Error()}
	}
	return mapErr(err)
}

func (s *sdkClient) ConnectNetwork(ctx context.Context, netID string, c NetworkConnect) error {
	ep := &network.EndpointSettings{Aliases: c.Aliases}
	if c.IPv4 != "" || c.IPv6 != "" {
		ep.IPAMConfig = &network.EndpointIPAMConfig{}
		if c.IPv4 != "" {
			a, err := netip.ParseAddr(c.IPv4)
			if err != nil {
				return NewError(ErrInvalid, fmt.Sprintf("invalid IPv4 address %q", c.IPv4))
			}
			ep.IPAMConfig.IPv4Address = a
		}
		if c.IPv6 != "" {
			a, err := netip.ParseAddr(c.IPv6)
			if err != nil {
				return NewError(ErrInvalid, fmt.Sprintf("invalid IPv6 address %q", c.IPv6))
			}
			ep.IPAMConfig.IPv6Address = a
		}
	}
	_, err := s.c.NetworkConnect(ctx, netID, client.NetworkConnectOptions{Container: c.Container, EndpointConfig: ep})
	return mapErr(err)
}

func (s *sdkClient) DisconnectNetwork(ctx context.Context, netID, container string, force bool) error {
	_, err := s.c.NetworkDisconnect(ctx, netID, client.NetworkDisconnectOptions{Container: container, Force: force})
	return mapErr(err)
}

func (s *sdkClient) PruneNetworks(ctx context.Context) (PruneReport, error) {
	res, err := s.c.NetworkPrune(ctx, client.NetworkPruneOptions{})
	if err != nil {
		return PruneReport{}, mapErr(err)
	}
	deleted := res.Report.NetworksDeleted
	if deleted == nil {
		deleted = []string{}
	}
	return PruneReport{Deleted: deleted}, nil
}
