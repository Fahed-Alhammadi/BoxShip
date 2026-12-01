package hostprobe

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The fixture tree testdata/proc-nvidia is two real information files
// (trimmed IDs). Its directory names use "_" instead of ":" so the
// repository checks out on Windows; readGPUs takes the bus address from the
// file, and b3GPUTree below builds trees with the real names.

func b3OpenRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// b3GPUTree writes driver/nvidia/gpus/<name>/information files.
func b3GPUTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, "driver", "nvidia", "gpus", name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "information"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func b3Info(model, uuid, bus string) string {
	return fmt.Sprintf("Model: \t\t %s\nIRQ:   \t\t 139\nGPU UUID: \t %s\nVideo BIOS: \t 94.02.42.00.a9\nBus Type: \t PCIe\nBus Location: \t %s\nDevice Minor: \t 0\n", model, uuid, bus)
}

func b3UUID(i int) string { return fmt.Sprintf("GPU-%08x-0000-4000-8000-%012x", i, i) }

func TestReadGPUsFixture(t *testing.T) {
	got := readGPUs(b3OpenRoot(t, "testdata/proc-nvidia"))
	want := []GPU{
		{Index: 0, UUID: "GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6", Model: "Tesla T4", BusID: "0000:0a:00.0"},
		{Index: 1, UUID: "GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b", Model: "NVIDIA GeForce RTX 3090", BusID: "0000:41:00.0"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if err := (Facts{GPUs: got}).Check(); err != nil {
		t.Fatalf("fixture GPUs fail Check: %v", err)
	}
}

func TestReadGPUsNone(t *testing.T) {
	if got := readGPUs(b3OpenRoot(t, t.TempDir())); got != nil {
		t.Fatalf("no driver: %+v", got)
	}
	if got := readGPUs(nil); got != nil {
		t.Fatalf("nil root: %+v", got)
	}
	// The driver is loaded but lists no GPU.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "driver", "nvidia", "gpus"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := readGPUs(b3OpenRoot(t, dir)); len(got) != 0 {
		t.Fatalf("empty: %+v", got)
	}
}

// TestReadGPUsBusOrder: the order is numeric by PCI address (domain first),
// not the directory listing's.
func TestReadGPUsBusOrder(t *testing.T) {
	dir := b3GPUTree(t, map[string]string{
		"0001:01:00.0": b3Info("C", b3UUID(3), "0001:01:00.0"),
		"0000:81:00.0": b3Info("B", b3UUID(2), "0000:81:00.0"),
		"0000:1a:00.0": b3Info("A", b3UUID(1), "0000:1A:00.0"),
		"0000:1a:00.1": b3Info("A2", b3UUID(4), "0000:1a:00.1"),
	})
	var models []string
	for i, g := range readGPUs(b3OpenRoot(t, dir)) {
		if g.Index != i {
			t.Fatalf("index %d at %d", g.Index, i)
		}
		models = append(models, g.Model)
	}
	if strings.Join(models, ",") != "A,A2,B,C" {
		t.Fatalf("order %v", models)
	}
}

func TestReadGPUsHostile(t *testing.T) {
	junk := "no colon here\n:::\nModel\nGPU UUID: GPU-not-a-uuid\n\x00\xff\n"
	cases := []struct {
		name  string
		files map[string]string
		want  []GPU
	}{
		{"junk lines around valid fields", map[string]string{
			"0000:01:00.0": junk + b3Info("RTX 4090", b3UUID(1), "0000:01:00.0") + junk},
			[]GPU{{UUID: b3UUID(1), Model: "RTX 4090", BusID: "0000:01:00.0"}}},
		{"invalid UUID skipped", map[string]string{
			"0000:01:00.0": b3Info("X", "GPU-zz", "0000:01:00.0"),
			"0000:02:00.0": b3Info("Y", b3UUID(2), "0000:02:00.0")},
			[]GPU{{UUID: b3UUID(2), Model: "Y", BusID: "0000:02:00.0"}}},
		{"invalid bus → the directory's name", map[string]string{"0000:01:00.0": b3Info("X", b3UUID(1), "0000:01:00.0; rm -rf /")},
			[]GPU{{UUID: b3UUID(1), Model: "X", BusID: "0000:01:00.0"}}},
		{"invalid bus and directory skipped", map[string]string{"gpu one": b3Info("X", b3UUID(1), "0000:01:00.0; rm -rf /")}, nil},
		{"bus from the directory name", map[string]string{"0000:03:00.0": "Model: Z\nGPU UUID: " + b3UUID(1) + "\n"},
			[]GPU{{UUID: b3UUID(1), Model: "Z", BusID: "0000:03:00.0"}}},
		{"oversize file skipped", map[string]string{
			"0000:01:00.0": b3Info("Big", b3UUID(1), "0000:01:00.0") + strings.Repeat("x", gpuInfoMaxBytes),
			"0000:02:00.0": b3Info("Ok", b3UUID(2), "0000:02:00.0")},
			[]GPU{{UUID: b3UUID(2), Model: "Ok", BusID: "0000:02:00.0"}}},
		{"duplicate UUID once", map[string]string{
			"0000:01:00.0": b3Info("A", b3UUID(1), "0000:01:00.0"),
			"0000:02:00.0": b3Info("A", b3UUID(1), "0000:02:00.0")},
			[]GPU{{UUID: b3UUID(1), Model: "A", BusID: "0000:01:00.0"}}},
		{"model cleaned and capped", map[string]string{
			"0000:01:00.0": b3Info("Bad\x1b[31m‮Name"+strings.Repeat("é", 100), b3UUID(1), "0000:01:00.0")},
			[]GPU{{UUID: b3UUID(1), Model: "Bad[31mName" + strings.Repeat("é", (MaxGPUModel-len("Bad[31mName"))/2), BusID: "0000:01:00.0"}}},
		{"upper-case UUID normalised", map[string]string{"0000:01:00.0": b3Info("U", strings.ToUpper(b3UUID(10)), "0000:01:00.0")},
			[]GPU{{UUID: b3UUID(10), Model: "U", BusID: "0000:01:00.0"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := readGPUs(b3OpenRoot(t, b3GPUTree(t, c.files)))
			for i := range c.want {
				c.want[i].Index = i
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %+v\nwant %+v", got, c.want)
			}
			if err := (Facts{GPUs: got}).Check(); err != nil {
				t.Fatalf("Check: %v", err)
			}
		})
	}
}

// TestReadGPUsLimits: 17 GPUs → the first 16 by bus; files that are not
// directories and symlinks out of the tree are ignored.
func TestReadGPUsLimits(t *testing.T) {
	files := map[string]string{}
	for i := 17; i >= 1; i-- {
		bus := fmt.Sprintf("0000:%02x:00.0", i)
		files[bus] = b3Info(fmt.Sprintf("GPU %d", i), b3UUID(i), bus)
	}
	dir := b3GPUTree(t, files)
	got := readGPUs(b3OpenRoot(t, dir))
	if len(got) != MaxGPUs || got[0].BusID != "0000:01:00.0" || got[15].BusID != "0000:10:00.0" {
		t.Fatalf("got %d GPUs: first %+v last %+v", len(got), got[0], got[len(got)-1])
	}
	if err := (Facts{GPUs: got}).Check(); err != nil {
		t.Fatal(err)
	}

	// A symlink out of the proc tree is not followed.
	outside := b3GPUTree(t, map[string]string{"0000:01:00.0": b3Info("Outside", b3UUID(99), "0000:01:00.0")})
	dir = b3GPUTree(t, nil)
	gpus := filepath.Join(dir, "driver", "nvidia", "gpus")
	if err := os.MkdirAll(gpus, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "driver", "nvidia", "gpus", "0000:01:00.0"), filepath.Join(gpus, "0000:01:00.0")); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	if err := os.WriteFile(filepath.Join(gpus, "stray"), []byte(b3Info("F", b3UUID(5), "0000:05:00.0")), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readGPUs(b3OpenRoot(t, dir)); len(got) != 0 {
		t.Fatalf("followed a link or file: %+v", got)
	}
}
