package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// PlaceholderPassword is the BOXSHIP_ADMIN_PASSWORD value shipped in .env.example.
// It is refused so nobody runs with a password published on GitHub.
const PlaceholderPassword = validate.PlaceholderPassword

// EnsureAdmin creates the first admin from the environment when no admin
// exists. Once an admin exists the environment values are ignored.
func EnsureAdmin(ctx context.Context, st *store.Store, cfg config.Config) error {
	n, err := st.CountAdmins(ctx)
	if err != nil {
		return fmt.Errorf("count admins: %w", err)
	}
	username := strings.TrimSpace(cfg.AdminUsername)
	if n > 0 {
		if username != "" || cfg.AdminPassword != "" {
			slog.Default().Info("admin user already exists; ignoring BOXSHIP_ADMIN_USERNAME and BOXSHIP_ADMIN_PASSWORD")
		}
		return nil
	}
	if username == "" || cfg.AdminPassword == "" {
		return errors.New("no admin user: set BOXSHIP_ADMIN_USERNAME and BOXSHIP_ADMIN_PASSWORD in .env")
	}
	if !validate.Username(username) {
		return errors.New(`BOXSHIP_ADMIN_USERNAME may use only letters, digits, "_", ".", "@" and "-" (at most 64, starting with a letter or digit)`)
	}
	if cfg.AdminPassword == PlaceholderPassword {
		return errors.New("BOXSHIP_ADMIN_PASSWORD is still the example value: set your own password in .env")
	}
	if len(cfg.AdminPassword) < MinPasswordLength {
		return fmt.Errorf("BOXSHIP_ADMIN_PASSWORD must be at least %d characters", MinPasswordLength)
	}
	hash, err := HashPassword(cfg.AdminPassword)
	if err != nil {
		return err
	}
	if _, err := st.CreateUser(ctx, username, hash, true); err != nil {
		return fmt.Errorf("create admin user: %w", err)
	}
	slog.Default().Info("created admin user from environment", "username", username)
	return nil
}
