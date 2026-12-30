import {
  Avatar,
  Icon,
  ResourceGlyph,
  isIconName,
  type IconName,
  type KindTileTone,
} from '@omniviewdev/kit';
import { useWatchedVisual } from '@omniviewdev/runtime/ui/v2';
import { useMemo } from 'react';
import type { VisualSubject } from './core/tabs';

// The glyph of what a tab, a card or a row is ABOUT (the visual engine's surfaces): a resource known by its keys, never by a record. The shell draws it through the kit's `ResourceGlyph`, which reads the window's store (the store is fed by
// the backend, so the shell evaluates no rule), and asks the host to keep the resource's own key up to date while a tab or a row that is not in an open view shows it (`useWatchedVisual`: a resource in a view is fed by the view). The glyph
// the surface has of its own (a tool's, a state's, a kind's) is what draws until the store has a visual, and for a subject with no key; the shell never reads a key, it hands it over.

/** What draws when a subject names no glyph of its own, or one the kit does not have: a name that is data from outside never throws in a strip. */
const FALLBACK_GLYPH: IconName = 'box';

const glyphOf = (name: string | undefined, instead: IconName): IconName =>
  name !== undefined && isIconName(name) ? name : instead;

/**
 * The key a surface asks the host to keep up to date: a resource's own (`res:`). The visuals of types, connections and folders reach every window without being asked for, so a row that shows one asks for nothing (a Watch for each
 * of them would cost a call, and a place in the window's budget of watched keys, for what the window has already). Reading that of a thing that is no resource yet (`like:`) watches it.
 */
const watchable = (key: string | undefined): string | undefined =>
  key?.startsWith('res:') === true ? key : undefined;

type SubjectGlyphProps = {
  /** What the surface draws when the subject has nothing of its own: the page's glyph, the kind's. */
  readonly icon: IconName;
  readonly subject: VisualSubject | undefined;
  readonly tone?: KindTileTone | undefined;
  readonly size?: 16 | 20 | 24 | undefined;
};

/** The resource itself: its own visual, else its type's, else its glyph. A page's tab and a row of the palette draw it, in the place their own glyph had. */
export function SubjectGlyph({ icon, subject, tone, size = 16 }: SubjectGlyphProps) {
  useWatchedVisual(watchable(subject?.visual));
  if (subject?.identity !== undefined) {
    return <Avatar identity={subject.identity} size={size} />;
  }

  return (
    <ResourceGlyph
      visual={subject?.visual}
      type={subject?.type}
      fallback={glyphOf(subject?.fallback, icon)}
      marked={subject?.marked}
      tone={tone}
      size={size}
    />
  );
}

type SessionGlyphProps = {
  /** The glyph of the tool, or of the state the session is in while it is not steady: it is the glyph, and the resource is its badge. */
  readonly icon: IconName;
  readonly subject: VisualSubject | undefined;
};

/** A tool's glyph, 16 px, with the resource its session is about as a badge on its corner (a terminal or a log tab, and the head of its card). A session about no resource draws the glyph alone, as it always did. */
export function SessionGlyph({ icon, subject }: SessionGlyphProps) {
  useWatchedVisual(watchable(subject?.visual));
  const visual = subject?.visual;
  const type = subject?.type;
  const fallback = subject === undefined ? undefined : glyphOf(subject.fallback, FALLBACK_GLYPH);
  const badge = useMemo(
    () => (fallback === undefined ? undefined : { visual, type, fallback }),
    [visual, type, fallback],
  );
  return badge === undefined ? (
    <Icon name={icon} />
  ) : (
    <ResourceGlyph fallback={icon} size={16} badge={badge} />
  );
}
