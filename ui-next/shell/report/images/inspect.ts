// Reads what a PNG or JPEG file says about itself from its first bytes, so that a refused file is refused before any pixel is decoded. No DOM here.

export const MAX_IMAGES = 3;
export const MAX_INPUT_BYTES = 10 * 1024 * 1024;
export const MAX_PIXELS = 16_000_000;
export const MAX_EDGE = 2560;
/** The size a finished image should stay under; above it the person is asked to make it smaller or remove it. */
export const SOFT_OUTPUT_BYTES = 2 * 1024 * 1024;

export type ImageMediaType = 'image/png' | 'image/jpeg';

export type Inspected = {
  readonly mediaType: ImageMediaType;
  readonly width: number;
  readonly height: number;
};

export type Inspection =
  | { readonly ok: true; readonly image: Inspected }
  | { readonly ok: false; readonly reason: string };

const PNG = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];

const refuse = (reason: string): Inspection => ({ ok: false, reason });

function u32(bytes: Uint8Array, at: number): number {
  return ((bytes[at] << 24) | (bytes[at + 1] << 16) | (bytes[at + 2] << 8) | bytes[at + 3]) >>> 0;
}

function u16(bytes: Uint8Array, at: number): number {
  return (bytes[at] << 8) | bytes[at + 1];
}

// Only for fresh canvas output, never the original file. WebKit adds EXIF and
// colour profiles even to an empty canvas. Keep complete chunks (including
// their CRCs) and compact the owned buffer without recompressing any pixels.
const pixelChunks: Readonly<Record<string, true>> = {
  IHDR: true,
  PLTE: true,
  tRNS: true,
  IDAT: true,
  IEND: true,
};

export function canvasPixels<T extends ArrayBufferLike>(
  bytes: Uint8Array<T>,
  type: ImageMediaType,
): Uint8Array<T> {
  const png = type === 'image/png';
  let read = png ? 8 : 2;
  let write = read;
  while (read + (png ? 12 : 4) <= bytes.length) {
    const size = png ? u32(bytes, read) + 12 : u16(bytes, read + 2) + 2;
    if (size < 4 || read + size > bytes.length || (!png && bytes[read] !== 0xff)) {
      break;
    }

    const marker = bytes[read + 1];
    const chunk = png ? String.fromCharCode(...bytes.subarray(read + 4, read + 8)) : '';
    // The JPEG entropy stream is not a sequence of header segments.
    if (!png && marker === 0xda) {
      if (write !== read) {
        bytes.copyWithin(write, read);
      }

      return bytes.subarray(0, write + bytes.length - read);
    }

    if (
      png ? Object.hasOwn(pixelChunks, chunk) : marker !== 0xfe && (marker < 0xe0 || marker > 0xef)
    ) {
      if (write !== read) {
        bytes.copyWithin(write, read, read + size);
      }

      write += size;
    }

    if (chunk === 'IEND') {
      return bytes.subarray(0, write);
    }

    read += size;
  }

  throw new Error('The image could not be saved again.');
}

function inspectPng(bytes: Uint8Array): Inspection {
  if (
    bytes.length < 33 ||
    u32(bytes, 8) !== 13 ||
    String.fromCharCode(...bytes.subarray(12, 16)) !== 'IHDR'
  ) {
    return refuse('This PNG is damaged.');
  }

  const width = u32(bytes, 16);
  const height = u32(bytes, 20);
  // Chunks follow the header; an animation control chunk comes before the first image data.
  let at = 33;
  while (at + 8 <= bytes.length) {
    const length = u32(bytes, at);
    const kind = String.fromCharCode(...bytes.subarray(at + 4, at + 8));
    if (kind === 'acTL') {
      return refuse('Animated images are not supported. Use a still image.');
    }

    if (kind === 'IDAT' || kind === 'IEND') {
      break;
    }

    at += 12 + length;
  }

  return { ok: true, image: { mediaType: 'image/png', width, height } };
}

function inspectJpeg(bytes: Uint8Array): Inspection {
  let at = 2;
  while (at + 4 <= bytes.length) {
    if (bytes[at] !== 0xff) {
      return refuse('This JPEG is damaged.');
    }

    const marker = bytes[at + 1];
    if (marker === 0xff) {
      at += 1;
      continue;
    }

    if (marker === 0xd8 || marker === 0x01 || (marker >= 0xd0 && marker <= 0xd7)) {
      at += 2;
      continue;
    }

    const length = u16(bytes, at + 2);
    // Start of frame, except the tables that share the range (DHT, JPG, DAC).
    if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc) {
      if (at + 9 > bytes.length) {
        return refuse('This JPEG is damaged.');
      }

      return {
        ok: true,
        image: { mediaType: 'image/jpeg', height: u16(bytes, at + 5), width: u16(bytes, at + 7) },
      };
    }

    if (marker === 0xda) {
      break;
    }

    at += 2 + length;
  }

  return refuse('This JPEG is damaged.');
}

/** Names the type, the dimensions and whether the file may be decoded at all. Reads headers only. */
export function inspect(bytes: Uint8Array): Inspection {
  if (bytes.length > MAX_INPUT_BYTES) {
    return refuse('This image is larger than 10 MiB.');
  }

  let result: Inspection;
  if (bytes.length >= 8 && PNG.every((value, index) => bytes[index] === value)) {
    result = inspectPng(bytes);
  } else if (bytes.length >= 4 && bytes[0] === 0xff && bytes[1] === 0xd8) {
    result = inspectJpeg(bytes);
  } else {
    return refuse('Only PNG and JPEG images are supported.');
  }

  if (!result.ok) {
    return result;
  }

  const { width, height } = result.image;
  if (width < 1 || height < 1) {
    return refuse('This image has no size.');
  }

  if (width * height > MAX_PIXELS) {
    return refuse('This image is larger than 16 megapixels.');
  }

  return result;
}

/** The size that keeps the long edge at or under `edge`, rounded, never under 1. Unchanged when it fits. */
export function fitEdge(
  width: number,
  height: number,
  edge = MAX_EDGE,
): { readonly width: number; readonly height: number } {
  const long = Math.max(width, height);
  if (long <= edge) {
    return { width, height };
  }

  const scale = edge / long;
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  };
}
