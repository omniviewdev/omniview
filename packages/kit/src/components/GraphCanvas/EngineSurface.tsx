import { useImperativeHandle, useLayoutEffect, useRef, type Ref, type RefObject } from 'react';
import type {
  GraphEngine,
  GraphEngineFrame,
  GraphEngineHost,
  GraphEngineInstance,
  GraphEngineReport,
  GraphPalette,
} from './engine';
import styles from './GraphCanvas.module.css';
import { readPalette } from './palette';
import type { GraphViewport } from './types';

/** What an engine that handles the pointer itself may ask the canvas for. */
export type EngineHandlers = {
  readonly select: (id: string | undefined) => void;
  readonly selectEdge: (id: string | undefined) => void;
  readonly activate: (id: string) => void;
  readonly expand: (id: string) => void;
  readonly hover: (id: string | undefined) => void;
  readonly viewport: (viewport: GraphViewport) => void;
};

type EngineSurfaceProps = {
  readonly engine: GraphEngine;
  readonly frame: Omit<GraphEngineFrame, 'palette'>;
  readonly handlers: EngineHandlers;
  /** A part-owned gesture paints on the same instance and palette without a React frame per input. */
  readonly preview: RefObject<GraphViewport | undefined>;
  readonly ref: Ref<() => void>;
  /** The engine could not start or cannot go on. The canvas stops mounting it and draws the graph itself. */
  readonly onFail: (reason: string) => void;
};

const THEME = 'data-ov-theme';
const REVISION = 'data-ov-theme-revision';

const reasonOf = (error: unknown): string =>
  error instanceof Error ? error.message : typeof error === 'string' ? error : 'unknown failure';

/** What starting an engine gave: the running engine, or why it could not start. */
type Started = { readonly instance: GraphEngineInstance } | { readonly failure: string };

// The three calls into an engine that may throw are here, outside the component: the React Compiler does not compile a component that has a conditional inside a `try`.
function start(engine: GraphEngine, host: GraphEngineHost): Started {
  try {
    return { instance: engine.mount(host) };
  } catch (error) {
    return { failure: reasonOf(error) };
  }
}

/** Lets an engine go. A failure to let go of its context has nobody left to be told. */
function release(instance: GraphEngineInstance | undefined): void {
  try {
    instance?.destroy();
  } catch {
    // The engine is going away.
  }
}

/** Add the palette and current pose. Pass the scene and paths through by identity so engines can reuse unchanged geometry. */
function draw(
  instance: GraphEngineInstance,
  frame: EngineSurfaceProps['frame'],
  palette: GraphPalette,
  viewport: GraphViewport,
): string | undefined {
  try {
    instance.render({ ...frame, viewport, palette });
    return undefined;
  } catch (error) {
    return reasonOf(error);
  }
}

/**
 * The box a drawing engine draws into: it mounts the engine when it appears, gives it every frame with the theme's colours resolved, and tears it down (and empties the box) when it goes. An engine that throws on mount or
 * on a frame, or says `fail`, is reported once to `onFail`, and the canvas draws the baseline from the same state.
 */
export function EngineSurface({
  engine,
  frame,
  handlers,
  onFail,
  preview,
  ref,
}: EngineSurfaceProps) {
  const box = useRef<HTMLDivElement>(null);
  const paint = useRef<(() => void) | undefined>(undefined);
  const latest = useRef({ frame, handlers, onFail });
  useImperativeHandle(
    ref,
    () => () => {
      paint.current?.();
    },
    [],
  );
  useLayoutEffect(() => {
    latest.current = { frame, handlers, onFail };
  });
  useLayoutEffect(() => {
    const element = box.current;
    if (element === null) {
      return undefined;
    }

    const report: GraphEngineReport = {
      select: (id) => {
        latest.current.handlers.select(id);
      },
      selectEdge: (id) => {
        latest.current.handlers.selectEdge(id);
      },
      activate: (id) => {
        latest.current.handlers.activate(id);
      },
      expand: (id) => {
        latest.current.handlers.expand(id);
      },
      hover: (id) => {
        latest.current.handlers.hover(id);
      },
      viewport: (viewport) => {
        latest.current.handlers.viewport(viewport);
      },
      fail: (reason) => {
        latest.current.onFail(reason);
      },
    };
    const started = start(engine, { element, report });
    if ('failure' in started) {
      latest.current.onFail(started.failure);
      return undefined;
    }

    const { instance } = started;
    const root = element.ownerDocument.documentElement;
    let previousFrame: EngineSurfaceProps['frame'] | undefined;
    let previousViewport: GraphViewport | undefined;
    let previousTheme: string | null;
    let previousRevision: string | null;
    let palette: GraphPalette | undefined;
    const repaint = () => {
      const { frame, onFail } = latest.current;
      const viewport = preview.current ?? frame.viewport;
      const theme = root.getAttribute(THEME);
      const revision = root.getAttribute(REVISION);
      // A frame can arrive before the observer reports a theme change in the same commit.
      if (
        palette === undefined ||
        previousFrame?.time !== frame.time ||
        previousTheme !== theme ||
        previousRevision !== revision
      ) {
        palette = readPalette(element, frame.time);
        previousTheme = theme;
        previousRevision = revision;
      } else if (previousFrame === frame && previousViewport === viewport) {
        return;
      }

      previousFrame = frame;
      previousViewport = viewport;
      const failure = draw(instance, frame, palette, viewport);
      if (failure !== undefined) {
        onFail(failure);
      }
    };

    paint.current = repaint;
    const observer = new MutationObserver(repaint);
    observer.observe(root, { attributeFilter: [THEME, REVISION] });

    return () => {
      observer.disconnect();
      paint.current = undefined;
      release(instance);
      element.replaceChildren();
    };
  }, [engine, preview]);
  useLayoutEffect(() => {
    paint.current?.();
  }, [engine, frame]);
  return <div ref={box} className={styles.engine} data-ov-engine={engine.name} />;
}
