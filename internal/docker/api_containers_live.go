package docker

import "context"

// ContainersLive is the container detail page: top (processes) and live
// stats. Inspect and rename are in Containers (shared with other areas).
type ContainersLive interface {
	// ContainerTop lists the container's processes with the engine's
	// default ps arguments (no ps_args are ever passed).
	ContainerTop(ctx context.Context, id string) (Top, error)
	// ContainerStats streams live samples until the container stops
	// (io.EOF), the stream is closed or ctx ends.
	ContainerStats(ctx context.Context, id string) (StatsStream, error)
}

// Top is a container's process table, as `docker top` shows it.
type Top struct {
	Titles    []string   `json:"titles"`
	Processes [][]string `json:"processes"`
}

func (u unavailable) ContainerTop(context.Context, string) (Top, error) { return Top{}, u.err }
func (u unavailable) ContainerStats(context.Context, string) (StatsStream, error) {
	return nil, u.err
}
