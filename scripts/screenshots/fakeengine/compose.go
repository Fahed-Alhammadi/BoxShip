package main

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The engine side of the fake `docker compose` (tools/docker.in): POST
// /_rig/compose/<sub>?project=…&dir=…&args=… with the .env and the compose
// file as body. It does to the engine what compose would do through the API,
// with the same events, and answers with compose's output lines. The last
// line is "__exit N".

// envEnd separates the .env from the compose file in the body.
const envEnd = "\n__rig_end_of_env__\n"

const composeStep = 200 * time.Millisecond

type composeRun struct {
	e                  *Engine
	w                  http.ResponseWriter
	project, dir, args string
}

func (c *composeRun) say(format string, a ...any) {
	fmt.Fprintf(c.w, format+"\n", a...)
	flush(c.w)
}

// do runs f with the engine locked, then waits a little (compose takes time).
func (c *composeRun) do(f func()) {
	c.e.mu.Lock()
	f()
	c.e.mu.Unlock()
	time.Sleep(composeStep)
}

func (e *Engine) compose(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	env, text, ok := strings.Cut(string(raw), envEnd)
	if !ok {
		env, text = "", string(raw)
	}
	c := &composeRun{e: e, w: w, project: q.Get("project"), dir: q.Get("dir"), args: " " + q.Get("args") + " "}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(200)
	var err error
	switch sub := r.PathValue("sub"); sub {
	case "up", "pull":
		file, perr := parseYAML(expandEnv(text, env))
		services, _ := file["services"].(map[string]any)
		switch {
		case perr != nil:
			err = perr
		case len(services) == 0:
			err = fmt.Errorf("no service selected")
		case sub == "pull":
			c.pull(services)
		default:
			err = c.up(file, services)
		}
	case "stop", "start", "restart", "down":
		err = c.act(sub)
	default:
		err = fmt.Errorf("unknown command %q", sub)
	}
	if err != nil {
		c.say("%s", err)
		c.say("__exit 1")
		return
	}
	c.say("__exit 0")
}

// members are the project's containers. Caller holds e.mu.
func (c *composeRun) members() []*Ctr {
	var out []*Ctr
	for _, x := range c.e.containers(true) {
		if x.labels()["com.docker.compose.project"] == c.project {
			out = append(out, x)
		}
	}
	return out
}

func (c *composeRun) act(sub string) error {
	c.e.mu.Lock()
	cs := c.members()
	c.e.mu.Unlock()
	if len(cs) == 0 {
		if sub != "down" {
			return fmt.Errorf("no container found for project %q: not found", c.project)
		}
		c.say("Warning: No resource found to remove for project %q.", c.project)
	}
	for _, x := range cs {
		if sub != "start" {
			verb := "Stopping"
			if sub == "restart" {
				verb = "Restarting"
			}
			c.say(" Container %s  %s", x.Name, verb)
			c.do(func() {
				if live(x) {
					c.e.stopCtr(x)
				}
			})
			if sub != "restart" {
				c.say(" Container %s  Stopped", x.Name)
			}
		}
		switch sub {
		case "start", "restart":
			c.start(x)
		case "down":
			c.remove(x)
		}
	}
	if sub != "down" {
		return nil
	}
	var nets []*Net
	var vols []*Vol
	c.do(func() {
		for _, n := range c.e.networks() {
			if n.Labels["com.docker.compose.project"] == c.project {
				nets = append(nets, n)
			}
		}
		for _, v := range c.e.volumes() {
			if v.Labels["com.docker.compose.project"] == c.project && strings.Contains(c.args, " --volumes ") {
				vols = append(vols, v)
			}
		}
	})
	for _, v := range vols {
		c.say(" Volume %s  Removing", v.Name)
		c.do(func() { c.e.destroyVol(v) })
		c.say(" Volume %s  Removed", v.Name)
	}
	for _, n := range nets {
		c.say(" Network %s  Removing", n.Name)
		c.do(func() { c.e.destroyNet(n) })
		c.say(" Network %s  Removed", n.Name)
	}
	return nil
}

func (c *composeRun) start(x *Ctr) {
	c.say(" Container %s  Starting", x.Name)
	c.do(func() {
		if !live(x) {
			c.e.startCtr(x)
		}
	})
	c.say(" Container %s  Started", x.Name)
}

