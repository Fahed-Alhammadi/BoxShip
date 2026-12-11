package updates

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// remote asks the registry of p for its tag's digest: Docker Hub from the
// server (shared across the run's hosts), anything else through the host's
// engine (shared only within that host).
func (c *Checker) remote(ctx context.Context, hostID string, api docker.API, p Plan, s settings.Server, rs *runState) (string, string, error) {
	if p.Registry == validate.DockerHubAddress && !s.UpdatesHubThroughEngine && c.cfg.Hub != nil {
		login, lerr := c.hubLogin(ctx, hostID)
		// The answer depends on who asks: share it only between hosts that
		// ask with the same login.
		who := "anonymous"
		switch {
		case login != nil:
			who = "user:" + login.Username
		case errors.Is(lerr, ErrSharedLoginNeeded):
			who = "anonymous, shared login needed"
		}
		limit := c.maxHub
		if !rs.scheduled {
			limit = min(limit, c.maxHubNow)
		}
		d, err := rs.hub(hostID, p.Path+":"+p.Tag+"\x00"+who, limit, func() (string, error) {
			return c.askHub(ctx, hostID, p, login, lerr, rs.scheduled)
		})
		return d, SourceHub, err
	}
	d, err := rs.once("engine\x00"+hostID+"\x00"+p.Ref, func() (string, error) { return c.askEngine(ctx, hostID, api, p) })
	return d, SourceEngine, err
}

// hubBackoffKey is the backoff key of the server's own Docker Hub requests
// (a rate limit after a scheduled run's request pauses Hub checks for every
// host); a rate limit after a Check now request backs off only that host
// (hubBackoffKey + "\x00" + host ID), so check-now traffic cannot pause the
// checks of other hosts.
const hubBackoffKey = "hub"

// hubLogin returns the saved Docker Hub login a check of p for hostID may
// use. The local host may use any saved login (it never leaves the
// server). Other hosts get shared logins only, also for checks the server
// makes itself: an unshared login answering for an agent host would tell
// that host's users the newest digest of a private repository they cannot
// pull. Without one, lerr is ErrSharedLoginNeeded and a refusal says so.
func (c *Checker) hubLogin(ctx context.Context, hostID string) (*stacks.Auth, error) {
	return c.login(ctx, validate.DockerHubAddress, hostID)
}

func (c *Checker) askHub(ctx context.Context, hostID string, p Plan, login *stacks.Auth, lerr error, scheduled bool) (string, error) {
	hostKey := hubBackoffKey + "\x00" + hostID
	now := c.now()
	for _, key := range []string{hubBackoffKey, hostKey} {
		if ok, at := c.backoff.Allow(key, now); !ok {
			return "", rateLimited("Docker Hub", at)
		}
	}
	d, err := timed(ctx, c.callTimeout, func(ctx context.Context) (string, error) {
		return c.cfg.Hub.Digest(ctx, p.Path, p.Tag, login)
	})
	key := hostKey
	if scheduled {
		key = hubBackoffKey
	}
	return c.result(key, "Docker Hub", d, err, lerr)
}

func (c *Checker) askEngine(ctx context.Context, hostID string, api docker.API, p Plan) (string, error) {
	key := "engine\x00" + hostID + "\x00" + p.Registry
	if ok, at := c.backoff.Allow(key, c.now()); !ok {
		return "", rateLimited(p.Registry, at)
	}
	login, lerr := c.login(ctx, p.Registry, hostID)
	auth, err := encodeRegistryAuth(p.Registry, login)
	if err != nil {
		return "", errors.New("the saved login cannot be used")
	}
	info, err := timed(ctx, c.callTimeout, func(ctx context.Context) (docker.DistributionInfo, error) {
		return api.DistributionInspect(ctx, p.Ref, docker.PullOptions{RegistryAuth: auth})
	})
	if err == nil && !validate.Digest(info.Digest) {
		err = errors.New("the host's answer has no valid digest")
	}
	return c.result(key, p.Registry, info.Digest, err, lerr)
}

