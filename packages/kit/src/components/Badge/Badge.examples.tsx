import {
  Badge,
  Icon,
  SEVERITIES,
  SEVERITY_PRESENTATION,
  Stack,
  Text,
  formatSeverity,
} from '@omniviewdev/kit';
import styles from './Badge.examples.module.css';

/** A glyph with a name and no text: the name is what a screen reader says and the whole of the tip (a tip is a name). Hover it, or Tab to it, to read it. A sentence goes in `description`: assistive technology reads it after the name, and it is never drawn or shown in the tip. */
export const Glyph = () => (
  <Badge icon="lock" label="Value not kept" description="The value of this label is not kept." />
);

/** A sentence for the tip as a second line, as other surfaces still carry one: `detail` is the tip's second line and the description. */
export const Detailed = () => (
  <Badge icon="shield" label="Sensitive" detail="Only identity and relationships are recorded." />
);

/** A number that was cut: a plus follows it, and the name says `or more`. A tone draws the chip's edge and fill. */
export const AtLeast = () => (
  <Badge
    count={250}
    atLeast
    tone="warning"
    label="Row limit"
    description="More exist than are shown."
  />
);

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
export const Live = () => (
  <Badge icon="dot" pulse tone="success" label="Live" description="Following now." />
);

/** Work under way: the glyph turns. */
export const Working = () => (
  <Badge
    icon="loader-circle"
    spin
    tone="info"
    label="Starting"
    description="Recording has begun."
  />
);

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

/** The token a reference names, for the page to say: `var(--ov-fg-muted)` is `--ov-fg-muted`. */
const tokenName = (reference: string): string => reference.slice(4, -1);

/** One theme's panel of the scale: the six steps, quietest to loudest, each as its glyph in its ink, its word, the colour it is drawn in, and its badge alone and with a count. */
function SeverityPanel({
  theme,
  title,
}: {
  readonly theme: 'void' | 'light';
  readonly title: string;
}) {
  return (
    <section className={styles.panel} data-ov-theme={theme} aria-label={title}>
      <Text variant="title">{title}</Text>
      <ul className={styles.rows}>
        {SEVERITIES.map((severity) => {
          const look = SEVERITY_PRESENTATION[severity];
          return (
            <li key={severity} className={styles.row}>
              <span className={styles.glyph} data-ov-severity={severity}>
                <Icon name={look.glyph} />
              </span>
              <Text>{formatSeverity(severity)}</Text>
              <span className={styles.ink}>
                <span className={styles.swatch} data-ov-severity={severity} aria-hidden="true" />
                <span className={styles.token}>{tokenName(look.ink)}</span>
              </span>
              <span className={styles.badges}>
                <Badge severity={severity} label="entries" />
                <Badge severity={severity} label="entries" count={3} />
              </span>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/**
 * The severity scale, trace to fatal, as every surface draws it: a glyph of its own, a word, an ink and a badge, in a dark theme and in a light one. The first three recede (trace the faintest, with no container; debug a cool tint)
 * and the three that ask for attention are the status glyphs and tints, with fatal the one solid fill, so that it stands over an error. A badge says the step's word first in its name and its tip: hover one, or Tab to it, to read it.
 */
export const SeverityScale = () => (
  <div className={styles.gallery}>
    <SeverityPanel theme="void" title="Dark" />
    <SeverityPanel theme="light" title="Light" />
  </div>
);