func (c *composeRun) remove(x *Ctr) {
	c.say(" Container %s  Removing", x.Name)
	c.do(func() {
		if slices.Contains(c.e.ctrs, x) {
			c.e.destroyCtr(x, false)
		}
	})
	c.say(" Container %s  Removed", x.Name)
}

func (c *composeRun) pull(services map[string]any) {
	for _, svc := range sortedKeys(services) {
		if ref := c.image(svc, asMap(services[svc])); ref != "" {
			c.say(" Image %s  Pulling", ref)
			c.do(func() { c.e.addPulled(ref) })
			c.say(" Image %s  Pulled", ref)
		}
	}
}

func (c *composeRun) image(svc string, s map[string]any) string {
	if ref := str(s["image"]); ref != "" {
		return ref
	}
	return c.project + "-" + svc
}

func (c *composeRun) labels(kind, name string) map[string]string {
	return map[string]string{"com.docker.compose.project": c.project, "com.docker.compose." + kind: name, "com.docker.compose.version": "2.40.3"}
}

// resource is the engine's name of a network or volume the file declares.
func (c *composeRun) resource(decl map[string]any, key string) (name string, external bool) {
	d := asMap(decl[key])
	external = str(d["external"]) == "true"
	if name = str(d["name"]); name != "" {
		return name, external
	}
	if external {
		return key, true
	}
	return c.project + "_" + key, false
}

func (c *composeRun) up(file, services map[string]any) error {
	e := c.e
	// Images first: nothing changes when one is missing.
	for _, svc := range sortedKeys(services) {
		ref := c.image(svc, asMap(services[svc]))
		e.mu.Lock()
		missing := e.findImg(ref) == nil
		e.mu.Unlock()
		if !missing {
			continue
		}
		if strings.Contains(c.args, " --pull never ") {
			return fmt.Errorf("Error response from daemon: No such image: %s", ref)
		}
		c.say(" Image %s  Pulling", ref)
		c.do(func() { e.addPulled(ref) })
		c.say(" Image %s  Pulled", ref)
	}
	if err := c.networks(file, services); err != nil {
		return err
	}
	declared := asMap(file["volumes"])
	for _, key := range sortedKeys(declared) {
		name, external := c.resource(declared, key)
		if external {
			continue
		}
		created := false
		e.mu.Lock()
		missing := e.findVol(name) == nil
		e.mu.Unlock()
		if !missing {
			continue
		}
		c.say(" Volume %s  Creating", name)
		c.do(func() {
			for _, v := range e.vols { // known to the profile, hidden until now
				if v.Name == name {
					v.StackOnly, v.Created, created = "", time.Now(), true
				}
			}
			if !created {
				e.vols = append(e.vols, &Vol{Name: name, Driver: "local", Created: time.Now(), Labels: c.labels("volume", key), Size: 4096})
			}
			e.emit("volume", "create", name, map[string]string{"driver": "local"})
		})
		c.say(" Volume %s  Created", name)
	}

	e.mu.Lock()
	old := c.members()
	e.mu.Unlock()
	if strings.Contains(c.args, " --remove-orphans ") {
		for _, x := range old {
			if _, ok := services[x.labels()["com.docker.compose.service"]]; !ok {
				c.say(" Container %s  Stopping", x.Name)
				c.do(func() {
					if live(x) {
						e.stopCtr(x)
					}
				})
				c.remove(x)
			}
		}
	}
	for _, svc := range sortedKeys(services) {
		if err := c.upService(file, svc, asMap(services[svc]), old); err != nil {
			return err
		}
	}
	return nil
}

func (c *composeRun) networks(file, services map[string]any) error {
	decl := asMap(file["networks"])
	want := map[string]bool{}
	for _, s := range services {
		for _, key := range serviceNets(asMap(s)) {
			want[key] = true
		}
	}
	for _, key := range sortedKeys(want) {
		name, external := c.resource(decl, key)
		c.e.mu.Lock()
		missing := c.e.findNet(name) == nil
		c.e.mu.Unlock()
		if !missing {
			continue
		}
		if external {
			return fmt.Errorf("network %s declared as external, but could not be found", name)
		}
		c.say(" Network %s  Creating", name)
		c.do(func() {
			for _, n := range c.e.nets { // known to the profile, hidden until now
				if n.Name == name {
					n.StackOnly, n.Created = "", time.Now()
					c.e.emitNet(n, "create", "")
					return
				}
			}
			c.e.newNet(Net{Name: name, Driver: str(asMap(decl[key])["driver"]), Labels: c.labels("network", key)})
		})
		c.say(" Network %s  Created", name)
	}
	return nil
}

