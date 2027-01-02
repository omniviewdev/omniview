import type { DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import type { ReactNode } from 'react';

export type Panel = {
  readonly label: string;
  readonly content: ReactNode;
  readonly close: (() => void) | undefined;
};

/** An own data member, never a getter: a plugin's object that cannot give the member gives none, and the page is drawn all the same. */
export const ownData = (
  from: Readonly<Record<string, unknown>> | DetailView,
  name: string,
): unknown => {
  const found = Object.getOwnPropertyDescriptor(from, name);
  return found !== undefined && 'value' in found ? (found.value as unknown) : undefined;
};

/** The panel the plugin gave, read as data: one that has no words for a name, or nothing in it, is no panel. */
export function readPanel(given: unknown): Panel | undefined {
  if (typeof given !== 'object' || given === null) {
    return undefined;
  }

  const label = ownData(given as Readonly<Record<string, unknown>>, 'label');
  const content = ownData(given as Readonly<Record<string, unknown>>, 'content') as ReactNode;
  const close = ownData(given as Readonly<Record<string, unknown>>, 'onClose');
  return typeof label === 'string' &&
    label.trim() !== '' &&
    content !== undefined &&
    content !== null &&
    typeof content !== 'boolean'
    ? {
        label: label.trim().slice(0, 200),
        content,
        close: typeof close === 'function' ? (close as () => void) : undefined,
      }
    : undefined;
}
