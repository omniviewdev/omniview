import {
  Button,
  Field,
  FormActions,
  Notice,
  NumberInput,
  SegmentedControl,
  Sheet,
  Text,
} from '@omniviewdev/kit';
import { useEffect, useRef, useState, type PointerEvent } from 'react';
import type { ImageCodec, Picture } from '../images/codec';
import { between, empty, toImage, within, type Rect } from '../images/geometry';
import styles from './Report.module.css';

type Mode = 'crop' | 'cover';

const NONE: Rect = { x: 0, y: 0, width: 0, height: 0 };

function copyOf(source: HTMLCanvasElement): HTMLCanvasElement {
  const canvas = document.createElement('canvas');
  canvas.width = source.width;
  canvas.height = source.height;
  canvas.getContext('2d')?.drawImage(source, 0, 0);
  return canvas;
}

export type ImageEditorProps = {
  readonly picture: Picture;
  readonly codec: ImageCodec;
  readonly onDone: (next: Picture) => void;
  readonly onClose: () => void;
};

/**
 * Crop and opaque cover rectangles over one picture. An edit changes the pixels at once (covered pixels are gone, not hidden behind a layer) and Done flattens and writes the picture again. The rectangle is drawn by dragging
 * and set by its four numbers, which is the keyboard's way.
 */
