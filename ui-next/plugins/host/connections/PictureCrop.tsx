import { Button, FileButton, IconButton, SegmentedControl, Slider } from '@omniviewdev/kit';
import { useEffect, useRef, type DragEvent } from 'react';
import { CENTRED, held, placed, zoomed, ZOOM_MAX, type Crop } from './crop';
import styles from './IdentityEditor.module.css';

/** The side of the square in the stage, and the room round it, in pixels (`IdentityEditor.module.css`). */
const SIDE = 160;
const STEP = 1 / 32;
/** How much a pixel of the wheel, and of a pinch, zooms; and the pixels of a line of a wheel that counts in lines. */
const ROLLED = 0.002;
const PINCHED = 0.01;
const LINE = 16;
const PICTURES = ['.png', '.jpg', '.jpeg', '.webp', '.gif', '.svg'];

const MOVES: Readonly<Record<string, readonly [number, number]>> = {
  ArrowLeft: [-STEP, 0],
  ArrowRight: [STEP, 0],
  ArrowUp: [0, -STEP],
  ArrowDown: [0, STEP],
};

/** What takes a file that is dropped on it. */
const taking = (onFile: (file: File) => void) => ({
  onDragOver: (event: DragEvent) => {
    event.preventDefault();
  },
  onDrop: (event: DragEvent) => {
    event.preventDefault();
    const [file] = event.dataTransfer.files;
    if (file !== undefined) {
      onFile(file);
    }
  },
});

/** Takes the focus when it takes the place of the control that had it. */
function useFocus<T extends HTMLElement>(takes: boolean, selector?: string) {
  const root = useRef<T>(null);
  useEffect(() => {
    if (takes) {
      const { current } = root;
      (selector === undefined ? current : current?.querySelector<HTMLElement>(selector))?.focus();
    }
  }, [takes, selector]);
  return root;
}

/** The place to choose a picture, while there is none. */
export function PictureChoice({
  onFile,
  takesFocus,
  locked,
}: {
  /** Why nothing of it can change now. */
  readonly locked: string | undefined;
  readonly onFile: (file: File) => void;
  readonly takesFocus: boolean;
}) {
  const root = useFocus<HTMLDivElement>(takesFocus, 'button');
  return (
    <div ref={root} className={styles.drop} {...taking(onFile)}>
      <FileButton
        disabledReason={locked}
        icon="image"
        accept={PICTURES}
        onFiles={([file]) => {
          if (file !== undefined) {
            onFile(file);
          }
        }}
      >
        Choose picture…
      </FileButton>
    </div>
  );
}

