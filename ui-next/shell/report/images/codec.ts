// Decode one file at a time, apply orientation, draw in sRGB, then strip encoder metadata.
// The unmodified bytes are never kept: the caller holds the finished data URL only.

import {
  canvasPixels,
  fitEdge,
  inspect,
  MAX_EDGE,
  MAX_INPUT_BYTES,
  type ImageMediaType,
} from './inspect';

/** A finished image, as the report holds it and sends it. */
export type Picture = {
  readonly id: number;
  readonly mediaType: ImageMediaType;
  readonly width: number;
  readonly height: number;
  readonly bytes: number;
  readonly dataUrl: string;
};

export type ImageCodec = {
  /** Checks, decodes and re-encodes a picked or pasted file. Rejects with a sentence the person can read. */
  readonly ingest: (file: Blob) => Promise<Picture>;
  /** Draws a finished picture on a canvas to edit it. */
  readonly load: (picture: Picture) => Promise<HTMLCanvasElement>;
  /** Flattens a canvas to a finished picture of the same type. */
  readonly encode: (canvas: HTMLCanvasElement, mediaType: ImageMediaType) => Promise<Picture>;
  /** The same picture with its sides at three quarters. Asked for by the person, never done silently. */
  readonly shrink: (picture: Picture) => Promise<Picture>;
};

const JPEG_QUALITY = 0.9;
let counter = 0;

function canvasOf(width: number, height: number): HTMLCanvasElement {
  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  return canvas;
}

function context(canvas: HTMLCanvasElement): CanvasRenderingContext2D {
  const ctx = canvas.getContext('2d', { colorSpace: 'srgb' });
  if (ctx === null) {
    throw new Error('This window cannot draw images.');
  }

  return ctx;
}

async function toDataUrl(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === 'string') {
        resolve(reader.result);
      } else {
        reject(new Error('The image could not be read.'));
      }
    };

    reader.onerror = () => {
      reject(new Error('The image could not be read.'));
    };

    reader.readAsDataURL(blob);
  });
}

async function encode(canvas: HTMLCanvasElement, mediaType: ImageMediaType): Promise<Picture> {
  // A JPEG has no alpha: paint on white so that transparent pixels do not turn black.
  let source = canvas;
  if (mediaType === 'image/jpeg') {
    source = canvasOf(canvas.width, canvas.height);
    const ctx = context(source);
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, source.width, source.height);
    ctx.drawImage(canvas, 0, 0);
  }

  const blob = await new Promise<Blob | null>((resolve) => {
    source.toBlob(resolve, mediaType, JPEG_QUALITY);
  });
  if (blob === null || blob.type !== mediaType) {
    throw new Error('The image could not be saved again.');
  }

  const pixels = canvasPixels(new Uint8Array(await blob.arrayBuffer()), mediaType);
  const clean = pixels.length === blob.size ? blob : new Blob([pixels], { type: mediaType });
  counter += 1;
  return {
    id: counter,
    mediaType,
    width: canvas.width,
    height: canvas.height,
    bytes: clean.size,
    dataUrl: await toDataUrl(clean),
  };
}

async function bitmapOf(blob: Blob): Promise<ImageBitmap> {
  try {
    return await createImageBitmap(blob, {
      imageOrientation: 'from-image',
      colorSpaceConversion: 'default',
    });
  } catch {
    throw new Error('This image could not be decoded.');
  }
}

async function ingest(file: Blob): Promise<Picture> {
  if (file.size > MAX_INPUT_BYTES) {
    throw new Error('This image is larger than 10 MiB.');
  }

  // The headers are read from the bytes (at most 10 MiB): a PNG's animation chunk and either type's dimensions are checked before anything is decoded.
  const checked = inspect(new Uint8Array(await file.arrayBuffer()));
  if (!checked.ok) {
    throw new Error(checked.reason);
  }

  const bitmap = await bitmapOf(file);
  try {
    const size = fitEdge(bitmap.width, bitmap.height, MAX_EDGE);
    const canvas = canvasOf(size.width, size.height);
    context(canvas).drawImage(bitmap, 0, 0, size.width, size.height);
    return await encode(canvas, checked.image.mediaType);
  } finally {
    bitmap.close();
  }
}

export const browserCodec: ImageCodec = {
  ingest,
  encode,
  load: async (picture) => {
    const blob = await (await fetch(picture.dataUrl)).blob();
    const bitmap = await bitmapOf(blob);
    try {
      const canvas = canvasOf(bitmap.width, bitmap.height);
      context(canvas).drawImage(bitmap, 0, 0);
      return canvas;
    } finally {
      bitmap.close();
    }
  },
  shrink: async (picture) => {
    const blob = await (await fetch(picture.dataUrl)).blob();
    const bitmap = await bitmapOf(blob);
    try {
      const canvas = canvasOf(
        Math.max(1, Math.round(bitmap.width * 0.75)),
        Math.max(1, Math.round(bitmap.height * 0.75)),
      );
      context(canvas).drawImage(bitmap, 0, 0, canvas.width, canvas.height);
      return await encode(canvas, picture.mediaType);
    } finally {
      bitmap.close();
    }
  },
};
