import {
  createMatcher,
  SearchField,
  SearchShortcutProvider,
  type MatchMode,
} from '@omniviewdev/kit';
import { useRef, useState } from 'react';

// A field written the way a consumer writes it: the caller owns the draft. A page that searches a long list waits 500 ms after the last
// change before it filters; the field reports every change at once and leaves that delay to the page.
function Draft({
  initial = '',
  count,
  invalid,
  size,
}: {
  readonly initial?: string;
  readonly count?: string;
  readonly invalid?: boolean;
  readonly size?: 'standard' | 'row';
}) {
  const [draft, setDraft] = useState(initial);
  return (
    <SearchField
      label="Search items"
      value={draft}
      onValueChange={setDraft}
      count={count}
      invalid={invalid}
      size={size}
    />
  );
}

/** An empty field: the glyph and the hint. It is one tab stop. */
export const Default = () => <Draft />;

/** With text: the clear button appears at the end of the field, for the pointer. Escape clears it from the keyboard. */
export const WithText = () => <Draft initial="orders" />;

/** A search in content has a result to show ("3 of 12"): the count lane takes a fixed width inside the field, so the text it holds can change or go and nothing moves. */
export const WithCount = () => <Draft initial="orders" count="3 of 12" />;

/** The row size, for a dense lane such as the heading of a section: the row target high, 200 px to start with and never under 140, with the same glyph, clear button and count lane. */
export const Row = () => <Draft initial="orders" count="3 of 12" size="row" />;

/** The text cannot be searched for: the field and its lane take the error colour, and the field says so to assistive technology. */
export const Invalid = () => <Draft initial="(orders" count="Invalid pattern" invalid />;

/** The collection has nothing to search yet (it is loading): the field keeps its place and stays editable, with its edge drawn as unavailable and the field marked busy. What is typed is a draft the page applies when the rows arrive. */
export const Pending = () => {
  const [draft, setDraft] = useState('orders');
  return <SearchField label="Search items" value={draft} onValueChange={setDraft} pending />;
};

/** A surface whose search field a key reaches: in a `SearchShortcutProvider` the field shows the key at its end while it is empty and not focused. The provider binds nothing; the caller handles the key. */
export const Shortcut = () => {
  const surface = useRef<HTMLDivElement>(null);
  return (
    <div ref={surface}>
      <SearchShortcutProvider keys="/" root={surface}>
        <Draft />
      </SearchShortcutProvider>
    </div>
  );
};

/** A chord with a modifier draws a keycap per key off a Mac and on it, and the field's text stops before them, however wide they are. */
export const ShortcutChord = () => {
  const surface = useRef<HTMLDivElement>(null);
  return (
    <div ref={surface}>
      <SearchShortcutProvider keys="Mod+K" root={surface}>
        <Draft count="" />
      </SearchShortcutProvider>
    </div>
  );
};

const NAMES = ['Open Keyboard Shortcuts', 'Key Map', 'Keyboard', 'Appearance', 'Telemetry', 'key'];
const NO_MODES: MatchMode = { caseSensitive: false, wholeWord: false, regex: false };

// A field with modes written the way a consumer writes it: the caller owns the text and the modes, compiles them once, and says what it found in the count lane.
function Modal({
  initial,
  initialModes,
}: {
  readonly initial: string;
  readonly initialModes: MatchMode;
}) {
  const [draft, setDraft] = useState(initial);
  const [modes, setModes] = useState(initialModes);
  const matcher = createMatcher(draft, modes);
  const count =
    'error' in matcher
      ? 'Invalid pattern'
      : draft === ''
        ? undefined
        : `${NAMES.filter((name) => matcher.test(name)).length} of ${NAMES.length}`;
  return (
    <SearchField
      label="Search settings"
      value={draft}
      onValueChange={setDraft}
      modes={modes}
      onModesChange={setModes}
      count={count}
    />
  );
}

/** Match modes: three toggles inside the end of the field: Aa (match case), ab (whole words) and .* (regex). The field narrows its search by them, and its count lane says how many of the names match. A toggle takes the accent while its mode is on. */
export const MatchModes = () => (
  <Modal initial="key" initialModes={{ ...NO_MODES, wholeWord: true }} />
);

/** Regex on and a pattern that does not compile: the field works this out itself, takes the error colour, and the caller's count lane says so. */
export const InvalidRegex = () => (
  <Modal initial="(key" initialModes={{ ...NO_MODES, regex: true }} />
);