export function ImageEditor({ picture, codec, onDone, onClose }: ImageEditorProps) {
  const [working, setWorking] = useState<HTMLCanvasElement>();
  const [history, setHistory] = useState<readonly HTMLCanvasElement[]>([]);
  const [mode, setMode] = useState<Mode>('cover');
  const [rect, setRect] = useState<Rect>(NONE);
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);
  const [version, setVersion] = useState(0);
  const view = useRef<HTMLCanvasElement | null>(null);
  const anchor = useRef<{ readonly x: number; readonly y: number } | undefined>(undefined);

  useEffect(() => {
    let live = true;
    codec.load(picture).then(
      (canvas) => {
        if (live) {
          setWorking(canvas);
        }
      },
      (cause: unknown) => {
        if (live) {
          setError(cause instanceof Error ? cause.message : 'This image could not be opened.');
        }
      },
    );
    return () => {
      live = false;
    };
  }, [codec, picture]);

  // Draw the pixels and, over them, the rectangle: a dimmed outside for a crop, an outline for a cover.
  useEffect(() => {
    const target = view.current;
    if (target === null || working === undefined) {
      return;
    }

    target.width = working.width;
    target.height = working.height;
    const ctx = target.getContext('2d');
    if (ctx === null) {
      return;
    }

    ctx.drawImage(working, 0, 0);
    if (!empty(rect)) {
      const line = Math.max(2, Math.round(working.width / 400));
      if (mode === 'crop') {
        ctx.fillStyle = 'rgba(0, 0, 0, 0.55)';
        ctx.fillRect(0, 0, working.width, rect.y);
        ctx.fillRect(0, rect.y + rect.height, working.width, working.height - rect.y - rect.height);
        ctx.fillRect(0, rect.y, rect.x, rect.height);
        ctx.fillRect(rect.x + rect.width, rect.y, working.width - rect.x - rect.width, rect.height);
      } else {
        ctx.fillStyle = 'rgba(0, 0, 0, 0.6)';
        ctx.fillRect(rect.x, rect.y, rect.width, rect.height);
      }

      ctx.strokeStyle = '#ffd400';
      ctx.lineWidth = line;
      ctx.strokeRect(rect.x, rect.y, rect.width, rect.height);
    }
  }, [working, rect, mode, version]);

  const size =
    working === undefined
      ? { width: 0, height: 0 }
      : { width: working.width, height: working.height };

  const drag = (event: PointerEvent<HTMLCanvasElement>, phase: 'down' | 'move' | 'up'): void => {
    if (working === undefined) {
      return;
    }

    const box = event.currentTarget.getBoundingClientRect();
    const at = toImage(event.clientX, event.clientY, box, size);
    if (phase === 'down') {
      event.currentTarget.setPointerCapture(event.pointerId);
      anchor.current = at;
      setRect(NONE);
      return;
    }

    const from = anchor.current;
    if (from === undefined) {
      return;
    }

    setRect(between(from.x, from.y, at.x, at.y, size));
    if (phase === 'up') {
      anchor.current = undefined;
    }
  };

  const push = (next: HTMLCanvasElement): void => {
    if (working !== undefined) {
      setHistory((now) => [...now, working]);
    }

    setWorking(next);
    setRect(NONE);
    setVersion((now) => now + 1);
  };

  const apply = (): void => {
    if (working === undefined || empty(rect)) {
      return;
    }

    if (mode === 'cover') {
      const next = copyOf(working);
      const ctx = next.getContext('2d');
      if (ctx !== null) {
        ctx.fillStyle = '#000000';
        ctx.fillRect(rect.x, rect.y, rect.width, rect.height);
      }

      push(next);
      return;
    }

    const next = document.createElement('canvas');
    next.width = rect.width;
    next.height = rect.height;
    next
      .getContext('2d')
      ?.drawImage(working, rect.x, rect.y, rect.width, rect.height, 0, 0, rect.width, rect.height);
    push(next);
  };

  const undo = (): void => {
    const previous = history.at(-1);
    if (previous === undefined) {
      return;
    }

    setHistory((now) => now.slice(0, -1));
    setWorking(previous);
    setRect(NONE);
  };

  const done = (): void => {
    if (working === undefined) {
      return;
    }

    setSaving(true);
    codec.encode(working, picture.mediaType).then(onDone, (cause: unknown) => {
      setError(cause instanceof Error ? cause.message : 'The image could not be saved again.');
      setSaving(false);
    });
  };

  const field = (label: string, key: keyof Rect, limit: number) => (
    <Field label={label} layout="stacked">
      <NumberInput
        value={String(rect[key])}
        min={0}
        max={limit}
        unit="px"
        onValueChange={(text) => {
          const value = Number(text);
          if (Number.isFinite(value)) {
            setRect((now) => within({ ...now, [key]: value }, size));
          }
        }}
      />
    </Field>
  );

  return (
    <Sheet
      title="Edit image"
      meta="Cover anything private, or crop. Covered pixels are removed, not hidden."
      size="wide"
      onClose={onClose}
      footer={
        <FormActions
          primary={{
            label: 'Done',
            onSelect: done,
            ...(working === undefined || saving
              ? { disabledReason: saving ? 'Saving.' : 'The image is opening.' }
              : {}),
          }}
          cancel={{ label: 'Cancel', onSelect: onClose }}
        />
      }
    >
      <div className={styles.editor} data-report-part="editor">
        {error === undefined ? null : (
          <Notice tone="error" live="alert">
            {error}
          </Notice>
        )}
        <SegmentedControl
          label="Tool"
          options={[
            { value: 'cover', label: 'Cover' },
            { value: 'crop', label: 'Crop' },
          ]}
          value={mode}
          onValueChange={(next) => {
            setMode(next === 'crop' ? 'crop' : 'cover');
          }}
        />
        <div className={styles.stage} data-ov-area="window">
          <canvas
            ref={view}
            className={styles.canvas}
            role="img"
            aria-label={`Picture, ${size.width} by ${size.height} pixels. Drag to choose an area, or type its numbers.`}
            onPointerDown={(event) => {
              drag(event, 'down');
            }}
            onPointerMove={(event) => {
              drag(event, 'move');
            }}
            onPointerUp={(event) => {
              drag(event, 'up');
            }}
          />
        </div>
        <div className={styles.numbers}>
          {field('Left', 'x', size.width)}
          {field('Top', 'y', size.height)}
          {field('Width', 'width', size.width)}
          {field('Height', 'height', size.height)}
        </div>
        <div className={styles.actions}>
          <Button
            variant="secondary"
            disabledReason={empty(rect) ? 'Choose an area first.' : undefined}
            onClick={apply}
          >
            {mode === 'crop' ? 'Crop to area' : 'Cover area'}
          </Button>
          <Button
            variant="ghost"
            disabledReason={history.length === 0 ? 'Nothing to undo.' : undefined}
            onClick={undo}
          >
            Undo
          </Button>
          <Text variant="caption" tone="muted">{`${size.width} × ${size.height} px`}</Text>
        </div>
      </div>
    </Sheet>
  );
}
