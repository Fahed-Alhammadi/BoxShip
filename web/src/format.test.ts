import { describe, expect, it } from "vitest";
import { formatBytes, formatDate, shortId } from "./format";

describe("format", () => {
  it("formats bytes in binary units", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1536)).toBe("1.5 KiB");
    expect(formatBytes(12 * 1024 * 1024)).toBe("12 MiB");
    expect(formatBytes(8 * 1024 ** 3)).toBe("8.0 GiB");
    expect(formatBytes(-1)).toBe("—");
  });

  it("shortens IDs and hides zero dates", () => {
    expect(shortId("sha256:0123456789abcdef")).toBe("0123456789ab");
    expect(formatDate("0001-01-01T00:00:00Z")).toBe("—");
    expect(formatDate(undefined)).toBe("—");
  });
});
