import { useRef, useState, type KeyboardEvent } from 'react';
import type { TokenName } from '@omniviewdev/kit';
import type { PartExample } from '../scripts/partFile';
import type { Appearance } from './appearance';
import { Preview, type TokenValues } from './Preview';

/** How tall a frame is that follows its example: never less than a menu or a popover needs to open, never more than a page can spare. */
const FRAME_MIN = 240;
const FRAME_MAX = 720;
/** A frame that fills is this tall until the person drags it, within these limits. */
const FILL_HEIGHT = 480;
const DRAG = { min: 120, max: 1200 } as const;

const clamp = (value: number, min: number, max: number) =>
  Math.min(Math.max(Math.round(value), min), max);

function ResizeHandle({
  height,
  onChange,
  onReset,
}: {
  height: number;
  onChange: (height: number) => void;
  onReset: () => void;
}) {
  const start = useRef<{ y: number; height: number } | undefined>(undefined);
  const set = (value: number) => onChange(clamp(value, DRAG.min, DRAG.max));

  return (
    <div
      className="resize-handle"
      role="separator"
      aria-orientation="horizontal"
      aria-label="Resize the preview"
      aria-valuemin={DRAG.min}
      aria-valuemax={DRAG.max}
      aria-valuenow={height}
      tabIndex={0}
      onPointerDown={(event) => {
        // The frame would take the pointer once it is over it: the handle keeps it for the whole drag.
        event.currentTarget.setPointerCapture(event.pointerId);
        start.current = { y: event.clientY, height };
      }}
      onPointerMove={(event) => {
        if (start.current) set(start.current.height + event.clientY - start.current.y);
      }}
      onPointerUp={() => {
        start.current = undefined;
      }}
      onPointerCancel={() => {
        start.current = undefined;
      }}
      onDoubleClick={onReset}
      onKeyDown={(event: KeyboardEvent) => {
        const step = event.shiftKey ? 96 : 24;
        if (event.key === 'ArrowDown') set(height + step);
        else if (event.key === 'ArrowUp') set(height - step);
        else if (event.key === 'Home') onReset();
        else return;
        event.preventDefault();
      }}
    />
  );
}

type Props = {
  part: string;
  example: PartExample;
  /** Whether the frame is there. A frame is built when it is near the viewport and dropped when it is far from it; the page keeps its place. */
  built: boolean;
  appearance: Appearance;
  overrides: TokenValues;
  tokenNames?: readonly TokenName[] | undefined;
  onReadTokens?: ((values: TokenValues) => void) | undefined;
  /** A frame is never taller than this: a peek at the example, with no handle to drag. */
  maxHeight?: number;
  /** A fixed viewport, even if the reader has to pan to see it all. */
  width?: number | undefined;
};

/**
 * One example, running in a frame of its own. Dragging overrides the measured height, `@height`, or the default for a fill layout.
 * Keep the height here so an offscreen frame leaves a placeholder of the same size.
 */
export function LivePreview({
  part,
  example,
  built,
  appearance,
  overrides,
  tokenNames,
  onReadTokens,
  maxHeight,
  width,
}: Props) {
  const [content, setContent] = useState<number>();
  const [dragged, setDragged] = useState<number>();
  const fixed = example.height ?? (example.layout === 'fill' ? FILL_HEIGHT : undefined);
  const natural = dragged ?? fixed ?? clamp(content ?? FRAME_MIN, FRAME_MIN, FRAME_MAX);
  const height = maxHeight === undefined ? natural : Math.min(natural, maxHeight);

  return (
    <div className="live-preview" data-layout={example.layout}>
      <div className="preview-scroll">
        <div className="preview-viewport" style={{ width }}>
          {built ? (
            <Preview
              part={part}
              name={example.name}
              layout={example.layout}
              appearance={appearance}
              overrides={overrides}
              tokenNames={tokenNames}
              onReadTokens={onReadTokens}
              height={height}
              onContentHeight={setContent}
            />
          ) : (
            <div className="preview-placeholder" style={{ height }} aria-hidden="true" />
          )}
        </div>
      </div>
      {maxHeight === undefined && (
        <ResizeHandle height={height} onChange={setDragged} onReset={() => setDragged(undefined)} />
      )}
    </div>
  );
}
