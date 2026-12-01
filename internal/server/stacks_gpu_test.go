package server

import (
	"context"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
)

const b3StackCompose = "services:\n  web:\n    image: nginx\n    privileged: true\n  ollama:\n    image: ollama/ollama\n" +
	"    deploy:\n      resources:\n        reservations:\n          devices:\n            - driver: nvidia\n              count: all\n              capabilities: [gpu]\n" +
	"  enc:\n    image: jellyfin/jellyfin\n    gpus: all\n"

type b3Issue struct {
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type b3Result struct {
	Errors   []b3Issue `json:"errors"`
	Warnings []b3Issue `json:"warnings"`
}

func TestStackValidateGPUWarnings(t *testing.T) {
	cases := []struct {
		name string
		info docker.HostInfo
		want []b3Issue // in order, with the privileged warning at line 4
	}{
		{"no GPU support", docker.HostInfo{Runtimes: []string{"runc"}}, []b3Issue{
			{Line: 4, Column: 5, Code: "privileged"},
			{Line: 11, Column: 15, Code: compose.CodeGPUUnavailable, Message: "ollama: this host reports no NVIDIA GPU support; the service will fail to start"},
			{Line: 16, Column: 5, Code: compose.CodeGPUUnavailable, Message: "enc: this host reports no NVIDIA GPU support; the service will fail to start"},
		}},
		{"nvidia runtime", docker.HostInfo{Runtimes: []string{"nvidia", "runc"}}, []b3Issue{{Line: 4, Column: 5, Code: "privileged"}}},
		{"CDI only", docker.HostInfo{CDIDevices: []string{"nvidia.com/gpu=all"}}, []b3Issue{{Line: 4, Column: 5, Code: "privileged"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := b2sNewEnv(t, func(f *dockertest.FakeAPI) { f.InfoResult = c.info }, "", func(d *Deps) {
				d.LocalProbe = probetest.New(probetest.HostCounters(), hostprobe.Facts{})
			})
			res := b2sDecode[b3Result](t, e.send("POST", "/api/hosts/local/stacks/validate",
				map[string]any{"name": "ai", "compose": b3StackCompose}), 200)
			if len(res.Errors) != 0 {
				t.Fatalf("errors %+v", res.Errors)
			}
			if len(res.Warnings) != len(c.want) {
				t.Fatalf("warnings %+v", res.Warnings)
			}
			for i, w := range c.want {
				got := res.Warnings[i]
				if got.Line != w.Line || got.Column != w.Column || got.Code != w.Code || (w.Message != "" && got.Message != w.Message) {
					t.Fatalf("warning %d: %+v, want %+v", i, got, w)
				}
			}
		})
	}
}

// TestStackGPUWarningsSkipRefusedFiles: a file Validate refused is not
// walked again and the engine is not asked.
func TestStackGPUWarningsSkipRefusedFiles(t *testing.T) {
	f := &dockertest.FakeAPI{}
	s := b3Server(nil, nil)
	res := compose.Result{Errors: []compose.Issue{{Message: "too complex"}}, Warnings: []compose.Issue{}}
	s.stackGPUWarnings(context.Background(), b3Local, f, b3StackCompose, "", &res)
	if f.Calls("Info") != 0 || len(res.Warnings) != 0 {
		t.Fatalf("info calls %d, warnings %+v", f.Calls("Info"), res.Warnings)
	}
}

// TestStackGPUWarningsNoEngineCall: a file without GPU requests never asks
// the engine.
func TestStackGPUWarningsNoEngineCall(t *testing.T) {
	f := &dockertest.FakeAPI{}
	s := b3Server(nil, nil)
	res := compose.Result{Warnings: []compose.Issue{}}
	s.stackGPUWarnings(context.Background(), b3Local, f, "services:\n  web:\n    image: nginx\n", "", &res)
	if f.Calls("Info") != 0 || len(res.Warnings) != 0 {
		t.Fatalf("info calls %d, warnings %+v", f.Calls("Info"), res.Warnings)
	}
	// An offline host (no engine): GPU requests are warned about.
	s.stackGPUWarnings(context.Background(), b3Local, nil, b3StackCompose, "", &res)
	if len(res.Warnings) != 2 || res.Warnings[0].Code != compose.CodeGPUUnavailable {
		t.Fatalf("offline: %+v", res.Warnings)
	}
}
