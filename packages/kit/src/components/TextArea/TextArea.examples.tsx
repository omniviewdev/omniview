import { Field, TextArea } from '@omniviewdev/kit';
import { useState } from 'react';

// A text area written the way a consumer writes it: the caller owns the draft and the applied value, which is what the form model does. It
// commits on Ctrl/Cmd+Enter (`onCommit`) and on blur (`onBlur`, which a caller wires itself; a plain Enter is a line break); the examples have no
// model, so a commit is just the applied value taking the draft.

const CHAIN =
  '-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUExampleOnlyNotACertificate\n-----END CERTIFICATE-----\n';

/** Nothing has happened to the field: the value as the host has it, in the code face, with its size and limit under it. Typing makes a draft; Ctrl/Cmd+Enter applies it. */
export const Idle = () => {
  const [value, setValue] = useState(CHAIN);
  return (
    <Field
      label="Certificate chain"
      layout="stacked"
      message={{ kind: 'hint', text: 'PEM, one certificate after another.' }}
    >
      <TextArea value={value} mono rows={4} maxBytes={65536} onValueChange={setValue} />
    </Field>
  );
};

/** A draft that is not applied: Ctrl/Cmd+Enter or leaving the field applies it and Escape puts the applied value back, and Escape is the field's while there is a draft. */
export const Dirty = () => {
  const [applied, setApplied] = useState('First line\nSecond line');
  const [draft, setDraft] = useState('First line\nSecond line, edited');
  return (
    <Field label="Notes" layout="stacked" lane>
      <TextArea
        value={draft}
        rows={3}
        dirty={draft !== applied}
        onValueChange={setDraft}
        onCommit={setApplied}
        onBlur={() => {
          setApplied(draft);
        }}
        onRevert={() => {
          setDraft(applied);
        }}
      />
    </Field>
  );
};

/** Past the limit the field says by how much and is invalid. It never cuts a paste short. */
export const OverLimit = () => {
  const [value, setValue] = useState('0123456789\n0123456789\n0123456789');
  return (
    <Field label="Notes" layout="stacked" lane>
      <TextArea value={value} rows={3} maxBytes={24} onValueChange={setValue} />
    </Field>
  );
};

/** A refused value keeps its text, shows why in the lane and is marked invalid. */
export const Invalid = () => {
  const [value, setValue] = useState('not a certificate');
  return (
    <Field
      label="Certificate chain"
      layout="stacked"
      message={{ kind: 'error', text: 'Not a PEM certificate.' }}
    >
      <TextArea value={value} mono rows={3} onValueChange={setValue} />
    </Field>
  );
};

/** A text area that cannot be changed says why, in its lane and as its description; it stays focusable and selectable. */
export const DisabledWithReason = () => (
  <Field label="Notes" layout="stacked" disabledReason="Start the plugin to change this.">
    <TextArea value={'First line\nSecond line'} rows={3} onValueChange={() => undefined} />
  </Field>
);

/** A field of a kind this version cannot change: read-only, selectable, not dimmed. */
export const ReadOnlyNotSupported = () => (
  <Field
    label="Notes"
    layout="stacked"
    readOnly
    message={{ kind: 'info', text: 'Not supported in this version.' }}
  >
    <TextArea value={'First line\nSecond line'} rows={3} onValueChange={() => undefined} />
  </Field>
);
