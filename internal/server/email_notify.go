package server

// The emails BoxShip sends on its own (1.5): results of automatic updates
// and hosts that stay offline go to every administrator with an email
// address; a welcome goes to a user an administrator created. All are
// short plain text, sent in the background, and only while email is on.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// greeting opens a mail to a user: their first name, else the user name.
func greeting(u store.User) string {
	if u.FirstName != "" {
		return "Hello " + u.FirstName + ","
	}
	return "Hello " + u.Username + ","
}

// mailWelcome tells a user an administrator created that they have an
// account: the user name and where to sign in, never the password.
func (s *server) mailWelcome(u store.User) {
	if u.Email == "" {
		return
	}
	v, _ := s.emailSettings(context.Background())
	if !v.Enabled || !v.WelcomeEmail {
		return
	}
	var b strings.Builder
	b.WriteString(greeting(u) + "\n\nAn administrator created a BoxShip account for you.\n\nUser name: " + u.Username + "\n")
	if v.PublicURL != "" {
		b.WriteString("Sign in: " + v.PublicURL + "\n")
	}
	b.WriteString("\nAsk your administrator for the first password. You choose your own when you sign in for the first time.")
	b.WriteString(mailSignature)
	s.sendMail("welcome", []string{u.Email}, "Your BoxShip account", b.String())
}

// autoUpdateMail builds the mail about an ended automatic update job, or
// ok false when there is nothing to tell: no item was updated or failed,
// or the administrators did not ask for this kind of result. Items in
// notTried never started (something else was busy) and are tried again by
// the next check, so they are not reported.
func autoUpdateMail(v emailSettings, h hosts.Host, j updates.Job, notTried map[string]bool) (subject, body string, ok bool) {
	var done, failed []string
	for _, it := range j.Items {
		line := "- " + string(it.Kind) + " " + it.Target
		switch it.Status {
		case updates.JobDone:
			done = append(done, line)
		case updates.JobFailed, updates.JobRolledBack, updates.JobInterrupted:
			if notTried[string(it.Kind)+"/"+it.Target] {
				continue
			}
			if it.Error != "" {
				line += ": " + it.Error
			}
			if it.Status == updates.JobRolledBack {
				line += " (the previous version is running again)"
			}
			failed = append(failed, line)
		}
	}
	var b strings.Builder
	switch {
	case len(failed) > 0 && v.NotifyUpdateFailed:
		subject = "BoxShip: automatic update failed on " + h.Name
		fmt.Fprintf(&b, "An automatic update on the host %q did not work.\n\nNot updated:\n%s\n", h.Name, strings.Join(failed, "\n"))
		if len(done) > 0 {
			b.WriteString("\nUpdated:\n" + strings.Join(done, "\n") + "\n")
		}
		b.WriteString("\nBoxShip does not try a failed version again; it waits for a newer one. You can still update by hand.\n")
	case len(done) > 0 && v.NotifyUpdateSucceeded:
		subject = "BoxShip: automatic update done on " + h.Name
		fmt.Fprintf(&b, "Updated automatically on the host %q:\n%s\n", h.Name, strings.Join(done, "\n"))
		if len(failed) > 0 {
			fmt.Fprintf(&b, "\n%d more could not be updated; see the Updates page.\n", len(failed))
		}
	default:
		return "", "", false
	}
	if v.PublicURL != "" {
		b.WriteString("\nUpdates: " + v.PublicURL + "/hosts/" + h.ID + "/updates\n")
	}
	return subject, strings.TrimRight(b.String(), "\n") + mailSignature, true
}

// mailAutoUpdateResult mails the administrators about an ended automatic
// update job, when they asked for it.
func (s *server) mailAutoUpdateResult(h hosts.Host, j updates.Job, notTried map[string]bool) {
	v, _ := s.emailSettings(context.Background())
	if !v.Enabled {
		return
	}
	if subject, body, ok := autoUpdateMail(v, h, j, notTried); ok {
		s.mailAdmins("automatic update result", subject, body)
	}
}

// hostWatchInterval is how often the offline host watch looks at the
// agent hosts.
const hostWatchInterval = 30 * time.Second

// hostWatch remembers since when each agent host has been offline or
// unreachable, and whether the administrators were told. It lives in
// memory: after a server restart every host gets the full delay again, so
// a restart never mails about every host whose agent has not reconnected yet.
type hostWatch struct {
	mu   sync.Mutex
	down map[string]*hostDown // by host id; only hosts that are down
}

type hostDown struct {
	since  time.Time
	mailed bool // the "offline" mail went out to someone: "back online" follows

	done    bool      // nothing left to send
	sending bool      // a try is under way
	tries   int       // tries that did not reach everyone
	next    time.Time // no try before this
	failed  []string  // who is still to be told (nil before the first try: everyone)
}

// Tries of the "offline" mail: 30 s after the first failure, then twice as
// long each time up to half an hour, for about half a day. The outage that
// makes a host look offline is often the one that stops the mail.
const (
	hostMailTries    = 30
	hostMailMaxPause = 30 * time.Minute
)