// login returns the saved login for registry when checking hostID (nil:
// anonymous). lerr is ErrSharedLoginNeeded when an unshared login exists
// that may not be used there.
func (c *Checker) login(ctx context.Context, registry, hostID string) (*stacks.Auth, error) {
	if c.cfg.Logins == nil {
		return nil, nil
	}
	a, err := c.cfg.Logins(ctx, registry, hostID)
	if err != nil {
		if !errors.Is(err, ErrSharedLoginNeeded) {
			c.cfg.Logger.Warn("update check: registry login lookup failed, checking anonymously", "registry", registry, "err", err)
		}
		return nil, err
	}
	return a, nil
}

// checkError is an error whose text is shown to users as the reason.
type checkError struct{ msg string }

func (e *checkError) Error() string { return e.msg }

func rateLimited(registry string, at time.Time) error {
	return &checkError{fmt.Sprintf("rate limited by %s; next try at %s", registry, at.UTC().Format(time.RFC3339))}
}

// result turns a registry answer into a digest or a reason, and keeps the
// backoff of key.
func (c *Checker) result(key, registry, digest string, err, lerr error) (string, error) {
	if err == nil {
		c.backoff.OK(key)
		return digest, nil
	}
	switch {
	case errors.Is(err, docker.ErrRateLimited):
		var re *RegistryError
		var ra time.Duration
		if errors.As(err, &re) {
			ra = re.RetryAfter
		}
		now := c.now()
		c.backoff.Fail(key, now, ra)
		_, at := c.backoff.Allow(key, now)
		return "", rateLimited(registry, at)
	case errors.Is(err, docker.ErrUnauthorized):
		if errors.Is(lerr, ErrSharedLoginNeeded) {
			return "", &checkError{"sign-in needed: the saved login for " + registry +
				" is not shared, and only shared logins are used on agent hosts (Settings → Registries)"}
		}
		return "", &checkError{"sign-in needed: add the registry in Settings → Registries"}
	case errors.Is(err, docker.ErrNotFound):
		return "", &checkError{"the tag does not exist in the registry"}
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return "", &checkError{"the check timed out"}
	}
	var re *RegistryError
	if errors.As(err, &re) {
		return "", &checkError{boundText(re.Msg, 300)}
	}
	return "", &checkError{"check failed: " + boundText(err.Error(), 300)}
}

// runState is shared by the hosts of one run: registry answers by key, so
// each distinct question is asked once.
type runState struct {
	mu    sync.Mutex
	calls map[string]*registryAnswer
	hubN  map[string]int // Docker Hub questions per host
	// scheduled: a run of the schedule (not Check now).
	scheduled bool
}

type registryAnswer struct {
	done   chan struct{}
	digest string
	err    error
}

func newRunState(scheduled bool) *runState {
	return &runState{calls: map[string]*registryAnswer{}, hubN: map[string]int{}, scheduled: scheduled}
}

// once runs fn once per key in the run; later callers get its answer.
func (rs *runState) once(key string, fn func() (string, error)) (string, error) {
	rs.mu.Lock()
	if p, ok := rs.calls[key]; ok {
		rs.mu.Unlock()
		<-p.done
		return p.digest, p.err
	}
	p := &registryAnswer{done: make(chan struct{})}
	rs.calls[key] = p
	rs.mu.Unlock()
	p.digest, p.err = fn()
	close(p.done)
	return p.digest, p.err
}

// hub is once for a Docker Hub question asked for hostID: a host may add
// at most limit new questions per run (an agent listing thousands of Hub
// images cannot make the server spend its Hub allowance).
func (rs *runState) hub(hostID, key string, limit int, fn func() (string, error)) (string, error) {
	key = "hub\x00" + key
	rs.mu.Lock()
	if _, ok := rs.calls[key]; !ok {
		if rs.hubN[hostID] >= limit {
			rs.mu.Unlock()
			return "", &checkError{fmt.Sprintf("not checked: more than %d Docker Hub images on this host in one check", limit)}
		}
		rs.hubN[hostID]++
	}
	rs.mu.Unlock()
	return rs.once(key, fn)
}
