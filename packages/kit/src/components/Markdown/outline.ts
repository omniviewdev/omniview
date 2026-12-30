import { useState, useSyncExternalStore } from 'react';
import type { MarkdownHeading } from './types';
import { addListener } from '../../shared/listen';

/** The outline of the document that a `Markdown` part draws, for a table of contents that stands elsewhere on the page. */
export type MarkdownOutline = {
  /** The headings in order. The same array while they are the same. */
  readonly headings: () => readonly MarkdownHeading[];
  /** The id of the heading whose text is in view, or undefined above the first one. */
  readonly current: () => string | undefined;
  /** Calls back when either has changed. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Scrolls the document to a heading. */
  readonly scrollTo: (id: string) => void;
};

export type OutlineSource = {
  readonly publish: (headings: readonly MarkdownHeading[]) => void;
  readonly follow: (id: string | undefined) => void;
  /** Gives the outline its document, until the answer is called. */
  readonly attach: (scrollTo: (id: string) => void) => () => void;
};

const sources = new WeakMap<MarkdownOutline, OutlineSource>();
const NONE: readonly MarkdownHeading[] = [];

/** The side of an outline that its document writes to. */
export const outlineSource = (outline: MarkdownOutline | undefined): OutlineSource | undefined =>
  outline === undefined ? undefined : sources.get(outline);

function createOutline(): MarkdownOutline {
  const listeners = new Set<() => void>();
  let headings = NONE;
  let current: string | undefined;
  let scroll: ((id: string) => void) | undefined;
  const tell = () => {
    for (const listener of listeners) {
      listener();
    }
  };

  const outline: MarkdownOutline = {
    headings: () => headings,
    current: () => current,
    subscribe(listener) {
      return addListener(listeners, listener);
    },
    scrollTo(id) {
      scroll?.(id);
    },
  };
  const source: OutlineSource = {
    publish(next) {
      if (next !== headings) {
        headings = next;
        tell();
      }
    },
    follow(id) {
      if (id !== current) {
        current = id;
        tell();
      }
    },
    attach(scrollTo) {
      scroll = scrollTo;
      return () => {
        if (scroll === scrollTo) {
          scroll = undefined;
          current = undefined;
          source.publish(NONE);
        }
      };
    },
  };
  sources.set(outline, source);
  return outline;
}

/** An outline to hand to one `Markdown` and to whatever shows its headings. It is the same object for the life of the component, and does not render it again. */
export function useMarkdownOutline(): MarkdownOutline {
  const [outline] = useState(createOutline);
  return outline;
}

/** The headings of an outline and the one in view. Only a component that calls this renders again when they change. */
export function useMarkdownHeadings(outline: MarkdownOutline): {
  readonly headings: readonly MarkdownHeading[];
  readonly current: string | undefined;
} {
  const headings = useSyncExternalStore(outline.subscribe, outline.headings, outline.headings);
  const current = useSyncExternalStore(outline.subscribe, outline.current, outline.current);
  return { headings, current };
}