// serviceNets are the declared names of a service's networks.
func serviceNets(s map[string]any) []string {
	if str(s["network_mode"]) != "" {
		return nil
	}
	switch n := s["networks"].(type) {
	case map[string]any:
		return sortedKeys(n)
	case []any:
		return anyStrings(n)
	}
	return []string{"default"}
}

// upService creates, recreates or starts the container of one service.
func (c *composeRun) upService(file map[string]any, svc string, s map[string]any, old []*Ctr) error {
	e := c.e
	name := str(s["container_name"])
	if name == "" {
		name = c.project + "-" + svc + "-1"
	}
	ref := c.image(svc, s)
	hash := hexID("config:" + fmt.Sprint(s)) // fmt prints maps in key order

	var cur, hidden *Ctr
	for _, x := range old {
		if x.labels()["com.docker.compose.service"] == svc {
			cur = x
		}
	}
	e.mu.Lock()
	img := e.findImg(ref)
	if cur != nil {
		same := cur.labels()["com.docker.compose.config-hash"] == hash
		if id, ok := cur.Config["__imageID"].(string); ok && img != nil && id != img.ID {
			same = false
		}
		running := live(cur)
		e.mu.Unlock()
		if same && !strings.Contains(c.args, " --force-recreate ") {
			if running {
				c.say(" Container %s  Running", cur.Name)
			} else {
				c.start(cur)
			}
			return nil
		}
	} else {
		for _, x := range e.ctrs {
			l := x.labels()
			if x.StackOnly == c.project && l["com.docker.compose.service"] == svc {
				hidden = x
			}
		}
		e.mu.Unlock()
	}

	// The profile's own container of this stack, on the first deploy.
	if hidden != nil {
		c.say(" Container %s  Creating", hidden.Name)
		c.do(func() {
			hidden.StackOnly, hidden.State, hidden.Created = "", "created", time.Now()
			hidden.StartedAt = time.Time{}
			if l, ok := hidden.Config["Labels"].(map[string]string); ok {
				l["com.docker.compose.config-hash"] = hash
			}
			for _, ep := range hidden.Networks {
				ep.IP = ""
			}
			e.emitCtr(hidden, "create")
		})
		c.say(" Container %s  Created", hidden.Name)
		c.start(hidden)
		return nil
	}

	body := c.request(file, svc, s, ref, hash)
	first := name
	if cur != nil {
		first = cur.ID[:12] + "_" + name
		c.say(" Container %s  Recreate", name)
	} else {
		c.say(" Container %s  Creating", name)
	}
	var made *Ctr
	var msg string
	c.do(func() { made, _, msg = e.newCtr(first, body) })
	if made == nil {
		return fmt.Errorf("Error response from daemon: %s", msg)
	}
	if cur == nil {
		c.say(" Container %s  Created", name)
	} else {
		c.do(func() {
			if live(cur) {
				e.stopCtr(cur)
			}
			if slices.Contains(e.ctrs, cur) {
				e.destroyCtr(cur, false)
			}
			e.renameCtr(made, name)
		})
		c.say(" Container %s  Recreated", name)
	}
	c.start(made)
	return nil
}

