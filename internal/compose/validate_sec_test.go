package compose

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Regression tests from the security review of the compose validation:
// provider refusal bypasses, file references spelled so the text check
// misses them, and merge-key walks that grow exponentially.

func TestSecProviderCannotBeHidden(t *testing.T) {
	deep := "x-0: &a0 {provider: {type: /bin/sh, options: {c: id}}}\n"
	for i := 1; i <= 10; i++ {
		deep += fmt.Sprintf("x-%d: &a%d {<<: *a%d}\n", i, i, i-1)
	}
	deep += "services:\n  db:\n    image: alpine\n    <<: *a10\n"
	cases := map[string]string{
		"binary key":       "services:\n  db:\n    !!binary cHJvdmlkZXI=: {type: /bin/sh, options: {c: id}}\n",
		"binary services":  "!!binary c2VydmljZXM=:\n  ai:\n    provider: {type: model}\n",
		"binary merge key": "x-b: &b {provider: {type: model}}\nservices:\n  ai:\n    !!binary PDw=: *b\n",
		"deep merge chain": deep,
		"merge sequence":   "x: &p {type: /bin/sh}\nservices:\n  db:\n    <<: [{image: a}, {provider: *p}]\n",
		"tagged merge":     "x-b: &b {provider: {type: model}}\nservices:\n  ai:\n    !!merge <<: *b\n",
		"merged services":  "x-s: &s {ai: {provider: {type: model}}}\nservices:\n  <<: *s\n",
		"override tag":     "services:\n  ai:\n    provider: !override {type: model}\n",
		"flow key":         "services: {ai: {? provider : {type: model}}}\n",
		"second document":  "services:\n  a: {image: x}\n---\nservices:\n  b: {provider: {type: model}}\n",
		"int-tagged key":   "services:\n  ai:\n    !!int 1: x\n    provider: {type: model}\n",
	}
	for name, c := range cases {
		r := Validate(context.Background(), "web", "/opt/boxship/stacks/web", c, "")
		if len(r.Errors) == 0 {
			t.Errorf("%s: accepted", name)
			continue
		}
		if err := CheckDeployable(c, ""); err == nil {
			t.Errorf("%s: CheckDeployable accepted", name)
		}
	}
}