/** The picture under the square that will be the tile: it is dragged, or moved with the arrows, and made larger with the slider or the wheel. */
export function PictureCrop({
  picture,
  name,
  crop,
  onCrop,
  onFile,
  onRemove,
  takesFocus,
  locked,
}: {
  /** Why nothing of it can change now. */
  readonly locked: string | undefined;
  readonly picture: HTMLImageElement;
  /** The name of the file, where the picture was chosen now. */
  readonly name: string | undefined;
  readonly crop: Crop;
  readonly onCrop: (crop: Crop) => void;
  readonly onFile: (file: File) => void;
  readonly onRemove: () => void;
  readonly takesFocus: boolean;
}) {
  const square = useFocus<HTMLButtonElement>(takesFocus);
  const drag = useRef<{ readonly x: number; readonly y: number; readonly from: Crop } | null>(null);
  const size = { width: picture.naturalWidth, height: picture.naturalHeight };
  const at = placed(size, crop, SIDE);
  const change = (next: Crop) => {
    onCrop(held(size, next));
  };
  const zoomTo = (zoom: number) => {
    onCrop(zoomed(size, crop, zoom));
  };
  // React listens to the wheel without a say over it: the sheet would scroll under the picture. A pinch of a touchpad is a wheel with Control.
  const wheel = useRef<(event: WheelEvent) => void>(() => undefined);
  useEffect(() => {
    wheel.current = (event) => {
      if (crop.fit === 'fill') {
        event.preventDefault();
        const lines = event.deltaMode === WheelEvent.DOM_DELTA_LINE ? LINE : 1;
        zoomTo(crop.zoom * Math.exp(-event.deltaY * lines * (event.ctrlKey ? PINCHED : ROLLED)));
      }
    };
  });
  useEffect(() => {
    const { current } = square;
    const listen = (event: WheelEvent) => {
      wheel.current(event);
    };
    current?.addEventListener('wheel', listen, { passive: false });
    return () => {
      current?.removeEventListener('wheel', listen);
    };
  }, [square]);
  const whole = locked ?? (crop.fit === 'fit' ? 'The whole picture is shown' : undefined);
  return (
    <div className={styles.picture} {...taking(onFile)}>
      <button
        ref={square}
        type="button"
        className={styles.crop}
        data-ov-area="window"
        aria-label="Move the picture"
        data-ov-fit={crop.fit}
        onPointerDown={(event) => {
          if (crop.fit === 'fill' && event.button === 0) {
            event.currentTarget.setPointerCapture(event.pointerId);
            drag.current = { x: event.clientX, y: event.clientY, from: crop };
          }
        }}
        onPointerMove={(event) => {
          const { current } = drag;
          if (current !== null) {
            change({
              ...current.from,
              x: current.from.x + (event.clientX - current.x) / SIDE,
              y: current.from.y + (event.clientY - current.y) / SIDE,
            });
          }
        }}
        onLostPointerCapture={() => {
          drag.current = null;
        }}
        onKeyDown={(event) => {
          const move = MOVES[event.key];
          if (move !== undefined && crop.fit === 'fill') {
            event.preventDefault();
            change({ ...crop, x: crop.x + move[0], y: crop.y + move[1] });
          }
        }}
      >
        <img
          src={picture.src}
          alt=""
          draggable={false}
          style={{
            '--_left': `${String(at.left)}px`,
            '--_top': `${String(at.top)}px`,
            '--_width': `${String(at.width)}px`,
            '--_height': `${String(at.height)}px`,
          }}
        />
        <span className={styles.square} aria-hidden="true" />
      </button>
      <div className={styles.controls}>
        {name === undefined ? null : (
          <span className={styles.file} data-ov-clip="">
            {name}
          </span>
        )}
        <SegmentedControl
          disabledReason={locked}
          label="Size"
          value={crop.fit}
          options={[
            { value: 'fill', label: 'Fill' },
            { value: 'fit', label: 'Fit' },
          ]}
          onValueChange={(fit) => {
            change({ ...CENTRED, fit });
          }}
        />
        <div className={styles.zoom}>
          <IconButton
            icon="minus"
            label="Zoom out"
            variant="ghost"
            disabledReason={whole}
            onClick={() => {
              zoomTo(crop.zoom - 0.25);
            }}
          />
          <div className={styles.slider}>
            <Slider
              label="Zoom"
              min={100}
              max={ZOOM_MAX * 100}
              step={5}
              unit="%"
              value={Math.round(crop.zoom * 100)}
              disabledReason={whole}
              onValueChange={(value) => {
                zoomTo(value / 100);
              }}
            />
          </div>
          <IconButton
            icon="plus"
            label="Zoom in"
            variant="ghost"
            disabledReason={whole}
            onClick={() => {
              zoomTo(crop.zoom + 0.25);
            }}
          />
        </div>
        <div className={styles.commands}>
          <FileButton
            disabledReason={locked}
            accept={PICTURES}
            onFiles={([file]) => {
              if (file !== undefined) {
                onFile(file);
              }
            }}
          >
            Replace…
          </FileButton>
          <Button variant="ghost" disabledReason={locked} onClick={onRemove}>
            Remove
          </Button>
        </div>
      </div>
    </div>
  );
}
