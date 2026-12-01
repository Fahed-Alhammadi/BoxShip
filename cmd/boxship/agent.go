package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/fahed-alhammadi/boxship/internal/agent"
	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// agentStatusPath is where agent mode reports for the health check; tests
// replace it.
var agentStatusPath = agent.StatusFile

// runAgent runs agent mode until ctx is cancelled. It reads only the agent
// variables (BOXSHIP_SERVER_URL, BOXSHIP_JOIN_TOKEN, BOXSHIP_ALLOW_INSECURE_AGENT,
// BOXSHIP_SERVER_CA, plus BOXSHIP_DATA_DIR, BOXSHIP_DOCKER_HOST and BOXSHIP_STACKS_DIR). The
// log level comes from the server once connected (info until then). The
// agent serves the stacks API with the local runner on BOXSHIP_STACKS_DIR; the
// `docker compose` it runs gets none of these variables.
func runAgent(ctx context.Context, getenv func(string) string) error {
	cfg, err := agent.LoadConfig(getenv)
	if err != nil {
		return err
	}
	level := new(slog.LevelVar)
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	// A missing engine does not stop the agent: the server shows the
	// engine as unreachable while the tunnel stays up.
	api, err := docker.NewClient(cfg.DockerHost)
	if err != nil {
		logger.Error("docker client", "err", err)
		api = docker.Unavailable(err)
	}
	a := &agent.Agent{
		Config:     cfg,
		Docker:     api,
		Logger:     logger,
		Level:      level,
		StatusPath: agentStatusPath,
	}
	return a.Run(ctx)
}
