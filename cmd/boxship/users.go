package main

// The lock-out recovery CLI:
//
//	boxship users list
//	boxship users set-password NAME   (new password on stdin)
//	boxship users reset-2fa NAME
//	boxship users remove-passkeys NAME
//	boxship users make-admin NAME
//
// It opens the server's database (BOXSHIP_DATA_DIR, WAL mode, so it is safe
// while the server runs). Run it inside the container as the user the
// server runs as: docker exec -u PUID:PGID boxship boxship users …

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// usersUsage is printed for a missing or unknown users subcommand.
const usersUsage = "usage: boxship users [list|set-password NAME|reset-2fa NAME|remove-passkeys NAME|make-admin NAME]"

// usersGeteuid is the effective user id; tests replace it.
var usersGeteuid = os.Geteuid

// fileOwner returns the uid and gid that own fi, where the platform reports
// them (Unix: syscall.Stat_t). Read through reflection so the command
// still builds where Stat_t has no such fields.
func fileOwner(fi os.FileInfo) (uid, gid int, ok bool) {
	v := reflect.ValueOf(fi.Sys())
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return 0, 0, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return 0, 0, false
	}
	u, g := v.FieldByName("Uid"), v.FieldByName("Gid")
	if !u.IsValid() || !g.IsValid() || !u.CanUint() || !g.CanUint() {
		return 0, 0, false
	}
	return int(u.Uint()), int(g.Uint()), true
}

// isTerminal reports whether r is an interactive terminal (a character
// device such as a TTY).
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// runUsers runs the users subcommand (args after "users") and returns the
// exit code: 0 ok, 1 failure (unknown user, refused), 2 usage.
func runUsers(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usersUsage)
		return 2
	}
	switch {
	case args[0] == "list" && len(args) == 1:
	case (args[0] == "set-password" || args[0] == "reset-2fa" || args[0] == "remove-passkeys" || args[0] == "make-admin") && len(args) == 2:
	default:
		fmt.Fprintln(stderr, usersUsage)
		return 2
	}
	if args[0] == "set-password" && isTerminal(stdin) {
		// Typing it would echo the password on screen (and into terminal
		// logs); there is no way to hide it without a new dependency.
		fmt.Fprintf(stderr, "users: pipe the password in: printf %%s \"$PW\" | docker exec -i … boxship users set-password %s\n", args[1])
		return 2
	}
	if err := usersCommand(args, getenv, stdin, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "users: %v\n", err)
		return 1
	}
	return 0
}

func usersCommand(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) error {
	dataDir := getenv("BOXSHIP_DATA_DIR")
	if dataDir == "" {
		dataDir = "/data"
	}
	dbPath := filepath.Join(dataDir, "boxship.db")
	fi, err := os.Stat(dbPath)
	if err != nil {
		// Never create a database here: the server would not own it.
		return fmt.Errorf("no database at %s (set BOXSHIP_DATA_DIR to the server's data folder): %w", dbPath, err)
	}
	// SQLite creates -wal and -shm files as the user that opens the
	// database. Running as anyone but its owner (typically root through a
	// plain docker exec) could leave files the server cannot write.
	if uid, gid, ok := fileOwner(fi); ok {
		if euid := usersGeteuid(); euid >= 0 && euid != uid {
			return fmt.Errorf("the database belongs to uid %d, but this runs as uid %d; run it as the server's user:\n  docker exec -u %d:%d boxship boxship users %s",
				uid, euid, uid, gid, strings.Join(args, " "))
		}
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()

	if args[0] == "list" {
		return usersList(ctx, st, stdout)
	}
	name := args[1]
	u, err := st.UserByUsername(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no user named %q", name)
	}
	if err != nil {
		return err
	}
	switch args[0] {
	case "set-password":
		fmt.Fprintf(stderr, "New password for %s (one line on standard input): ", u.Username)
		pw, err := readPasswordLine(stdin)
		fmt.Fprintln(stderr)
		if err != nil {
			return err
		}
		if err := validate.Password(pw); err != nil {
			return err
		}
		hash, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		if err := st.SetPassword(ctx, u.ID, hash, true); err != nil {
			return err
		}
		if err := st.DeleteUserSessions(ctx, u.ID, nil); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Password set for %s. They must choose a new one at their next sign-in; their sessions were ended.\n", u.Username)
	case "reset-2fa":
		if err := st.DisableTOTP(ctx, u.ID, true); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Two-factor sign-in is off for %s; their sessions were ended.\n", u.Username)
	case "remove-passkeys":
		n, err := st.DeleteUserPasskeys(ctx, u.ID, true)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Removed %d passkey(s) of %s; their sessions were ended.\n", n, u.Username)
	case "make-admin":
		if err := st.SetUserAdmin(ctx, u.ID, true); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s is now an administrator.\n", u.Username)
	}
	return nil
}

func usersList(ctx context.Context, st *store.Store, stdout io.Writer) error {
	users, err := st.ListUsers(ctx)
	if err != nil {
		return err
	}
	// By id: the first admin first, as `boxship users` always listed.
	slices.SortFunc(users, func(a, b store.UserListing) int { return cmp.Compare(a.ID, b.ID) })
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tUSERNAME\tROLE\tTWO-FACTOR\tMUST CHANGE PASSWORD\tNAME")
	yesNo := map[bool]string{true: "yes", false: "no"}
	for _, u := range users {
		role := "user"
		if u.IsAdmin {
			role = "admin"
		}
		twoFactor := "off"
		if u.TwoFactorEnabled {
			twoFactor = "on"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", u.ID, u.Username, role, twoFactor, yesNo[u.MustChangePassword], u.FullName())
	}
	return tw.Flush()
}

// readPasswordLine reads one line (without its line ending) of at most
// MaxPasswordBytes bytes.
func readPasswordLine(r io.Reader) (string, error) {
	br := bufio.NewReaderSize(io.LimitReader(r, validate.MaxPasswordBytes+3), validate.MaxPasswordBytes+3)
	line, err := br.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read password: %w", err)
	}
	if errors.Is(err, io.EOF) && line == "" {
		return "", errors.New("no password on standard input")
	}
	return strings.TrimRight(line, "\r\n"), nil
}
