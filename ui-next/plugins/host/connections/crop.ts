// The geometry of the crop of a picture: which square of it the tile shows. Positions are shares of the side of the square, so one crop is drawn at any size.

/** `fill`: the picture covers the square, `zoom` times (1 to `ZOOM_MAX`), and `x` and `y` move it off the centre. `fit`: the whole picture stands in the square. */
export type Crop = {
  readonly fit: 'fill' | 'fit';
  readonly zoom: number;
  readonly x: number;
  readonly y: number;
};

export const ZOOM_MAX = 4;
export const CENTRED: Crop = { fit: 'fill', zoom: 1, x: 0, y: 0 };

type Size = { readonly width: number; readonly height: number };
type Placed = Size & { readonly left: number; readonly top: number };

const limited = (value: number, most: number): number => Math.max(-most, Math.min(most, value));

/** How large the picture is drawn for a square of side 1. */
function drawn({ width, height }: Size, { fit, zoom }: Crop): Size {
  const scale = fit === 'fit' ? 1 / Math.max(width, height) : zoom / Math.min(width, height);
  return { width: width * scale, height: height * scale };
}

/** The crop with its offset inside the picture: the square is always covered. */
export function held(picture: Size, crop: Crop): Crop {
  const { width, height } = drawn(picture, crop);
  return crop.fit === 'fit'
    ? { ...crop, x: 0, y: 0 }
    : { ...crop, x: limited(crop.x, (width - 1) / 2), y: limited(crop.y, (height - 1) / 2) };
}

/** The crop at another zoom, with what is at the centre of the square still there. */
export function zoomed(picture: Size, crop: Crop, to: number): Crop {
  const zoom = Math.max(1, Math.min(ZOOM_MAX, to));
  const by = zoom / crop.zoom;
  return held(picture, { ...crop, zoom, x: crop.x * by, y: crop.y * by });
}

/** Where the picture lies for a square of `side`, from the square's own corner. */
export function placed(picture: Size, crop: Crop, side: number): Placed {
  const { width, height } = drawn(picture, crop);
  const { x, y } = held(picture, crop);
  return {
    width: width * side,
    height: height * side,
    left: ((1 - width) / 2 + x) * side,
    top: ((1 - height) / 2 + y) * side,
  };
}

/** How a picture is looked at for whether there is anything on it: small, as a line that is lost at this size is lost in the tile. */
const LOOKED_AT = 64;

/** Whether nothing of a picture shows. Throws for one that the window may not read: it could not be cropped either. */
export function isBlank(picture: HTMLImageElement): boolean {
  const { context } = drawnOn(picture, { ...CENTRED, fit: 'fit' }, LOOKED_AT);
  const { data } = context.getImageData(0, 0, LOOKED_AT, LOOKED_AT);
  for (let at = 3; at < data.length; at += 4) {
    if (data[at] !== 0) {
      return false;
    }
  }

  return true;
}

/** The square of the picture that the crop shows, as the data URL of a PNG of `side` pixels. */
export function cropped(picture: HTMLImageElement, crop: Crop, side: number): string {
  return drawnOn(picture, crop, side).canvas.toDataURL('image/png');
}

function drawnOn(picture: HTMLImageElement, crop: Crop, side: number) {
  const canvas = document.createElement('canvas');
  canvas.width = side;
  canvas.height = side;
  const context = canvas.getContext('2d');
  if (context === null) {
    throw new Error('This window cannot draw a picture.');
  }

  const { left, top, width, height } = placed(
    { width: picture.naturalWidth, height: picture.naturalHeight },
    crop,
    side,
  );
  context.imageSmoothingQuality = 'high';
  context.drawImage(picture, left, top, width, height);
  return { canvas, context };
}