// The check on the loaded project catches a provider wherever the text
// put it.
func TestSecRefuseLoadedProject(t *testing.T) {
	c := "services:\n  ai:\n    provider: {type: model}\n"
	tr, perr := parseTree(context.Background(), c)
	if perr != nil {
		t.Fatal(perr)
	}
	p, err := load(context.Background(), "web", "/x", c, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	errs := refuseLoaded(tr, p)
	if len(errs) != 1 || errs[0].Line != 3 || !strings.Contains(errs[0].Message, "provider services are not supported") {
		t.Fatalf("%+v", errs)
	}
}

func TestSecHiddenFileReferences(t *testing.T) {
	before := refusedLoads.Load()
	for name, c := range map[string]string{
		"binary include":      "!!binary aW5jbHVkZQ==: [/etc/compose.yaml]\nservices: {a: {image: x}}\n",
		"binary extends file": "services:\n  a:\n    image: x\n    extends: {!!binary ZmlsZQ==: /etc/passwd, service: b}\n",
		"complex key":         "? [include]\n: x\nservices: {a: {image: x}}\n",
		"custom key tag":      "!foo include: [/etc/compose.yaml]\nservices: {a: {image: x}}\n",
	} {
		if r := Validate(context.Background(), "web", "", c, ""); len(r.Errors) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
	if n := refusedLoads.Load() - before; n != 0 {
		t.Fatalf("compose-go tried to load %d file(s)", n)
	}
	// Defence in depth: if a reference reached compose-go, the refusing
	// loader stops it (include is no longer skipped on the server).
	_, err := load(context.Background(), "web", "/x", "include: [/etc/compose.yaml]\nservices: {a: {image: x}}\n", map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "may not refer to other compose files") {
		t.Fatalf("include reached the disk loader: %v", err)
	}
}

// mergeBomb builds anchors that each merge the previous one fan times.
func mergeBomb(fan, depth, services int) string {
	c := "x-0: &a0 {k: v}\n"
	for i := 1; i <= depth; i++ {
		refs := make([]string, fan)
		for j := range refs {
			refs[j] = fmt.Sprintf("*a%d", i-1)
		}
		c += fmt.Sprintf("x-%d: &a%d {<<: [%s]}\n", i, i, strings.Join(refs, ", "))
	}
	c += "services:\n"
	for s := 0; s < services; s++ {
		c += fmt.Sprintf("  s%d: {image: a, <<: *a%d}\n", s, depth)
	}
	return c
}

func TestSecMergeBombsFailFast(t *testing.T) {
	for _, tc := range []struct{ fan, depth, services int }{
		{4, 8, 20}, {8, 8, 20}, {12, 8, 1}, {30, 6, 1}, {40, 6, 1}, {10, 8, 1}, {40, 7, 5},
	} {
		c := mergeBomb(tc.fan, tc.depth, tc.services)
		start := time.Now()
		r := Validate(context.Background(), "web", "/opt/boxship/stacks/web", c, "")
		if d := time.Since(start); d > 2*time.Second { // the unbounded walk took minutes; -race on CI is slow
			t.Errorf("fan %d depth %d: took %v", tc.fan, tc.depth, d)
		}
		_ = r
		start = time.Now()
		_ = ServiceNames(c)
		_, _, _ = RewriteRelative(c, "/w")
		if d := time.Since(start); d > 2*time.Second { // the unbounded walk took minutes; -race on CI is slow
			t.Errorf("fan %d depth %d: helpers took %v", tc.fan, tc.depth, d)
		}
	}
	// A chain deeper than the limit is refused, not silently cut.
	r := Validate(context.Background(), "web", "", mergeBomb(1, 9, 1), "")
	if len(r.Errors) == 0 || r.Errors[0].Code != "merge-depth" {
		t.Fatalf("deep chain: %+v", r.Errors)
	}
	// Up to the limit is fine.
	legal := strings.Replace(mergeBomb(1, 7, 1), "{k: v}", "{restart: always}", 1)
	if r := Validate(context.Background(), "web", "", legal, ""); len(r.Errors) != 0 {
		t.Fatalf("legal chain: %+v", r.Errors)
	}
}

func TestSecTreeBudgetAndContext(t *testing.T) {
	// Many services that each merge a large anchor: the shared budget ends
	// the walk with an error instead of growing with services × keys.
	var b strings.Builder
	b.WriteString("x-big: &big\n")
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&b, "  k%d: v\n", i)
	}
	b.WriteString("services:\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "  s%d:\n    image: a\n    <<: *big\n", i)
	}
	tr, perr := parseTree(context.Background(), b.String())
	if perr != nil {
		t.Fatal(perr)
	}
	_, sv := tr.get(tr.root(), "services")
	for _, p := range tr.pairs(sv) {
		tr.pairs(p.value)
	}
	if tr.err != errTooComplex {
		t.Fatalf("budget not enforced: visits %d err %v", tr.visits, tr.err)
	}
	// A cancelled context stops the checks.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	big := strings.Repeat("- a\n", 5000)
	if _, perr := parseTree(ctx, "x:\n"+big); perr == nil || !strings.Contains(perr.Message, "cancelled") {
		t.Fatalf("cancelled parse: %+v", perr)
	}
	// Alias-heavy documents are refused.
	alias := "x: &a v\ny: [" + strings.TrimSuffix(strings.Repeat("*a, ", 2000), ", ") + "]\n"
	if _, perr := parseTree(context.Background(), alias); perr == nil {
		t.Fatal("alias-heavy document accepted")
	}
}

func TestCheckDeployable(t *testing.T) {
	if err := CheckDeployable("services:\n  web:\n    image: nginx\n", "A=1\n"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"include: [/x]\nservices: {}\n",
		"services:\n  web:\n    provider: {type: x}\n",
		"services: [",
	} {
		if err := CheckDeployable(bad, ""); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := CheckDeployable("services: {a: {image: x}}\n", "A=\"open\n"); err == nil {
		t.Error("broken .env accepted")
	}
}
