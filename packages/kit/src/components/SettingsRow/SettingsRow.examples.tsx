import {
  NumberInput,
  Select,
  SettingsRow,
  TextInput,
  Toggle,
  createMatcher,
  type Matcher,
  type SelectOption,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import styles from './SettingsRow.examples.module.css';

const THEMES: readonly SelectOption[] = [
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
];

// A page: the rows live in a pane that pads its content, as the dividers expect.
const Page = ({ children }: { readonly children: ReactNode }) => (
  <div className={styles.page}>{children}</div>
);

// A control written the way a consumer writes it: the caller owns the value, and so what "modified" means.
function Draft({ initial }: { readonly initial: string }) {
  const [value, setValue] = useState(initial);
  return <TextInput value={value} onValueChange={setValue} />;
}

/** The label in its column (200), the control capped (420), the help and the message under the control (only while there is one) and the reset slot after it. */
export const Aligned = () => (
  <Page>
    <SettingsRow label="Editor font" help="The font of the editor text.">
      <Draft initial="JetBrains Mono" />
    </SettingsRow>
  </Page>
);

/** A switch stands in the control column, at the same start as every other control. */
export const Inline = () => (
  <Page>
    <SettingsRow
      label="Show line numbers"
      help="Draw the line number in the gutter of every editor."
    >
      <Toggle checked onCheckedChange={() => undefined} />
    </SettingsRow>
  </Page>
);

/** The label above a control as wide as the row: for a list or a wide editor. */
export const Stacked = () => (
  <Page>
    <SettingsRow label="Ignored paths" help="One glob for each line." layout="stacked">
      <Draft initial="node_modules/**" />
    </SettingsRow>
  </Page>
);

/** A value that differs from its default: the start bar and, in the slot that is held either way, the button that puts it back. */
export const Modified = () => {
  const [size, setSize] = useState('16');
  return (
    <Page>
      <SettingsRow
        label="Font size"
        help="In pixels."
        modified={size !== '13'}
        onReset={() => {
          setSize('13');
        }}
      >
        <NumberInput value={size} onValueChange={setSize} />
      </SettingsRow>
    </Page>
  );
};

/** A modified switch: the same start bar and reset slot. */
export const ModifiedInline = () => {
  const [on, setOn] = useState(false);
  return (
    <Page>
      <SettingsRow
        label="Send usage data"
        help="Share anonymous usage statistics."

        modified={on}
        onReset={() => {
          setOn(false);
        }}
      >
        <Toggle checked={on} onCheckedChange={setOn} />
      </SettingsRow>
    </Page>
  );
};

/** The one message of the lane, under the control; the row grows by it only while it is there. */
export const Message = () => (
  <Page>
    <SettingsRow
      label="Name"
      help="Used in the title of the window."
      message={{ kind: 'error', text: 'Name has a space. Use letters and digits.' }}
    >
      <Draft initial="my name" />
    </SettingsRow>
  </Page>
);

/** A change that needs a restart says so in the lane, until a message of the model outranks it. */
export const Restart = () => (
  <Page>
    <SettingsRow
      label="Hardware acceleration"
      help="Draw with the graphics processor."
      restart="app"
    >
      <Toggle checked onCheckedChange={() => undefined} />
    </SettingsRow>
    <SettingsRow label="Log level" restart="plugin">
      <Select
        value="info"
        onValueChange={() => undefined}
        options={[{ value: 'info', label: 'Info' }]}
      />
    </SettingsRow>
  </Page>
);

/** A setting that cannot change keeps its title legible and says why in the lane. */
export const Unavailable = () => (
  <Page>
    <SettingsRow
      label="Theme"
      help="The colours of the window."
      disabledReason="Managed by your organisation."
    >
      <Select value="dark" onValueChange={() => undefined} options={THEMES} />
    </SettingsRow>
  </Page>
);

/** Settings that depend on another start one and two steps of the indentation scale in, and so do their dividers and start bars. */
export const Nested = () => (
  <Page>
    <SettingsRow label="Telemetry" help="Send anonymous diagnostics." divider>
      <Toggle checked onCheckedChange={() => undefined} />
    </SettingsRow>
    <SettingsRow label="Traces" help="Include traces." depth={1} modified divider>
      <Toggle checked onCheckedChange={() => undefined} />
    </SettingsRow>
    <SettingsRow label="Sample rate" help="Share of traces sent, in percent." depth={2}>
      <Draft initial="10" />
    </SettingsRow>
  </Page>
);

/** Rows of a group, a full-bleed divider between them (not after the last) that reaches the edge of the pane. */
export const Divided = () => (
  <Page>
    <SettingsRow label="Theme" divider>
      <Select value="dark" onValueChange={() => undefined} options={THEMES} />
    </SettingsRow>
    <SettingsRow label="Editor font" divider>
      <Draft initial="JetBrains Mono" />
    </SettingsRow>
    <SettingsRow label="Show line numbers">
      <Toggle checked onCheckedChange={() => undefined} />
    </SettingsRow>
  </Page>
);

const found = createMatcher('font');

/** The matches of a search are marked in the label and the help. */
export const Searched = () => {
  const matcher: Matcher | undefined = 'error' in found ? undefined : found;
  return (
    <Page>
      <SettingsRow label="Editor font" help="The font family of the editor." matcher={matcher}>
        <Draft initial="JetBrains Mono" />
      </SettingsRow>
    </Page>
  );
};

/** A link opened this row: its fill fades from the highlight to nothing. */
export const Flash = () => (
  <Page>
    <SettingsRow label="Editor font" flash>
      <Draft initial="JetBrains Mono" />
    </SettingsRow>
  </Page>
);
