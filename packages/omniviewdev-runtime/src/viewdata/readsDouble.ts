import { createContext } from 'react';
import type * as Entry from '../ui/v2';
import type { BindingProjection, LentBinding, HandleBinding } from './binding';
import type { BindingResult } from './useBinding';

/** One read of the hooks of a contributed view, as a test double answers it: the page's object, the object of a row, or the objects of a type. */
export type DoubledRead = LentBinding | HandleBinding | undefined;

/** Answers the hooks of a contributed view in a test (`createViewDouble` of `ui/testing`), in place of the host. It is a hook: it is called at every draw of the hook it answers. No host provides one. */
export type ReadsDouble = (
  read: DoubledRead,
  projection: BindingProjection | undefined,
) => BindingResult<unknown>;

export const ReadsDoubleContext = createContext<ReadsDouble | undefined>(undefined);

/** What a test double lends the view it draws of its own plugin's views (`createViewDouble`): the stand-ins of `useViewParams` and `useOpenPage`. No host provides one: a host replaces the two names. */
export type OwnViewDouble = {
  /** A hook, as `ReadsDouble` is. */
  readonly useViewParams: typeof Entry.useViewParams;
  readonly openPage: ReturnType<typeof Entry.useOpenPage>;
};

export const OwnViewDoubleContext = createContext<OwnViewDouble | undefined>(undefined);