// request is the create request of a service: the common keys only.
func (c *composeRun) request(file map[string]any, svc string, s map[string]any, ref, hash string) map[string]any {
	labels := map[string]any{}
	for k, v := range pairs(s["labels"]) {
		labels[k] = v
	}
	c.e.mu.Lock()
	imgID := ""
	if i := c.e.findImg(ref); i != nil {
		imgID = i.ID
	}
	c.e.mu.Unlock()
	for k, v := range map[string]string{"project": c.project, "service": svc, "project.working_dir": c.dir, "project.config_files": "-",
		"container-number": "1", "oneoff": "False", "version": "2.40.3", "image": imgID, "config-hash": hash, "depends_on": ""} {
		labels["com.docker.compose."+k] = v
	}
	env := []any{}
	vars := pairs(s["environment"])
	for _, k := range sortedKeys(vars) {
		env = append(env, k+"="+vars[k])
	}
	decl := asMap(file["volumes"])
	binds := []any{}
	for _, v := range asList(s["volumes"]) {
		src, dst, ro := "", "", ""
		if m, ok := v.(map[string]any); ok {
			src, dst = str(m["source"]), str(m["target"])
			if str(m["read_only"]) == "true" {
				ro = ":ro"
			}
		} else {
			p := strings.SplitN(str(v), ":", 3)
			if len(p) == 1 {
				src, dst = hexID("anon:"+c.project+svc+p[0]), p[0]
			} else {
				src, dst = p[0], p[1]
			}
			if len(p) == 3 {
				ro = ":" + p[2]
			}
		}
		switch {
		case dst == "":
			continue
		case strings.HasPrefix(src, "."):
			src = filepath.Join(c.dir, src)
		case !strings.HasPrefix(src, "/") && !anonymous.MatchString(src):
			src, _ = c.resource(decl, src)
		}
		binds = append(binds, src+":"+dst+ro)
	}
	ports := map[string]any{}
	for _, v := range asList(s["ports"]) {
		if m, ok := v.(map[string]any); ok {
			v = str(m["published"]) + ":" + str(m["target"])
		}
		p := str(v)
		if i := strings.LastIndex(p, ":"); i > 0 { // an address in front is dropped
			if j := strings.LastIndex(p[:i], ":"); j >= 0 {
				p = p[j+1:]
			}
		}
		pub, priv, proto := parsePort(p)
		if priv != 0 {
			hp := ""
			if pub != 0 {
				hp = strconv.Itoa(int(pub))
			}
			ports[fmt.Sprintf("%d/%s", priv, proto)] = []any{map[string]any{"HostIp": "", "HostPort": hp}}
		}
	}
	mode := str(s["network_mode"])
	eps := map[string]any{}
	for _, key := range serviceNets(s) {
		n, _ := c.resource(asMap(file["networks"]), key)
		eps[n] = map[string]any{"Aliases": []any{svc}}
		if mode == "" {
			mode = n
		}
	}
	restart := str(s["restart"])
	if restart == "" {
		restart = "no"
	}
	body := map[string]any{"Image": ref, "Env": env, "Labels": labels,
		"HostConfig": map[string]any{"Binds": binds, "PortBindings": ports, "NetworkMode": mode, "Privileged": str(s["privileged"]) == "true",
			"RestartPolicy": map[string]any{"Name": restart, "MaximumRetryCount": 0}, "LogConfig": map[string]any{"Type": "json-file", "Config": map[string]any{}}},
		"NetworkingConfig": map[string]any{"EndpointsConfig": eps}}
	if cmd := asList(s["command"]); len(cmd) > 0 {
		body["Cmd"] = cmd
	} else if t := str(s["command"]); t != "" {
		body["Cmd"] = strings.Fields(t)
	}
	if t := asList(asMap(s["healthcheck"])["test"]); len(t) > 0 {
		body["Healthcheck"] = map[string]any{"Test": t}
	} else if t := str(asMap(s["healthcheck"])["test"]); t != "" {
		body["Healthcheck"] = map[string]any{"Test": []any{"CMD-SHELL", t}}
	}
	return body
}

// ---------------------------------------------------------------- compose file

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::?[-?]([^}]*))?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// expandEnv fills in the variables of the .env.
func expandEnv(text, env string) string {
	vars := map[string]string{}
	for _, ln := range strings.Split(env, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(ln), "="); ok && !strings.HasPrefix(k, "#") {
			vars[strings.TrimSpace(k)] = unquote(strings.TrimSpace(v))
		}
	}
	return envRef.ReplaceAllStringFunc(text, func(m string) string {
		g := envRef.FindStringSubmatch(m)
		if v := vars[g[1]+g[3]]; v != "" {
			return v
		}
		return g[2]
	})
}

type yamlLine struct {
	indent int
	text   string
}

// parseYAML reads the part of YAML that compose files usually need: nested
// maps and lists, quoted and plain scalars (all as strings), [a, b] lists and
// block text. BoxShip has already checked the file with a real parser.
func parseYAML(text string) (map[string]any, error) {
	var ls []yamlLine
	for _, raw := range strings.Split(text, "\n") {
		t := strings.TrimSpace(raw)
		if t == "" || strings.HasPrefix(t, "#") || t == "---" {
			continue
		}
		ls = append(ls, yamlLine{len(raw) - len(strings.TrimLeft(raw, " ")), stripComment(t)})
	}
	if len(ls) == 0 {
		return nil, fmt.Errorf("empty compose file")
	}
	v, _ := yamlBlock(ls, 0, ls[0].indent)
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the compose file is not a mapping")
	}
	return m, nil
}

