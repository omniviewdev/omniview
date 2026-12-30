import { KeyHint, Text } from '@omniviewdev/kit';

/** The part writes the SDK chord for the platform it runs on: `⌘K` on a Mac, `Ctrl+K` elsewhere. */
export const Chord = () => (
  <Text tone="muted">
    <KeyHint keys="Mod+K" />
  </Text>
);

/** Text that is already written for a platform keeps its glyphs; the keys still stand on the line's baseline. */
export const Written = () => (
  <Text variant="caption" tone="muted">
    <KeyHint keys="⌘⇧T" platform="mac" />
  </Text>
);

/** The action sits beside the keys; the spoken words ride along hidden, so a screen reader says Command Enter. */
export const Action = () => (
  <Text variant="caption" tone="muted">
    <KeyHint keys="Mod+Enter" label="Background tab" platform="mac" />
  </Text>
);

/** A chord of words, joined by pluses, off a Mac. */
export const Words = () => (
  <Text variant="caption" tone="muted">
    <KeyHint keys="Mod+Shift+P" platform="other" />
  </Text>
);

/** A key the tables do not draw a glyph for is itself: one key, one cap. */
export const OneKey = () => (
  <Text variant="caption" tone="muted">
    <KeyHint keys="Escape" />
  </Text>
);

/** The pair follows the locale while the chord keeps its left-to-right order. */
export const RightToLeft = () => (
  <div dir="rtl" lang="ar">
    <Text variant="caption" tone="muted">
      <KeyHint keys="Mod+," label="فتح الإعدادات" platform="other" />
    </Text>
  </div>
);

/** A row's trailing slot: outlined caps, 20 px high, centred on the row. */
export const Caps = () => <KeyHint keys="Mod+Shift+T" variant="caps" platform="mac" />;

/** An action with several shortcuts: each chord is its own group of caps, 8 px apart. */
export const SeveralChords = () => <KeyHint keys={['Mod+K', 'Mod+Shift+P']} variant="caps" />;
