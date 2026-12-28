import { createContext, use } from 'react';
import type { MarkdownDocument, Place } from '../engine/document';
import type { MarkdownProps } from '../Markdown';
import type { Addresses } from './addresses';

/** What every block of one document is drawn with. */
export type Settings = Pick<MarkdownProps, 'renderers' | 'fences'> & {
  readonly document: MarkdownDocument;
  readonly addresses: Addresses;
  /** In front of every id, so that two documents on a page never share one. */
  readonly prefix: string;
  /** Undefined when the caller does not open links itself. */
  readonly openLink: ((url: string) => void) | undefined;
  /** Scrolls to a place in the document and moves the focus there. */
  readonly follow: (place: Place) => void;
  /** Which `<details>` a person opened or closed: they stay so when they leave the view and come back. */
  readonly opened: Map<string, boolean>;
};

export const SettingsContext = createContext<Settings | undefined>(undefined);

export function useSettings(): Settings {
  const settings = use(SettingsContext);
  if (settings === undefined) {
    throw new Error('A block is drawn outside its document');
  }

  return settings;
}
