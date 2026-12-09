import { Badge, Stack } from '@omniviewdev/kit';

/** A glyph with a name and no text: the name is what a screen reader says and the whole of the tip (a tip is a name). Hover it, or Tab to it, to read it. A sentence goes in `description`: assistive technology reads it after the name, and it is never drawn or shown in the tip. */
export const Glyph = () => <Badge icon="lock" label="Value not kept" description="The value of this label is not kept." />;

/** A sentence for the tip as a second line, as other surfaces still carry one: `detail` is the tip's second line and the description. */
export const Detailed = () => <Badge icon="shield" label="Sensitive" detail="Only identity and relationships are recorded." />;

/** A number that was cut: a plus follows it, and the name says `or more`. A tone draws the chip's edge and fill. */
export const AtLeast = () => <Badge count={250} atLeast tone="warning" label="Row limit" description="More exist than are shown." />;

/** A time that is known only as a range, as the lists draw one: a tilde, with the range in the name and the tip. With a count, how many things have one. */
export const Range = () => (
  <Stack direction="row" gap={8} align="center">
    <Badge range label="Between Dec 6, 22:40 and Dec 7, 08:50" description="Found after a gap." />
    <Badge range count={3} label="Times are ranges" description="Found after a gap." />
  </Stack>
);

/** A glyph and a number: a key and its value, with no word of their own. */
export const GlyphAndCount = () => <Badge icon="eye-off" count={3} label="Not observed" />;

/** Live: the glyph pulses. Under reduced motion it holds still, and the name still says it. */
export const Live = () => <Badge icon="dot" pulse tone="success" label="Live" description="Following now." />;

/** Work under way: the glyph turns. */
export const Working = () => <Badge icon="loader-circle" spin tone="info" label="Starting" description="Recording has begun." />;

/** The tones of a state, each with the glyph that says it: a tone is never the only cue. */
export const Tones = () => (
  <Stack direction="row" gap={8} align="center">
    <Badge icon="circle-check" tone="success" label="Complete" />
    <Badge icon="triangle-alert" tone="warning" label="Needs a look" />
    <Badge icon="status-error" tone="error" label="Failed" />
    <Badge icon="info" tone="info" label="Information" />
    <Badge icon="circle-half" tone="muted" label="Partial" />
    <Badge icon="shield" tone="neutral" label="Sensitive" />
  </Stack>
);

/** Without a tone: the bare glyph in the muted colour, as it sits in a row of text. A badge inside a row whose own name says the same is not a Tab stop. */
export const InRow = () => (
  <Stack direction="row" gap={8} align="center">
    <span>checkout-config</span>
    <Badge icon="lock" label="Recorded by name only" focusable={false} />
    <Badge icon="shield" label="Sensitive" focusable={false} />
  </Stack>
);
