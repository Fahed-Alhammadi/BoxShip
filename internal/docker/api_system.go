package docker

import "context"

// System is engine-wide information.
type System interface {
	Ping(ctx context.Context) (EngineInfo, error)
	// Info is `docker info` (with the API version from `docker version`).
	Info(ctx context.Context) (HostInfo, error)
	// DiskUsage is `docker system df`; it can take seconds on big hosts.
	DiskUsage(ctx context.Context) (DiskUsage, error)
}

func (u unavailable) Ping(context.Context) (EngineInfo, error)     { return EngineInfo{}, u.err }
func (u unavailable) Info(context.Context) (HostInfo, error)       { return HostInfo{}, u.err }
func (u unavailable) DiskUsage(context.Context) (DiskUsage, error) { return DiskUsage{}, u.err }