// watchHosts runs the offline host watch until ctx ends: one loop for all
// hosts, however many there are.
func (s *server) watchHosts(ctx context.Context) {
	t := time.NewTicker(hostWatchInterval)
	defer t.Stop()
	for {
		s.checkHosts(ctx, s.Hub.List(ctx), s.now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// checkHosts is one pass of the offline host watch over the agent hosts as
// they are at now. A host that has been offline or unreachable for the
// whole delay gets one mail, and one more when it is online again; short
// drops get none. Pending hosts (never connected), the local host and
// removed hosts are never mailed about.
func (s *server) checkHosts(ctx context.Context, list []hosts.Host, now time.Time) {
	v, _ := s.emailSettings(ctx)
	notify := v.Enabled && v.NotifyHostOffline
	delay := time.Duration(v.HostOfflineMinutes) * time.Minute

	w := &s.hostWatch
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.down == nil {
		w.down = map[string]*hostDown{}
	}
	seen := make(map[string]bool, len(list))
	for _, h := range list {
		if h.Kind != hosts.KindAgent || h.ID == hosts.LocalID {
			continue
		}
		seen[h.ID] = true
		d := w.down[h.ID]
		switch h.Status {
		case hosts.Online:
			if d == nil || d.sending {
				continue // a mail on its way: the next pass knows if it arrived
			}
			delete(w.down, h.ID)
			if d.mailed && notify {
				s.mailAdmins("host back online", "BoxShip: host "+h.Name+" is back online",
					fmt.Sprintf("The host %q is online again. It was offline since %s.", h.Name, mailTime(d.since))+hostLink(v, h)+mailSignature)
			}
		case hosts.Offline, hosts.Unreachable:
			if d == nil {
				d = &hostDown{since: now}
				w.down[h.ID] = d
			}
			if d.done || d.sending || !notify || now.Sub(d.since) < delay || now.Before(d.next) {
				continue
			}
			body := fmt.Sprintf("The host %q has been offline since %s.", h.Name, mailTime(d.since))
			if h.Error != "" {
				body += "\n\nStatus: " + h.Error
			}
			s.mailHostOffline(h.ID, d, now, "BoxShip: host "+h.Name+" is offline", body+hostLink(v, h)+mailSignature)
		default:
			// Pending or refused: neither offline nor back. What is
			// remembered about the host stays as it is.
		}
	}
	// Forget removed hosts. An empty list is also what a failed read of
	// the hosts table looks like, so it forgets nothing: forgetting would
	// start every delay again and lose which hosts were mailed about.
	if len(seen) > 0 {
		for id := range w.down {
			if !seen[id] {
				delete(w.down, id)
			}
		}
	}
}

// mailHostOffline sends the "offline" mail of an outage in the background to
// the administrators who have not got it yet, and notes the result: a mail
// that did not go out is tried again by a later pass. The caller holds
// hostWatch.mu.
func (s *server) mailHostOffline(hostID string, d *hostDown, now time.Time, subject, body string) {
	const what = "host offline"
	only := d.failed
	retry := func(failed []string) {
		d.tries++
		d.failed = failed
		d.next = now.Add(min(hostWatchInterval<<min(d.tries-1, 10), hostMailMaxPause))
		if d.tries >= hostMailTries {
			d.done = true
			s.Logger.Warn("host offline email given up", "host", hostID, "tries", d.tries)
		}
	}
	d.sending = true
	queued := s.background(what, func(ctx context.Context) {
		sent, failed := false, only
		defer func() {
			w := &s.hostWatch
			w.mu.Lock()
			defer w.mu.Unlock()
			d.sending = false
			if w.down[hostID] != d {
				return // the host was removed
			}
			d.mailed = d.mailed || sent
			if sent && len(failed) == 0 {
				d.done, d.failed = true, nil
				return
			}
			retry(failed)
		}()
		to, err := s.Store.AdminEmails(ctx)
		if err != nil {
			s.Logger.Warn("email not sent", "what", what, "err", err)
			return
		}
		if only != nil { // those who are left, if they still are administrators
			to = slices.DeleteFunc(to, func(a string) bool { return !slices.Contains(only, a) })
		}
		failed = s.deliverEach(ctx, what, to, subject, body)
		sent = len(failed) < len(to) || len(to) == 0
	})
	if !queued {
		d.sending = false
		retry(only)
	}
}

// mailTime formats a time for a mail (the server does not know the
// reader's time zone).
func mailTime(t time.Time) string { return t.UTC().Format("2 January 2006, 15:04 UTC") }

// hostLink is the line that links to a host's page, "" without a public address.
func hostLink(v emailSettings, h hosts.Host) string {
	if v.PublicURL == "" {
		return ""
	}
	return "\n\nHost: " + v.PublicURL + "/hosts/" + h.ID
}
