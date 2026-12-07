import { useLayoutEffect, useRef, useState } from 'react';
import type { GraphEngine, GraphEngineFrame, GraphEngineHost, GraphEngineInstance, GraphEngineReport, GraphPalette } from './engine';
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
  /** The engine could not start or cannot go on. The canvas stops mounting it and draws the graph itself. */
  readonly onFail: (reason: string) => void;
};

const reasonOf = (error: unknown): string => (error instanceof Error ? error.message : typeof error === 'string' ? error : 'unknown failure');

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

/** Draws a frame: nothing when it was drawn, else why it could not be. */
function draw(instance: GraphEngineInstance, frame: GraphEngineFrame): string | undefined {
  try {
    instance.render(frame);
    return undefined;
  } catch (error) {
    return reasonOf(error);
  }
}

/**
 * The box a drawing engine draws into: it mounts the engine when it appears, gives it every frame with the theme's colours resolved, and tears it down (and empties the box) when it goes. An engine that throws on mount or
 * on a frame, or says `fail`, is reported once to `onFail`, and the canvas draws the baseline from the same state.
 */
export function EngineSurface({ engine, frame, handlers, onFail }: EngineSurfaceProps) {
  const box = useRef<HTMLDivElement>(null);
  const running = useRef<GraphEngineInstance | undefined>(undefined);
  const latest = useRef({ handlers, onFail });
  const [palette, setPalette] = useState<GraphPalette | undefined>(undefined);
  useLayoutEffect(() => {
    latest.current = { handlers, onFail };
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

    running.current = started.instance;

    return () => {
      const instance = running.current;
      running.current = undefined;
      release(instance);
      element.replaceChildren();
    };
  }, [engine]);
  const { time } = frame;
  useLayoutEffect(() => {
    const element = box.current;
    if (element === null) {
      return undefined;
    }

    const read = () => {
      setPalette(readPalette(element, time));
    };

    read();
    if (typeof MutationObserver === 'undefined') {
      return undefined;
    }

    // A theme or a density change is an attribute of the document's root: the colours are read again.
    const observer = new MutationObserver(read);
    observer.observe(document.documentElement, { attributes: true });
    return () => {
      observer.disconnect();
    };
  }, [time]);
  useLayoutEffect(() => {
    const instance = running.current;
    if (instance === undefined || palette === undefined) {
      return;
    }

    const failure = draw(instance, { ...frame, palette });
    if (failure !== undefined) {
      latest.current.onFail(failure);
    }
  }, [frame, palette]);
  return <div ref={box} className={styles.engine} data-ov-engine={engine.name} />;
}
