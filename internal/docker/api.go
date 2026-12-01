// Package docker abstracts the Docker Engine operations BoxShip needs.
//
// The API interface is split per area so that each area lives in its own
// files: api_<area>.go declares the sub-interface and the matching methods of
// unavailable, client_<area>.go implements it on the SDK client, and
// dockertest/fake_<area>.go implements it on the fake.
package docker

// API is the set of engine operations used by the server.
type API interface {
	System
	Containers
	ContainersLive
	ContainersForm
	Exec
	Images
	Networks
	Volumes
	Events
	Registry
	Metrics
	Updates
}

// Unavailable returns an API on which every call fails with err; it backs a
// host whose client could not even be constructed. Its methods are spread
// over the api_<area>.go files.
func Unavailable(err error) API { return unavailable{err} }

type unavailable struct{ err error }

var _ API = unavailable{}
