package dockertest

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// NetworkState is the fake's state for networks (M2 plan Task 13). It is
// embedded in FakeAPI, so its exported fields are set as f.Field. Methods for
// the docker.Networks interface go in this file and lock f.mu.
type NetworkState struct {
	connects     []NetworkConnectCall
	networks     map[string]*Network // by ID
	networkOrder []string
	// LastNetworkCreate is the most recent CreateNetwork request.
	LastNetworkCreate *docker.NetworkCreate
}

// Network is one stateful fake network.
type Network struct {
	ID         string // filled by AddNetwork/CreateNetwork when empty
	Name       string
	Driver     string // AddNetwork defaults to "bridge"
	Scope      string // AddNetwork defaults to "local"
	Internal   bool
	Attachable bool
	EnableIPv6 bool
	Subnets    []docker.IPAMConfig
	Labels     map[string]string
	Options    map[string]string
	Created    time.Time
	// Containers are the IDs (or names) of the attached containers.
	Containers []string
}

// NetworkConnectCall is one recorded ConnectNetwork call.
type NetworkConnectCall struct {
	Network string
	docker.NetworkConnect
}

// Connects returns every ConnectNetwork call so far, in order.
func (f *FakeAPI) Connects() []NetworkConnectCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.connects)
}

// AddNetwork adds a stateful network and returns its ID.
func (f *FakeAPI) AddNetwork(n Network) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addNetwork(&n)
}

// AddDefaultNetworks adds the engine's built-in bridge, host and none
// networks (bridge with 172.17.0.0/16).
func (f *FakeAPI) AddDefaultNetworks() {
	f.AddNetwork(Network{Name: "bridge", Subnets: []docker.IPAMConfig{{Subnet: "172.17.0.0/16", Gateway: "172.17.0.1"}}})
	f.AddNetwork(Network{Name: "host", Driver: "host"})
	f.AddNetwork(Network{Name: "none", Driver: "null"})
}

// Network returns a copy of the network with this ID, prefix or name.
func (f *FakeAPI) Network(ref string) (Network, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.lookupNetwork(ref)
	if n == nil {
		return Network{}, false
	}
	out := *n
	out.Containers = slices.Clone(n.Containers)
	return out, true
}

