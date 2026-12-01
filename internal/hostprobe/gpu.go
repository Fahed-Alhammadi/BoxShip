package hostprobe

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NVIDIA GPU list from the driver's proc files (Milestone 5, Task B3.2).
// Each GPU has a directory driver/nvidia/gpus/<bus address>/ with an
// "information" file of "Key: value" lines:
//
//	Model:           NVIDIA GeForce RTX 3090
//	GPU UUID:        GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b
//	Bus Location:    0000:41:00.0
//
// The files are input from the host's kernel driver, read through os.Root
// (no path leaves the proc tree) with hard limits: at most gpuScanEntries
// directory entries, each file at most gpuInfoMaxBytes, at most MaxGPUs
// GPUs. Anything malformed is skipped, never an error.

const (
	gpuDir          = "driver/nvidia/gpus"
	gpuInfoMaxBytes = 4 << 10 // one information file
	gpuScanEntries  = 64      // directory entries looked at
)

// readGPUs lists the NVIDIA GPUs of the proc tree root
// (driver/nvidia/gpus/*/information: Model, GPU UUID, Bus Location),
// sorted by bus address, at most MaxGPUs. A missing directory means none.
// The local probe's Facts calls it.
func readGPUs(root *os.Root) []GPU {
	if root == nil {
		return nil
	}
	dir, err := root.Open(gpuDir)
	if err != nil {
		return nil
	}
	entries, _ := dir.ReadDir(gpuScanEntries)
	dir.Close()

	var all []GPU
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if g, ok := readGPUInfo(root, e.Name()); ok {
			all = append(all, g)
		}
	}
	slices.SortStableFunc(all, func(a, b GPU) int { return compareBus(a.BusID, b.BusID) })
	var gpus []GPU
	seen := map[string]bool{}
	for _, g := range all { // a UUID listed twice counts once, at its first bus address
		if !seen[g.UUID] {
			seen[g.UUID] = true
			gpus = append(gpus, g)
		}
	}
	if len(gpus) > MaxGPUs {
		gpus = gpus[:MaxGPUs]
	}
	for i := range gpus {
		gpus[i].Index = i
	}
	return gpus
}

// readGPUInfo parses one GPU's information file; ok is false when the file
// is missing, too large or lacks a valid UUID and bus address.
func readGPUInfo(root *os.Root, name string) (GPU, bool) {
	f, err := root.Open(path.Join(gpuDir, name, "information"))
	if err != nil {
		return GPU{}, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, gpuInfoMaxBytes+1))
	if err != nil || len(b) > gpuInfoMaxBytes {
		return GPU{}, false
	}
	var g GPU
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		key, value, found := strings.Cut(sc.Text(), ":")
		if !found {
			continue
		}
		// The first valid value of each key wins; junk lines are ignored.
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "Model":
			if g.Model == "" {
				g.Model = cleanModel(value)
			}
		case "GPU UUID":
			if u := strings.ToLower(value); g.UUID == "" && strings.HasPrefix(u, "gpu-") && reGPUID.MatchString("GPU-"+u[4:]) {
				g.UUID = "GPU-" + u[4:]
			}
		case "Bus Location":
			if v := strings.ToLower(value); g.BusID == "" && reBusID.MatchString(v) {
				g.BusID = v
			}
		}
	}
	if g.BusID == "" { // fall back to the directory's name (the bus address)
		g.BusID = strings.ToLower(name)
	}
	if !reGPUID.MatchString(g.UUID) || !reBusID.MatchString(g.BusID) {
		return GPU{}, false
	}
	return g, true
}

// cleanModel keeps printable characters and at most MaxGPUModel bytes
// (whole characters).
func cleanModel(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > MaxGPUModel {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// compareBus orders PCI addresses (domain:bus:device.function, hex)
// numerically; addresses that do not parse sort after those that do, by
// text.
func compareBus(a, b string) int {
	pa, oka := parseBus(a)
	pb, okb := parseBus(b)
	switch {
	case oka && okb:
		return slices.Compare(pa[:], pb[:])
	case oka:
		return -1
	case okb:
		return 1
	}
	return cmp.Compare(a, b)
}

func parseBus(s string) ([4]uint64, bool) {
	var p [4]uint64
	n, err := fmt.Sscanf(s, "%x:%x:%x.%x", &p[0], &p[1], &p[2], &p[3])
	return p, err == nil && n == 4
}
