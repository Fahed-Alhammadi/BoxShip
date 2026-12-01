package docker

import (
	"context"

	"github.com/moby/moby/client"
)

func (s *sdkClient) ContainerTop(ctx context.Context, id string) (Top, error) {
	res, err := s.c.ContainerTop(ctx, id, client.ContainerTopOptions{})
	if err != nil {
		return Top{}, mapErr(err)
	}
	return Top{Titles: res.Titles, Processes: res.Processes}, nil
}

func (s *sdkClient) ContainerStats(ctx context.Context, id string) (StatsStream, error) {
	res, err := s.c.ContainerStats(ctx, id, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		return nil, mapErr(err)
	}
	return newStatsStream(res.Body), nil
}