func (f *FakeAPI) addNetwork(n *Network) string {
	if n.ID == "" {
		n.ID = f.newID("network")
	}
	if n.Driver == "" {
		n.Driver = "bridge"
	}
	if n.Scope == "" {
		n.Scope = "local"
	}
	if n.Created.IsZero() {
		n.Created = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if f.networks == nil {
		f.networks = make(map[string]*Network)
	}
	f.networks[n.ID] = n
	f.networkOrder = append(f.networkOrder, n.ID)
	return n.ID
}

// lookupNetwork resolves an ID, a name or a unique ID prefix. Caller holds f.mu.
func (f *FakeAPI) lookupNetwork(ref string) *Network {
	if n, ok := f.networks[ref]; ok {
		return n
	}
	var byPrefix *Network
	count := 0
	for _, id := range f.networkOrder {
		n := f.networks[id]
		if n.Name == ref {
			return n
		}
		if ref != "" && strings.HasPrefix(n.ID, ref) {
			byPrefix = n
			count++
		}
	}
	if count == 1 {
		return byPrefix
	}
	return nil
}

func noSuchNetwork(ref string) error {
	return docker.NewError(docker.ErrNotFound, "network "+ref+" not found")
}

func (n *Network) summary() docker.NetworkSummary {
	subnets := slices.Clone(n.Subnets)
	if subnets == nil {
		subnets = []docker.IPAMConfig{}
	}
	return docker.NetworkSummary{
		ID: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope,
		Internal: n.Internal, Attachable: n.Attachable, EnableIPv6: n.EnableIPv6,
		Predefined: docker.PredefinedNetwork(n.Name), Subnets: subnets,
		Containers: len(n.Containers), Created: n.Created, Labels: n.Labels, Options: n.Options,
	}
}

// ListNetworks implements docker.API: the stateful networks sorted by name.
func (f *FakeAPI) ListNetworks(context.Context) ([]docker.NetworkSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("network-list")
	if err := f.fail("ListNetworks"); err != nil {
		return nil, err
	}
	out := []docker.NetworkSummary{}
	for _, id := range f.networkOrder {
		out = append(out, f.networks[id].summary())
	}
	slices.SortFunc(out, func(a, b docker.NetworkSummary) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// InspectNetwork implements docker.API.
func (f *FakeAPI) InspectNetwork(_ context.Context, ref string) (docker.NetworkDetails, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("network-inspect %s", ref)
	if err := f.fail("InspectNetwork"); err != nil {
		return docker.NetworkDetails{}, err
	}
	n := f.lookupNetwork(ref)
	if n == nil {
		return docker.NetworkDetails{}, noSuchNetwork(ref)
	}
	d := docker.NetworkDetails{Summary: n.summary(), Containers: []docker.NetworkEndpoint{}}
	for _, cref := range n.Containers {
		ep := docker.NetworkEndpoint{ID: cref, Name: cref}
		if c := f.lookup(cref); c != nil {
			ep.ID, ep.Name = c.ID, c.Name
		}
		d.Containers = append(d.Containers, ep)
	}
	raw, err := json.Marshal(map[string]any{
		"Name": n.Name, "Id": n.ID, "Driver": n.Driver, "Scope": n.Scope,
		"Internal": n.Internal, "Labels": n.Labels, "Options": n.Options,
	})
	if err != nil {
		return docker.NetworkDetails{}, err
	}
	d.Raw = raw
	return d, nil
}

// CreateNetwork implements docker.API: records "network-create <name>
// <driver>"; a name in use is a conflict.
func (f *FakeAPI) CreateNetwork(_ context.Context, c docker.NetworkCreate) (string, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("network-create %s %s", c.Name, c.Driver)
	cp := c
	f.LastNetworkCreate = &cp
	if err := f.fail("CreateNetwork"); err != nil {
		return "", nil, err
	}
	for _, id := range f.networkOrder {
		if f.networks[id].Name == c.Name {
			return "", nil, docker.NewError(docker.ErrConflict, "network with name "+c.Name+" already exists")
		}
	}
	id := f.addNetwork(&Network{
		Name: c.Name, Driver: c.Driver, Internal: c.Internal, Attachable: c.Attachable,
		EnableIPv6: c.EnableIPv6, Subnets: slices.Clone(c.IPAM), Labels: c.Labels, Options: c.Options,
	})
	return id, nil, nil
}

// RemoveNetwork implements docker.API: records "network-remove <ref>". A
// network with containers is a conflict, like the engine's "has active
// endpoints".
func (f *FakeAPI) RemoveNetwork(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("network-remove %s", ref)
	if err := f.fail("RemoveNetwork"); err != nil {
		return err
	}
	n := f.lookupNetwork(ref)
	if n == nil {
		return noSuchNetwork(ref)
	}
	if docker.PredefinedNetwork(n.Name) {
		return docker.NewError(docker.ErrConflict, n.Name+" is a pre-defined network and cannot be removed")
	}
	if len(n.Containers) > 0 {
		return docker.NewError(docker.ErrConflict, "error while removing network: network "+n.Name+" id "+n.ID+" has active endpoints")
	}
	delete(f.networks, n.ID)
	f.networkOrder = slices.DeleteFunc(f.networkOrder, func(x string) bool { return x == n.ID })
	return nil
}

// PruneNetworks implements docker.API: removes user networks without
// containers; records "network-prune".
func (f *FakeAPI) PruneNetworks(context.Context) (docker.PruneReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("network-prune")
	if err := f.fail("PruneNetworks"); err != nil {
		return docker.PruneReport{}, err
	}
	rep := docker.PruneReport{Deleted: []string{}}
	for _, id := range slices.Clone(f.networkOrder) {
		n := f.networks[id]
		if docker.PredefinedNetwork(n.Name) || len(n.Containers) > 0 {
			continue
		}
		rep.Deleted = append(rep.Deleted, n.Name)
		delete(f.networks, id)
		f.networkOrder = slices.DeleteFunc(f.networkOrder, func(x string) bool { return x == id })
	}
	return rep, nil
}

// ConnectNetwork implements docker.API: records the call (also as
// "connect <net> <container>"), checking that the container exists when the
// fake holds stateful containers. Errs["ConnectNetwork"] injects a failure.
// When the network is a stateful one, the container is added to it.
func (f *FakeAPI) ConnectNetwork(_ context.Context, netID string, c docker.NetworkConnect) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("connect %s %s aliases=%s ipv4=%s", netID, c.Container, strings.Join(c.Aliases, ","), c.IPv4)
	if err := f.fail("ConnectNetwork"); err != nil {
		return err
	}
	if f.strict() && f.lookup(c.Container) == nil {
		return noSuchContainer(c.Container)
	}
	c.Aliases = slices.Clone(c.Aliases)
	f.connects = append(f.connects, NetworkConnectCall{Network: netID, NetworkConnect: c})
	if n := f.lookupNetwork(netID); n != nil {
		ref := c.Container
		if ct := f.lookup(ref); ct != nil {
			ref = ct.ID
		}
		if !slices.Contains(n.Containers, ref) {
			n.Containers = append(n.Containers, ref)
		}
	}
	return nil
}

// DisconnectNetwork implements docker.API: records
// "disconnect <net> <container> force=<bool>". When the network is a
// stateful one, the container is removed from it.
func (f *FakeAPI) DisconnectNetwork(_ context.Context, netID, container string, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("disconnect %s %s force=%t", netID, container, force)
	if err := f.fail("DisconnectNetwork"); err != nil {
		return err
	}
	if f.strict() && f.lookup(container) == nil {
		return noSuchContainer(container)
	}
	if n := f.lookupNetwork(netID); n != nil {
		ids := []string{container}
		if ct := f.lookup(container); ct != nil {
			ids = append(ids, ct.ID, ct.Name)
		}
		n.Containers = slices.DeleteFunc(n.Containers, func(x string) bool { return slices.Contains(ids, x) })
	}
	return nil
}
