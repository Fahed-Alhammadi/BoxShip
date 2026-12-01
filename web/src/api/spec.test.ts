import { describe, expect, it } from "vitest";
import {
  bytesToMb,
  cpusToNano,
  duplicateSpec,
  emptySpec,
  isAbsPath,
  mbToBytes,
  nanoToCpus,
  normalizeSpec,
  parseEnvFile,
  validateGpu,
  validateSpec,
  type ContainerSpec,
  type GpuSpec,
  type RawContainerSpec,
} from "./spec";

const spec = (patch: Partial<ContainerSpec>): ContainerSpec => ({ ...emptySpec(), image: "nginx", ...patch });

describe("parseEnvFile", () => {
  it("handles comments, export, quotes and inline comments", () => {
    const text = [
      "# a comment",
      "",
      "PLAIN=value",
      "export EXPORTED=yes",
      'DOUBLE="two words # not a comment"',
      "SINGLE='literal $HOME \\n'",
      'ESCAPED="line1\\nline2 \\"q\\""',
      "INLINE=abc # trailing comment",
      "HASH=a#b",
      "EMPTY=",
      "  SPACED = padded  ",
      "\r",
    ].join("\r\n");
    expect(parseEnvFile(text)).toEqual({
      entries: [
        "PLAIN=value",
        "EXPORTED=yes",
        "DOUBLE=two words # not a comment",
        "SINGLE=literal $HOME \\n",
        'ESCAPED=line1\nline2 "q"',
        "INLINE=abc",
        "HASH=a#b",
        "EMPTY=",
        "SPACED=padded",
      ],
      errors: [],
    });
  });

  it("reports bad lines by number", () => {
    expect(parseEnvFile('OK=1\nnot a pair\n=x\nQ="open\nS=\'open').errors).toEqual([
      "line 2: expected KEY=value",
      "line 3: expected KEY=value",
      "line 4: missing closing quote",
      "line 5: missing closing quote",
    ]);
  });
});

describe("unit conversion", () => {
  it("converts MB and CPUs both ways", () => {
    expect(mbToBytes("512")).toBe(536870912);
    expect(mbToBytes("0.5")).toBe(524288);
    expect(mbToBytes("")).toBe(0);
    expect(mbToBytes("lots")).toBeNaN();
    expect(mbToBytes("-1")).toBeNaN();
    expect(bytesToMb(536870912)).toBe("512");
    expect(bytesToMb(0)).toBe("");
    expect(cpusToNano("1.5")).toBe(1_500_000_000);
    expect(cpusToNano("")).toBe(0);
    expect(cpusToNano("x")).toBeNaN();
    expect(nanoToCpus(250_000_000)).toBe("0.25");
    expect(nanoToCpus(0)).toBe("");
  });
});

describe("validateSpec", () => {
  it.each([
    [spec({}), null],
    [spec({ image: "" }), "image"],
    [spec({ name: "-x" }), "name"],
    [spec({ env: ["A=1", "B"] }), "env[1]"],
    [spec({ ports: [{ hostIp: "", hostPort: 0, containerPort: 0, protocol: "tcp" }] }), "ports[0].containerPort"],
    [spec({ ports: [{ hostIp: "1.2.3", hostPort: 0, containerPort: 80, protocol: "tcp" }] }), "ports[0].hostIp"],
    [
      spec({
        ports: [
          { hostIp: "", hostPort: 8080, containerPort: 80, protocol: "tcp" },
          { hostIp: "", hostPort: 8080, containerPort: 81, protocol: "tcp" },
        ],
      }),
      "ports[1].hostPort",
    ],
    [spec({ mounts: [{ type: "bind", source: "rel", target: "/x", readOnly: false, tmpfsSizeBytes: 0 }] }), "mounts[0].source"],
    [spec({ mounts: [{ type: "volume", source: "", target: "/a/../b", readOnly: false, tmpfsSizeBytes: 0 }] }), "mounts[0].target"],
    [spec({ network: "bridge", aliases: ["a"] }), "aliases"],
    [spec({ network: "front", ipv4: "300.1.1.1" }), "ipv4"],
    [spec({ resources: { ...emptySpec().resources, memoryBytes: NaN } }), "resources.memoryBytes"],
    [spec({ capAdd: ["NET_ADMIN", "nope"] }), "capAdd[1]"],
    [spec({ devices: [{ hostPath: "/etc/passwd", containerPath: "", perms: "" }] }), "devices[0].hostPath"],
    [spec({ devices: [{ hostPath: "/dev/fuse", containerPath: "", perms: "rr" }] }), "devices[0].perms"],
    [spec({ mounts: [{ type: "bind", source: "/a:b", target: "/x", readOnly: false, tmpfsSizeBytes: 0 }] }), "mounts[0].source"],
    [spec({ mounts: [{ type: "volume", source: "v", target: "/x:ro", readOnly: false, tmpfsSizeBytes: 0 }] }), "mounts[0].target"],
    [spec({ network: "container:vpn", ports: [{ hostIp: "", hostPort: 0, containerPort: 80, protocol: "tcp" }] }), "ports"],
    [spec({ network: "container:vpn", hostname: "x" }), "hostname"],
  ])("%#", (s, field) => {
    expect(validateSpec(s)?.field ?? null).toBe(field);
  });

  it("checks clean absolute paths", () => {
    expect(isAbsPath("/srv/data")).toBe(true);
    expect(isAbsPath("/")).toBe(true);
    for (const p of ["srv", "/srv/", "/a//b", "/a/./b", "/a/../b", ""]) expect(isAbsPath(p)).toBe(false);
  });
});

