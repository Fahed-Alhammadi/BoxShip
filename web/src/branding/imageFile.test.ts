import { describe, expect, it } from "vitest";
import { imageInfo, readImageFile } from "./imageFile";
import { jpegHeader, pngHeader } from "./testImages";

describe("imageInfo", () => {
  it("reads PNG and JPEG sizes", () => {
    expect(imageInfo(pngHeader(200, 50))).toEqual({ type: "image/png", width: 200, height: 50 });
    expect(imageInfo(jpegHeader(640, 480))).toEqual({ type: "image/jpeg", width: 640, height: 480 });
  });

  it("refuses everything else", () => {
    const enc = new TextEncoder();
    for (const s of [
      '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>',
      "GIF89a......",
      "RIFF....WEBPVP8 ",
      "",
    ]) {
      expect(imageInfo(enc.encode(s))).toBeNull();
    }
    expect(imageInfo(pngHeader(1, 1).slice(0, 20))).toBeNull();
    expect(imageInfo(new Uint8Array([0xff, 0xd8, 0xff, 0xd9, 0, 0, 0, 0, 0, 0, 0]))).toBeNull();
  });

  it("reads a file into a data URL", async () => {
    const info = await readImageFile(new Blob([pngHeader(32, 32) as BlobPart]));
    expect(info?.type).toBe("image/png");
    expect(info?.width).toBe(32);
    expect(info?.dataUrl.startsWith("data:image/png;base64,iVBORw0KGgo")).toBe(true);
    expect(await readImageFile(new Blob(["<svg/>"]))).toBeNull();
  });
});
