package docker

import (
	"context"
	"encoding/json"
	"time"
)

// Networks is network management. ConnectNetwork and DisconnectNetwork are
// also used by recreate (Task 9) to reconnect extra networks.
type Networks interface {
	// ListNetworks lists every network with the number of containers
	// attached to it.
	ListNetworks(ctx context.Context) ([]NetworkSummary, error)
	// InspectNetwork accepts an ID, an ID prefix or a name.
	InspectNetwork(ctx context.Context, netID string) (NetworkDetails, error)
	// CreateNetwork creates a network and returns its ID and the engine's
	// warnings.
	CreateNetwork(ctx context.Context, c NetworkCreate) (id string, warnings []string, err error)
	// RemoveNetwork removes a network. A network that still has containers,
	// or a built-in one, is ErrConflict.
	RemoveNetwork(ctx context.Context, netID string) error
	// ConnectNetwork attaches a container to a network (netID: ID or name).
	ConnectNetwork(ctx context.Context, netID string, c NetworkConnect) error
	// DisconnectNetwork detaches a container from a network.
	DisconnectNetwork(ctx context.Context, netID, container string, force bool) error
	// PruneNetworks removes every unused network.
	PruneNetworks(ctx context.Context) (PruneReport, error)
}

// NetworkSummary is one row of the network list.
type NetworkSummary struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Scope      string            `json:"scope"`
	Internal   bool              `json:"internal"`
	Attachable bool              `json:"attachable"`
	EnableIPv6 bool              `json:"enableIPv6"`
	Predefined bool              `json:"predefined"` // bridge, host or none
	Subnets    []IPAMConfig      `json:"subnets"`
	Containers int               `json:"containers"`
	Created    time.Time         `json:"created"`
	Labels     map[string]string `json:"labels"`
	Options    map[string]string `json:"options"`
}

// IPAMConfig is one address pool of a network.
type IPAMConfig struct {
	Subnet  string `json:"subnet"`
	Gateway string `json:"gateway"`
	IPRange string `json:"ipRange"`
}

// NetworkEndpoint is one container attached to a network.
type NetworkEndpoint struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	IPv4 string `json:"ipv4"` // CIDR form, as the engine reports it
	IPv6 string `json:"ipv6"`
	MAC  string `json:"mac"`
}

// NetworkDetails is one network's inspect result: a summary and its
// attached containers for code, and the engine's own JSON for "Inspect".
type NetworkDetails struct {
	Summary    NetworkSummary
	Containers []NetworkEndpoint
	Raw        json.RawMessage
}

// NetworkCreate is a network create request.
type NetworkCreate struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Internal   bool              `json:"internal"`
	Attachable bool              `json:"attachable"`
	EnableIPv6 bool              `json:"enableIPv6"`
	IPAM       []IPAMConfig      `json:"ipam"`
	Options    map[string]string `json:"options"`
	Labels     map[string]string `json:"labels"`
}

// NetworkConnect is the body of a connect: the container (ID or name), its
// extra DNS aliases and optional static addresses.
type NetworkConnect struct {
	Container string   `json:"container"`
	Aliases   []string `json:"aliases"`
	IPv4      string   `json:"ipv4"`
	IPv6      string   `json:"ipv6"`
}

// PredefinedNetwork reports whether name is one of the networks the engine
// creates itself and never lets anyone remove.
func PredefinedNetwork(name string) bool {
	return name == "bridge" || name == "host" || name == "none"
}

func (u unavailable) ListNetworks(context.Context) ([]NetworkSummary, error) { return nil, u.err }
func (u unavailable) InspectNetwork(context.Context, string) (NetworkDetails, error) {
	return NetworkDetails{}, u.err
}
func (u unavailable) CreateNetwork(context.Context, NetworkCreate) (string, []string, error) {
	return "", nil, u.err
}
func (u unavailable) RemoveNetwork(context.Context, string) error { return u.err }
func (u unavailable) ConnectNetwork(context.Context, string, NetworkConnect) error {
	return u.err
}
func (u unavailable) DisconnectNetwork(context.Context, string, string, bool) error {
	return u.err
}
func (u unavailable) PruneNetworks(context.Context) (PruneReport, error) {
	return PruneReport{}, u.err
}
