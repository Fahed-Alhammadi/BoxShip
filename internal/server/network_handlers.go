package server

import (
	"fmt"
	"net/http"
	"net/netip"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Network limits.
const (
	maxNetworkIPAM    = 4
	maxNetworkAliases = 20
)

// networkDrivers are the drivers a network can be created with. Overlay
// needs Swarm, a non-goal.
var networkDrivers = map[string]bool{"bridge": true, "macvlan": true, "ipvlan": true}

const builtinNetworkMessage = "built-in networks cannot be removed"

func (s *server) handleListNetworks(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	list, err := api.ListNetworks(r.Context())
	if err != nil {
		writeDockerError(w, err, "network")
		return
	}
	if list == nil {
		list = []docker.NetworkSummary{}
	}
	writeJSON(w, http.StatusOK, list)
}

type networkDetailJSON struct {
	docker.NetworkSummary
	Endpoints []docker.NetworkEndpoint `json:"endpoints"`
	Raw       any                      `json:"raw"`
}

func (s *server) handleInspectNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := networkParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	d, err := api.InspectNetwork(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "network")
		return
	}
	eps := d.Containers
	if eps == nil {
		eps = []docker.NetworkEndpoint{}
	}
	writeJSON(w, http.StatusOK, networkDetailJSON{NetworkSummary: d.Summary, Endpoints: eps, Raw: rawEngineJSON(d.Raw)})
}

// validateNetworkCreate checks a create body; it returns the JSON field
// and message of the first problem.
func validateNetworkCreate(c *docker.NetworkCreate) (field, msg string) {
	if !validate.NetworkRef(c.Name) {
		return "name", "name must start with a letter or digit and use only letters, digits, '_', '.' and '-' (at most 128)"
	}
	if c.Driver == "" {
		c.Driver = "bridge"
	}
	if !networkDrivers[c.Driver] {
		return "driver", "driver must be bridge, macvlan or ipvlan"
	}
	if len(c.IPAM) > maxNetworkIPAM {
		return "ipam", fmt.Sprintf("at most %d address pools", maxNetworkIPAM)
	}
	for i, p := range c.IPAM {
		f := fmt.Sprintf("ipam[%d].", i)
		subnet, err := validate.Prefix(p.Subnet)
		if err != nil {
			return f + "subnet", err.Error()
		}
		if p.Gateway != "" {
			gw, err := validate.Addr(p.Gateway)
			if err != nil {
				return f + "gateway", err.Error()
			}
			if !validate.AddrIn(gw, subnet) {
				return f + "gateway", "gateway must be inside the subnet"
			}
		}
		if p.IPRange != "" {
			rng, err := validate.Prefix(p.IPRange)
			if err != nil {
				return f + "ipRange", err.Error()
			}
			if !validate.PrefixWithin(rng, subnet) {
				return f + "ipRange", "IP range must be inside the subnet"
			}
		}
		if subnet.Addr().Is6() && !c.EnableIPv6 {
			return f + "subnet", "an IPv6 subnet needs IPv6 enabled"
		}
	}
	if k, err := validate.Labels(c.Options); err != nil {
		return "options." + k, err.Error()
	}
	if k, err := validate.Labels(c.Labels); err != nil {
		return "labels." + k, err.Error()
	}
	if (c.Driver == "macvlan" || c.Driver == "ipvlan") && c.Options["parent"] == "" {
		return "options.parent", c.Driver + " needs the parent option (the host interface, e.g. eth0)"
	}
	return "", ""
}

func (s *server) handleCreateNetwork(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	var c docker.NetworkCreate
	if !decodeJSON(w, r, maxSpecBody, &c) {
		return
	}
	if field, msg := validateNetworkCreate(&c); field != "" {
		writeFieldError(w, field, msg)
		return
	}
	id, warnings, err := api.CreateNetwork(r.Context(), c)
	if err != nil {
		writeDockerError(w, err, "network")
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "warnings": warnings})
}

func (s *server) handleRemoveNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := networkParam(w, r)
	if !ok {
		return
	}
	if docker.PredefinedNetwork(id) {
		writeError(w, http.StatusConflict, builtinNetworkMessage)
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	// An ID (or prefix) may still name a built-in network.
	d, err := api.InspectNetwork(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "network")
		return
	}
	if docker.PredefinedNetwork(d.Summary.Name) {
		writeError(w, http.StatusConflict, builtinNetworkMessage)
		return
	}
	if err := api.RemoveNetwork(r.Context(), d.Summary.ID); err != nil {
		writeDockerError(w, err, "network")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ipInNetwork checks a static address against the network's subnets of the
// same family.
func ipInNetwork(s string, v6 bool, subnets []docker.IPAMConfig) (netip.Addr, string) {
	a, err := validate.Addr(s)
	if err != nil {
		return a, err.Error()
	}
	if a.Is6() != v6 || a.Is4In6() {
		if v6 {
			return a, "not an IPv6 address"
		}
		return a, "not an IPv4 address"
	}
	for _, sn := range subnets {
		if p, err := netip.ParsePrefix(sn.Subnet); err == nil && validate.AddrIn(a, p) {
			return a, ""
		}
	}
	return a, "address is not inside a subnet of this network"
}

func (s *server) handleConnectNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := networkParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	var c docker.NetworkConnect
	if !decodeJSON(w, r, maxSmallBody, &c) {
		return
	}
	if !validate.ContainerRef(c.Container) {
		writeFieldError(w, "container", "invalid container id")
		return
	}
	if len(c.Aliases) > maxNetworkAliases {
		writeFieldError(w, "aliases", fmt.Sprintf("at most %d aliases", maxNetworkAliases))
		return
	}
	for i, a := range c.Aliases {
		if !validate.ContainerRef(a) {
			writeFieldError(w, fmt.Sprintf("aliases[%d]", i), "invalid alias")
			return
		}
	}
	if c.IPv4 != "" || c.IPv6 != "" {
		d, err := api.InspectNetwork(r.Context(), id)
		if err != nil {
			writeDockerError(w, err, "network")
			return
		}
		if c.IPv4 != "" {
			if _, msg := ipInNetwork(c.IPv4, false, d.Summary.Subnets); msg != "" {
				writeFieldError(w, "ipv4", msg)
				return
			}
		}
		if c.IPv6 != "" {
			if _, msg := ipInNetwork(c.IPv6, true, d.Summary.Subnets); msg != "" {
				writeFieldError(w, "ipv6", msg)
				return
			}
		}
	}
	if err := api.ConnectNetwork(r.Context(), id, c); err != nil {
		writeDockerError(w, err, "network")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleDisconnectNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := networkParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	var body struct {
		Container string `json:"container"`
		Force     bool   `json:"force"`
	}
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	if !validate.ContainerRef(body.Container) {
		writeFieldError(w, "container", "invalid container id")
		return
	}
	// Disconnecting BoxShip's own container could cut off the UI.
	if s.refuseSelf(w, r, api, body.Container) {
		return
	}
	if err := api.DisconnectNetwork(r.Context(), id, body.Container, body.Force); err != nil {
		writeDockerError(w, err, "network")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handlePruneNetworks(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	rep, err := api.PruneNetworks(r.Context())
	if err != nil {
		writeDockerError(w, err, "network")
		return
	}
	if rep.Deleted == nil {
		rep.Deleted = []string{}
	}
	writeJSON(w, http.StatusOK, rep)
}
