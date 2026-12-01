// Reads a chosen PNG or JPEG in the browser: its type by magic bytes, its
// size from the header, and a data: URL for the preview (the page's CSP
// allows data: images, not blob:). The server checks everything again.

export type ImageType = "image/png" | "image/jpeg";

export interface ImageInfo {
  type: ImageType;
  width: number;
  height: number;
}

const PNG_MAGIC = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];

/** The type and size of a PNG or JPEG from its bytes; null for anything else or a broken header. */
export function imageInfo(b: Uint8Array): ImageInfo | null {
  if (b.length >= 24 && PNG_MAGIC.every((v, i) => b[i] === v)) {
    const view = new DataView(b.buffer, b.byteOffset, b.byteLength);
    // IHDR is always the first chunk: length(4) "IHDR"(4) width(4) height(4).
    if (String.fromCharCode(b[12], b[13], b[14], b[15]) !== "IHDR") return null;
    return { type: "image/png", width: view.getUint32(16), height: view.getUint32(20) };
  }
  if (b.length >= 4 && b[0] === 0xff && b[1] === 0xd8 && b[2] === 0xff) {
    let i = 2;
    while (i + 9 < b.length) {
      if (b[i] !== 0xff) return null;
      const marker = b[i + 1];
      if (marker === 0xff) {
        i++; // fill byte
        continue;
      }
      // SOF0–SOF15 carry the size, except DHT (C4), JPG (C8) and DAC (CC).
      if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc) {
        return { type: "image/jpeg", height: (b[i + 5] << 8) | b[i + 6], width: (b[i + 7] << 8) | b[i + 8] };
      }
      if (marker === 0xd9 || marker === 0xda) return null; // end or scan before any frame header
      i += 2 + ((b[i + 2] << 8) | b[i + 3]);
    }
    return null;
  }
  return null;
}

function toBase64(b: Uint8Array): string {
  let s = "";
  for (let i = 0; i < b.length; i += 0x8000) s += String.fromCharCode(...b.subarray(i, i + 0x8000));
  return btoa(s);
}

function readBytes(file: Blob): Promise<Uint8Array> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error("could not read the file"));
    reader.onload = () => resolve(new Uint8Array(reader.result as ArrayBuffer));
    reader.readAsArrayBuffer(file);
  });
}

/** Reads a file for upload: null when it is not a readable PNG or JPEG. */
export async function readImageFile(file: Blob): Promise<(ImageInfo & { dataUrl: string }) | null> {
  const bytes = await readBytes(file);
  const info = imageInfo(bytes);
  if (!info) return null;
  return { ...info, dataUrl: `data:${info.type};base64,${toBase64(bytes)}` };
}
