package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// secretFileLimit is the largest secret file read (the values are a password
// or a join token).
const secretFileLimit = 4096

// Secret returns the value of a secret setting: the variable key itself, or
// the content of the file named by key+"_FILE" (Docker secrets, usually under
// /run/secrets). Setting both is an error, so it is never unclear which one
// is used. Line ends at the end of the file are dropped. The value is never
// part of an error.
func Secret(getenv func(string) string, key string) (string, error) {
	fileKey := key + "_FILE"
	path := strings.TrimSpace(getenv(fileKey))
	if path == "" {
		return getenv(key), nil
	}
	if getenv(key) != "" {
		return "", fmt.Errorf("%s and %s are both set: use only one", key, fileKey)
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s must be an absolute path such as /run/secrets/name, got %q", fileKey, path)
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return "", fmt.Errorf("%s: %s cannot be read by user %d:%d (PUID:PGID): make the file readable for that user", fileKey, path, os.Getuid(), os.Getgid())
		}
		return "", fmt.Errorf("%s: %w", fileKey, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, secretFileLimit+1))
	if err != nil {
		return "", fmt.Errorf("%s: read %s: %w", fileKey, path, err)
	}
	if len(b) > secretFileLimit {
		return "", fmt.Errorf("%s: %s is larger than %d bytes", fileKey, path, secretFileLimit)
	}
	v := strings.TrimRight(string(b), "\r\n")
	if v == "" {
		return "", fmt.Errorf("%s: %s is empty", fileKey, path)
	}
	return v, nil
}
