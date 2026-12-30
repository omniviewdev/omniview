import type { ReactNode } from 'react';
import type { IdentityRef } from '../../shared/identityRef';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Divider } from '../Divider';
import { Field, type FieldMessage } from '../Field';
import type { Matcher } from '../Highlight';
import { IconButton } from '../IconButton';
import { tip } from '../TooltipHost';
import styles from './SettingsRow.module.css';

/**
 * `aligned` puts the label in a column of its own (`--ov-settings-label-col`) beside a control of at most `--ov-settings-control-max`, with the help and the message under the
 * control: text, select, number, path and switches (a switch stands in the control column, at the same start as every other control). `stacked` puts the label above a control as
 * wide as the row: a list, a multiple choice, a wide editor.
 */
export type SettingsRowLayout = 'aligned' | 'stacked';

export type SettingsRowProps = {
  /** The visible name of the setting, a real `<label for>` of its control. A noun phrase in sentence case, without a colon. */
  readonly label: string;
  /** The connection the row is about, which its label names: its tile stands before the label. */
  readonly identity?: IdentityRef | undefined;
  /** The control: TextInput, NumberInput, Toggle, Select or SecretInput. It takes its id, its description, its invalid state and its lock from the row. */
  readonly children: ReactNode;
  /** A muted sentence that says what the setting is for, under the control. */
  readonly help?: string | undefined;
  /** What the setting is for, kept off the page behind an info glyph after the label (see `Field`). Use it where the row carries no sentence. */
  readonly info?: string | undefined;
  /** The value is a fact that cannot be changed: selectable, not dimmed. */
  readonly readOnly?: boolean | undefined;
  /** Hold the 16 px message lane under the control in every state. Without it the lane takes room only while it has a message. */
  readonly lane?: boolean | undefined;
  /** Default `aligned`. */
  readonly layout?: SettingsRowLayout | undefined;
  /** How many steps of the indentation scale the row starts in: a setting that depends on another. Default 0. */
  readonly depth?: 0 | 1 | 2 | undefined;
  /** The value differs from its default: a bar at the start of the row. */
  readonly modified?: boolean | undefined;
  /** Puts the value back to its default. Its button stands in the reserved 24 px slot at the end of the row, only while the row is modified; the slot is held either way. */
  readonly onReset?: (() => void) | undefined;
  /** The accessible name and tip of the reset button. Default `Reset <label>`. */
  readonly resetLabel?: string | undefined;
  /** The one message of the lane: the model's message of the setting. */
  readonly message?: FieldMessage | undefined;
  /** Retry, for a message that offers it. */
  readonly onRetry?: (() => void) | undefined;
  /** Why the setting cannot change. The control stays focusable and does nothing, and the lane says this unless a message outranks it. */
  readonly disabledReason?: string | undefined;
  /** A change takes effect only after a restart: the lane says so (an info that any message of the model outranks). */
  readonly restart?: 'app' | 'plugin' | undefined;
  /** A link has just opened this setting: the row's fill fades from the highlight to nothing. */
  readonly flash?: boolean | undefined;
  /** The matches of a search are marked in the label and the help. */
  readonly matcher?: Matcher | undefined;
  /** Draws a divider under the row, from its start to the edge of the pane (the container pads its content by `--ov-page-pad`). Leave it off the last row of a group. */
  readonly divider?: boolean | undefined;
} & DataAttributes;

const RESTART: Readonly<Record<'app' | 'plugin', FieldMessage>> = {
  app: { kind: 'info', text: 'Restart the app to apply.' },
  plugin: { kind: 'info', text: 'Restart the plugin to apply.' },
};

/**
 * One row of a settings page: the label, the control, the help, a message, the marker that the value is not the default and the way to reset it. It composes `Field`
 * (which ties label, control, help and lane together) and `Divider`; it holds no value and decides nothing: the model says the message and whether the row is modified, the
 * control says the value. The reset slot is held in every state and adds no height; the help and the message take room only while there is something to say (a divergence from the mock's reserved lane, S126). Props are closed: no `className`,
 * no `style`; `data-*` passes through to the root.
 * @category Inputs
 * @icon sliders-horizontal
 */
export function SettingsRow({
  label,
  identity,
  children,
  help,
  info,
  readOnly,
  lane,
  layout = 'aligned',
  depth = 0,
  modified,
  onReset,
  resetLabel,
  message,
  onRetry,
  disabledReason,
  restart,
  flash,
  matcher,
  divider,
  ...rest
}: SettingsRowProps) {
  const reset =
    modified === true && onReset !== undefined ? (
      <IconButton
        icon="undo"
        label={resetLabel ?? `Reset ${label}`}
        variant="ghost"
        size="row"
        onClick={onReset}
        {...dataAttributes(tip(resetLabel ?? `Reset ${label}`))}
      />
    ) : null;
  const shown = message ?? (restart === undefined ? undefined : RESTART[restart]);

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="settings-row"
      data-ov-layout={layout}
      data-ov-depth={depth === 0 ? undefined : depth}
      data-ov-modified={modified === true ? 'true' : undefined}
      data-ov-flash={flash === true ? 'true' : undefined}
    >
      <div className={styles.body}>
        <Field
          label={label}
          identity={identity}
          help={help}
          info={info}
          readOnly={readOnly}
          lane={lane}
          message={shown}
          onRetry={onRetry}
          disabledReason={disabledReason}
          matcher={matcher}
          layout={layout}
        >
          {children}
        </Field>
        <div className={styles.slot} data-ov-part="reset-slot">
          {reset}
        </div>
      </div>
      {divider === true ? <Divider bleed="end" inset={depth} /> : null}
    </div>
  );
}
