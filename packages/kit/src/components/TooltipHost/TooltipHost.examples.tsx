import { Button, IconButton, RovingGroup, Stack, Text } from '@omniviewdev/kit';

// The host itself is mounted once by the application (ui-next/main.tsx), never by an example: a second one in a window throws.
// A tip is the data attribute `tip('text')` returns (`data-ov-tip`), which a part passes through like any `data-*`; examples write it out.

/** An icon-only command: its tip is its name, which it also has as its accessible name, so the tip is no second description. */
export const IconCommand = () => (
  <IconButton icon="refresh" label="Refresh list" data-ov-tip="Refresh list" />
);

/** A command that is unavailable: the reason is printed beside it (design 14 P2), and the tip only repeats it. */
export const Reason = () => (
  <Stack direction="row" gap={8} align="center">
    <Button disabledReason="Refreshing" data-ov-tip="Refreshing">
      Refresh
    </Button>
    <Text variant="caption" tone="muted">
      Refreshing
    </Text>
  </Stack>
);

/** A relative time whose absolute form is the tip (design 13 D5, 14 DT1); the same time is in the inspector. */
export const AbsoluteTime = () => <Text data-ov-tip="2026-11-05 10:42 UTC · 4 days ago">4d</Text>;

/** A tip with lines of its own: plain text, newlines kept. */
export const Lines = () => (
  <Text data-ov-tip={'Created 4 days ago\n2026-11-05 10:42 UTC'}>Created</Text>
);

/** A tip that says a key under its words: the host writes the shortcut line as keycaps, one per key, joined as the platform writes them. */
export const WithShortcut = () => (
  <Button data-ov-tip={'Run\nCtrl+Enter'} data-ov-tip-shortcut="Ctrl+Enter">
    Run
  </Button>
);

/** A trigger that opens at once, for a control that is only its name (a rail tool). */
export const Immediate = () => (
  <IconButton
    icon="box"
    label="Resources"
    variant="ghost"
    data-ov-tip="Resources"
    data-ov-tip-delay="0"
  />
);

/** A vertical toolbar: its tips sit beside it, off the path the pointer takes down the column. A `role="toolbar"` that says `aria-orientation="vertical"` asks for that side by itself; a column that cannot say it names it (`data-ov-tip-side`, inherited from the group). */
export const ColumnToolbar = () => (
  <RovingGroup label="Log tools" kind="column" role="toolbar" gap={4} align="center">
    <IconButton icon="arrow-down-to-line" label="Follow" variant="ghost" data-ov-tip="Follow" />
    <IconButton icon="wrap-text" label="Wrap lines" variant="ghost" data-ov-tip="Wrap lines" />
    <IconButton
      icon="globe"
      label="Show timestamps in UTC"
      variant="ghost"
      data-ov-tip="Show timestamps in UTC"
    />
  </RovingGroup>
);