func stripComment(s string) string {
	var q byte
	for i := 0; i < len(s); i++ {
		switch {
		case q != 0:
			if s[i] == q {
				q = 0
			}
		case s[i] == '"' || s[i] == '\'':
			q = s[i]
		case s[i] == '#' && i > 0 && s[i-1] == ' ':
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

var yamlKey = regexp.MustCompile(`^("[^"]*"|'[^']*'|[^\s"'\[{][^:]*(?::[^\s:][^:]*)*?)\s*:(?:\s+(.*))?$`)

// yamlBlock reads the map or list whose lines start at indent.
func yamlBlock(ls []yamlLine, i, indent int) (any, int) {
	if strings.HasPrefix(ls[i].text, "- ") || ls[i].text == "-" {
		list := []any{}
		for i < len(ls) && ls[i].indent == indent && (strings.HasPrefix(ls[i].text, "- ") || ls[i].text == "-") {
			rest := strings.TrimSpace(ls[i].text[1:])
			if rest == "" {
				if i+1 < len(ls) && ls[i+1].indent > indent {
					var v any
					v, i = yamlBlock(ls, i+1, ls[i+1].indent)
					list = append(list, v)
					continue
				}
				list = append(list, "")
				i++
				continue
			}
			if yamlKey.MatchString(rest) && rest[0] != '"' && rest[0] != '\'' {
				// "- key: value": the item is a map; its other keys follow deeper.
				inner := indent + len(ls[i].text) - len(rest)
				ls[i] = yamlLine{inner, rest}
				var v any
				v, i = yamlBlock(ls, i, inner)
				list = append(list, v)
				continue
			}
			list = append(list, scalar(rest))
			i++
		}
		return list, i
	}
	m := map[string]any{}
	for i < len(ls) && ls[i].indent == indent {
		g := yamlKey.FindStringSubmatch(ls[i].text)
		if g == nil {
			i++
			continue
		}
		key, val := unquote(g[1]), g[2]
		i++
		switch {
		case strings.HasPrefix(val, "|") || strings.HasPrefix(val, ">"):
			var b []string
			for i < len(ls) && ls[i].indent > indent {
				b = append(b, ls[i].text)
				i++
			}
			m[key] = strings.Join(b, "\n")
		case val != "":
			m[key] = scalar(val)
			for i < len(ls) && ls[i].indent > indent {
				i++
			}
		case i < len(ls) && (ls[i].indent > indent || (ls[i].indent == indent && strings.HasPrefix(ls[i].text, "- "))):
			m[key], i = yamlBlock(ls, i, ls[i].indent)
		default:
			m[key] = ""
		}
	}
	for i < len(ls) && ls[i].indent > indent { // unexpected depth: skip it
		i++
	}
	return m, i
}

func scalar(s string) any {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		list := []any{}
		for _, x := range splitList(s[1 : len(s)-1]) {
			list = append(list, unquote(x))
		}
		return list
	}
	return unquote(s)
}

func splitList(s string) []string {
	var out []string
	var q byte
	from := 0
	for i := 0; i < len(s); i++ {
		switch {
		case q != 0:
			if s[i] == q {
				q = 0
			}
		case s[i] == '"' || s[i] == '\'':
			q = s[i]
		case s[i] == ',':
			out = append(out, strings.TrimSpace(s[from:i]))
			from = i + 1
		}
	}
	if last := strings.TrimSpace(s[from:]); last != "" {
		out = append(out, last)
	}
	return out
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

func str(v any) string { s, _ := v.(string); return s }

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

func asList(v any) []any { l, _ := v.([]any); return l }

// pairs reads "KEY: value" maps and "KEY=value" lists.
func pairs(v any) map[string]string {
	out := map[string]string{}
	for k, x := range asMap(v) {
		out[k] = str(x)
	}
	for _, x := range asList(v) {
		k, val, _ := strings.Cut(str(x), "=")
		out[k] = val
	}
	return out
}