describe("duplicateSpec and normalizeSpec", () => {
  it("clears what would clash with the original", () => {
    const anon = "f".repeat(64);
    const d = duplicateSpec(
      spec({
        name: "web",
        network: "front",
        ipv4: "10.0.0.5",
        labels: { "com.docker.compose.project": "shop", keep: "1" },
        ports: [
          { hostIp: "", hostPort: 8080, containerPort: 80, protocol: "tcp" },
          { hostIp: "", hostPort: 0, containerPort: 443, protocol: "tcp" },
        ],
        mounts: [
          { type: "volume", source: anon, target: "/data", readOnly: false, tmpfsSizeBytes: 0 },
          { type: "volume", source: "shared", target: "/shared", readOnly: false, tmpfsSizeBytes: 0 },
        ],
      }),
    );
    expect(d.spec.name).toBe("web-copy");
    expect(d.spec.ports.map((p) => p.hostPort)).toEqual([0, 0]);
    expect(d.spec.ipv4).toBe("");
    expect(d.spec.labels).toEqual({ keep: "1" });
    expect(d.spec.mounts.map((m) => m.source)).toEqual(["", "shared"]);
    expect(d.notices).toHaveLength(6);
    expect(d.notices).toContain(
      "Shares data with the original: volume shared. Two containers writing the same files can corrupt them, so the copy is not started unless you choose to.",
    );
    expect(d.notices[0]).toBe("Host ports cleared to avoid a conflict; the copy gets random ones.");
  });

  it("turns nulls into empty lists", () => {
    const raw = { ...emptySpec(), image: "x", env: null, ports: null, labels: null, network: "" } as unknown as RawContainerSpec;
    const s = normalizeSpec(raw);
    expect(s.env).toEqual([]);
    expect(s.ports).toEqual([]);
    expect(s.labels).toEqual({});
    expect(s.network).toBe("bridge");
  });
});

describe("GPU requests", () => {
  const uuid = "GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b";
  it.each<[GpuSpec | null, string | null]>([
    [null, null],
    [{ mode: "" }, null],
    [{ mode: "all", capabilities: ["gpu", "utility", "compute"] }, null],
    [{ mode: "all" }, null],
    [{ mode: "count", count: 1 }, null],
    [{ mode: "count", count: 64 }, null],
    [{ mode: "count", count: 0 }, "gpu.count"],
    [{ mode: "count", count: 65 }, "gpu.count"],
    [{ mode: "count", count: 1.5 }, "gpu.count"],
    [{ mode: "all", count: 2 }, "gpu.count"],
    [{ mode: "devices", deviceIds: ["0", uuid, "MIG-6c1f8e2a-3b4d/1/0"] }, null],
    [{ mode: "devices", deviceIds: [] }, "gpu.deviceIds"],
    [{ mode: "devices", deviceIds: Array.from({ length: 17 }, (_, i) => String(i)) }, "gpu.deviceIds"],
    [{ mode: "devices", deviceIds: ["0", "../0"] }, "gpu.deviceIds[1]"],
    [{ mode: "devices", deviceIds: ["0", "0"] }, "gpu.deviceIds[1]"],
    [{ mode: "count", count: 1, deviceIds: ["0"] }, "gpu.deviceIds"],
    [{ mode: "all", capabilities: ["compute"] }, "gpu.capabilities"],
    [{ mode: "all", capabilities: ["gpu", "root"] }, "gpu.capabilities"],
    [{ mode: "all", capabilities: ["gpu", "gpu"] }, "gpu.capabilities"],
    [{ mode: "", capabilities: ["gpu"] }, "gpu.capabilities"],
    [{ mode: "custom" }, null],
    [{ mode: "custom", count: 3 }, "gpu.count"],
    [{ mode: "custom", deviceIds: ["0"] }, "gpu.deviceIds"],
    [{ mode: "custom", capabilities: ["gpu"] }, "gpu.capabilities"],
    [{ mode: "bogus" as GpuSpec["mode"] }, "gpu.mode"],
  ])("validate %j", (g, field) => {
    expect(validateGpu(g)?.field ?? null).toBe(field);
    expect(validateSpec(spec({ gpu: g }))?.field ?? null).toBe(field);
  });

  it("duplicate keeps a modelled GPU request and drops a custom one", () => {
    const gpu: GpuSpec = { mode: "devices", deviceIds: [uuid], capabilities: ["gpu"] };
    const kept = duplicateSpec(spec({ name: "cuda", gpu }));
    expect(kept.spec.gpu).toEqual(gpu);
    expect(kept.notices.some((n) => n.includes("GPU"))).toBe(false);

    const custom = duplicateSpec(spec({ name: "cuda", gpu: { mode: "custom" } }));
    expect("gpu" in custom.spec).toBe(false);
    expect(custom.notices).toContain("The GPU request set outside BoxShip is not copied: choose the GPUs in the GPU section.");
  });
});
