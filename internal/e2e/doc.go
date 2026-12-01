// Package e2e holds the in-process end-to-end tests of multi-host BoxShip:
// the real server (internal/server) with the host hub, real agents
// (internal/agent) connected through real tunnels, and fake engines
// (internal/docker/enginetest, extended in this package's tests with the
// routes the remaining Milestone 2 features need). It has no code of its
// own; everything is in the _test.go files.
package e2e
