package docker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
)

// The GPU readings helper reads load, temperature, memory, power and fan
// of a host's NVIDIA GPUs. The driver only tells them to its own library,
// so the helper runs the host's nvidia-smi: the NVIDIA runtime (or CDI)
// puts that program and its libraries into any container that asks for a
// GPU with the "utility" capability. It needs glibc, which BoxShip's
// image has since it is built on Debian.
//
// The container is the volume helper's with a tighter lockdown: nobody
// (65534:65534), no capabilities, no network, read-only root file system,
// no mount but the /data tmpfs, and a fixed command line. Nothing in the
// request comes from a user or an agent message.

// Limits of one GPU helper run.
const (
	// MaxGPUReadings is the most GPUs one run reports (hostprobe.MaxGPUs).
	MaxGPUReadings = 16
	gpuMaxOut      = 8 << 10
	gpuUser        = "65534:65534"
	// GPUHelperBinary is where the NVIDIA runtime puts nvidia-smi.
	GPUHelperBinary = "/usr/bin/nvidia-smi"

	// The NVIDIA hooks run inside the helper's own limits when it is
	// created, and they are Go programs that need threads: with the other
	// helpers' 16 processes they die with "pthread_create failed"
	// (seen on a real host with BoxShip 1.11.0).
	gpuHelperPids   = 512
	gpuHelperMemory = 256 << 20

	gpuMaxPercent = 100
	gpuMaxCelsius = 200
	gpuMaxWatts   = 5000
	gpuMaxMiB     = 16 << 20 // 16 TiB
)

// gpuQuery is the order of the fields in each line of the helper's output.
var gpuQuery = []string{
	"index", "uuid", "utilization.gpu", "temperature.gpu",
	"memory.used", "memory.total", "power.draw", "fan.speed",
}

