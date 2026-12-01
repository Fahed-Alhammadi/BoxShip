// Package compose checks Docker Compose files on the server: schema
// validation with compose-go, lint warnings, Adopt path rewriting and
// reconstruction of a compose file from running containers. It works on text
// only: it never reads the server's files or environment on behalf of a
// compose file.
package compose