var reReadingUUID = regexp.MustCompile(`^GPU-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// GPUReading is one GPU's state as nvidia-smi reported it. A nil value was
// not reported by the GPU (a passive card has no fan, some cards no power
// sensor): it is never shown as zero.
type GPUReading struct {
	Index       int      `json:"index"`
	UUID        string   `json:"uuid"`
	Load        *float64 `json:"load"`        // percent, 0-100
	Temperature *float64 `json:"temperature"` // °C
	MemoryUsed  *int64   `json:"memoryUsed"`  // bytes
	MemoryTotal *int64   `json:"memoryTotal"` // bytes
	Power       *float64 `json:"power"`       // watts
	Fan         *float64 `json:"fan"`         // percent, 0-100
}

// GPUHelperRequest is the create request of a GPU readings helper on image
// (BoxShip's own image ID on that host).
func GPUHelperRequest(image string) CreateRequest {
	req := helperRequest(image, nil, mount.Mount{})
	req.Config.Entrypoint = []string{GPUHelperBinary}
	req.Config.Cmd = []string{"--query-gpu=" + strings.Join(gpuQuery, ","), "--format=csv,noheader,nounits"}
	req.Config.User = gpuUser
	req.Host.CapAdd = nil
	req.Host.Mounts = req.Host.Mounts[1:] // only the /data tmpfs
	pids := int64(gpuHelperPids)
	req.Host.Resources.PidsLimit = &pids
	req.Host.Resources.Memory = gpuHelperMemory
	// What `docker run --gpus all,capabilities=utility` asks for.
	req.Host.DeviceRequests = []container.DeviceRequest{{Count: -1, Capabilities: [][]string{{"gpu", "utility"}}}}
	return req
}

// ErrGPUHelperFailed: nvidia-smi ran but exited with an error.
var ErrGPUHelperFailed = errors.New("GPU readings failed")

// RunGPUHelper runs the GPU readings helper on image and returns one
// reading per GPU, ordered by index. Its output is at most 8 KiB of CSV,
// strictly parsed; the container is removed whatever happens. An engine
// that cannot give a container a GPU, or an image without glibc (BoxShip
// before 1.11), fails when the container is created or started.
func RunGPUHelper(ctx context.Context, api API, image string) ([]GPUReading, error) {
	if image == "" {
		return nil, errors.New("no image for the GPU helper")
	}
	var out bytes.Buffer
	res, err := runHelper(ctx, api, GPUHelperRequest(image), &out, gpuMaxOut)
	if err != nil {
		return nil, err
	}
	if res.Exit != 0 {
		msg := res.Stderr
		if msg == "" { // nvidia-smi writes its errors to stdout
			msg = out.String()
		}
		if strings.TrimSpace(msg) == "" {
			msg = "exit code " + strconv.Itoa(res.Exit)
		}
		return nil, fmt.Errorf("%w: %s", ErrGPUHelperFailed, cleanHelperText(msg))
	}
	return parseGPUReadings(out.Bytes())
}

// parseGPUReadings parses nvidia-smi's CSV: one line per GPU with exactly
// the gpuQuery fields. A field the GPU does not report ("[N/A]",
// "[Not Supported]"…) becomes nil; anything else that is not a number in
// range fails the whole answer.
func parseGPUReadings(b []byte) ([]GPUReading, error) {
	var out []GPUReading
	seen := map[int]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if len(out) == MaxGPUReadings {
			return nil, errors.New("GPU helper output: too many GPUs")
		}
		f := strings.Split(line, ",")
		if len(f) != len(gpuQuery) {
			return nil, fmt.Errorf("GPU helper output: %d fields in a line, want %d", len(f), len(gpuQuery))
		}
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		idx, err := strconv.Atoi(f[0])
		if err != nil || idx < 0 || idx >= 1024 || seen[idx] {
			return nil, errors.New("GPU helper output: bad GPU index")
		}
		seen[idx] = true
		uuid := f[1]
		if len(uuid) > 4 {
			uuid = "GPU-" + strings.ToLower(uuid[4:])
		}
		if !strings.HasPrefix(f[1], "GPU-") || !reReadingUUID.MatchString(uuid) {
			return nil, errors.New("GPU helper output: bad GPU ID")
		}
		r := GPUReading{Index: idx, UUID: uuid}
		var used, total *float64
		for _, v := range []struct {
			text string
			max  float64
			dst  **float64
		}{
			{f[2], gpuMaxPercent, &r.Load}, {f[3], gpuMaxCelsius, &r.Temperature},
			{f[4], gpuMaxMiB, &used}, {f[5], gpuMaxMiB, &total},
			{f[6], gpuMaxWatts, &r.Power}, {f[7], gpuMaxPercent, &r.Fan},
		} {
			n, err := gpuNumber(v.text, v.max)
			if err != nil {
				return nil, err
			}
			*v.dst = n
		}
		r.MemoryUsed, r.MemoryTotal = mib(used), mib(total)
		if r.MemoryUsed != nil && r.MemoryTotal != nil && *r.MemoryUsed > *r.MemoryTotal {
			return nil, errors.New("GPU helper output: memory used above total")
		}
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("GPU helper output: %w", err)
	}
	if len(out) == 0 {
		return nil, errors.New("GPU helper output: no GPU listed")
	}
	// Ordered by index (nvidia-smi lists them so; never trust it).
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Index < out[j-1].Index; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// gpuNumber parses one value: nil for "not reported" ("[N/A]",
// "[Not Supported]", "N/A"…), else a number from 0 to max.
func gpuNumber(s string, max float64) (*float64, error) {
	if s == "" || strings.HasPrefix(s, "[") || strings.EqualFold(s, "N/A") {
		return nil, nil
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(n) || n < 0 || n > max {
		return nil, errors.New("GPU helper output: value out of range")
	}
	return &n, nil
}

// mib turns MiB into bytes.
func mib(v *float64) *int64 {
	if v == nil {
		return nil
	}
	n := int64(math.Round(*v)) << 20
	return &n
}

// IsExecMissing reports whether err is the engine refusing to start a
// container because its program is not there or cannot run: nvidia-smi was
// not added by the runtime, or the image has no glibc for it (an image
// older than BoxShip 1.11).
func IsExecMissing(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "no such file or directory") ||
		strings.Contains(s, "executable file not found") ||
		strings.Contains(s, "exec format error")
}
