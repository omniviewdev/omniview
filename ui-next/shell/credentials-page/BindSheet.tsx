import type { IdentityRef } from '@omniviewdev/kit';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  Field,
  FormActions,
  KeyValue,
  Notice,
  RichSelect,
  SectionCard,
  SegmentedControl,
  Select,
  type KeyValueRow,
} from '@omniviewdev/kit';
import { ConnectionSheet } from '../organization/environment';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { ConnectionLabel } from '../ConnectionLabel';
import { boundTo, credentialsFor, replacesWords, slotsFor } from './core/bindings';
import type { Declared } from './core/entry';
import type { ApplyMode, ConnectionChoice, Row } from './core/types';
import { BIND } from './core/words';
import type { CredentialsStore } from './store';

// The form that binds a credential to a slot of a connection, changes the credential a slot is bound to, or clears the slot: kit `Sheet`, what the person chooses, and when the change applies. The choices are the plugin's own declarations and what the page holds: the
// slots that take the credential's type, the connections the window lists for the plugin (by name: the key is what the host is asked by, and it is drawn nowhere, not even as the value of an option), the credentials that fit a slot (an issued one too). The change
// applies AT NEXT START unless the person chooses Now, which the window offers only for a connection that runs and which says that it restarts it. Nothing goes to the host until the person confirms; how it ended is said by a short confirmation of the window's (the store's
// `announce`) and the list and the header stay, so this form closes once the host has answered, and the host's refusal is said here, in the host's own words, with the sheet open and what was chosen kept.
//
// WHAT A BIND REPLACES IS SAID BESIDE ITS BUTTON. A bind puts a credential in place of the one the slot is bound to (the host binds "in place of"), so the sheet says it beside the button ("Replaces ci-token") and the button keeps its one name, Bind, whatever it does;
// the credential a slot holds already is not bound again, except to approve a server the host refused a connection for (below). And what the sheet says is what the page holds NOW (the rows are kept current by the host's events), never what was there when it was
// opened: a change or a clear that was opened on a binding which another window has changed since is not made over it (the slot is said to have changed, and the person opens it again), and the store asks the host what the slot holds as the person confirms, which closes
// the gap between the host's event and this window's read of it.

/** A slot of a connection, as a change or a clear is about it: the connection's key is what the host is asked by and is never drawn; the name is what a person reads. */
export type Target = {
  readonly connection: string;
  readonly slot: string;
  readonly slotTitle: string;
  readonly name: string;
  readonly connected: boolean;
};

export type BindMode =
  | { readonly kind: 'bind'; readonly row: Row }
  /** `meta` is what the sheet says under its title; `current` is what the slot is bound to now, where the page knows it (an unbound slot has none: choosing a credential for it binds). */
  | {
      readonly kind: 'change' | 'clear';
      readonly plugin: string;
      readonly meta: string;
      /** The connection that `meta` names, where it names one. */
      readonly identity?: IdentityRef | undefined;
      readonly use: Target;
      readonly current: Row | undefined;
    };

type BindSheetProps = {
  readonly mode: BindMode;
  /** Every credential the page holds, as it holds them now: a slot's choices are the plugin's, and what a slot is bound to is read from them. */
  readonly rows: readonly Row[];
  /** The connections the window lists for a plugin. */
  readonly connectionsOf: (plugin: string) => readonly ConnectionChoice[];
  readonly store: Pick<CredentialsStore, 'bind' | 'declared' | 'unbind'>;
  readonly onClose: () => void;
  /** What the caller says of where the credential goes, drawn above the binding. */
  readonly note?: ReactNode;
  /** A connection the host fixes has nothing to start again: when the change applies is not asked. */
  readonly builtIn?: boolean | undefined;
};

const NO_CHOICES: readonly ConnectionChoice[] = [];

export function BindSheet({
  mode,
  rows,
  connectionsOf,
  store,
  onClose,
  note,
  builtIn = false,
}: BindSheetProps) {
  const plugin = mode.kind === 'bind' ? mode.row.plugin : mode.plugin;
  const use = mode.kind === 'bind' ? undefined : mode.use;
  const current = mode.kind === 'bind' ? undefined : mode.current;
  // The sheet and its button have one name, Bind, for a slot that holds nothing and for one that holds a credential: what a bind replaces is said beside the button.
  const words = BIND[mode.kind === 'clear' ? 'clear' : 'bind'];
  // `null` while the host is read, `undefined` when it could not say; a clear needs no declaration.
  const [declared, setDeclared] = useState<Declared | undefined | null>(
    mode.kind === 'clear' ? undefined : null,
  );
  const [connection, setConnection] = useState('');
  const [slot, setSlot] = useState('');
  const [credential, setCredential] = useState(
    mode.kind === 'change' && current?.form === 'credential' ? current.id : '',
  );
  const [apply, setApply] = useState<ApplyMode>('next-start');
  const [pending, setPending] = useState(false);
  // The bind that is with the host, which Cancel takes back: the host may be asking the person about it.
  const bound = useRef<AbortController | undefined>(undefined);
  // What the host said the slot holds when the person confirmed and it was not what the sheet showed (`moved` of the store): shown until this window's own read has caught up.
  const [told, setTold] = useState<{ readonly now: string | undefined } | undefined>(undefined);
  // What the host refused the change for, in its own words: the sheet stays open, with what was chosen.
  const [refused, setRefused] = useState<string | undefined>(undefined);

  useEffect(() => {
    if (mode.kind === 'clear') {
      return undefined;
    }

    let live = true;
    void store.declared(plugin).then((read) => {
      if (live) {
        setDeclared(read);
      }
    });
    return () => {
      live = false;
    };
  }, [mode.kind, plugin, store]);

  const ready = declared ?? undefined;
  const choices = mode.kind === 'bind' ? connectionsOf(plugin) : NO_CHOICES;
  const slots =
    mode.kind === 'bind' && ready !== undefined ? slotsFor(ready.slots, mode.row.type) : [];
  const declaredSlot =
    use === undefined || ready === undefined
      ? undefined
      : ready.slots.find((candidate) => candidate.name === use.slot);
  const fits = declaredSlot === undefined ? [] : credentialsFor(rows, plugin, declaredSlot);

  // What is chosen: the one thing there is to choose is chosen already, and what was chosen that is no longer offered (a connection the window dropped) is not.
  const chosenConnection =
    mode.kind === 'bind'
      ? connection === ''
        ? choices.length === 1
          ? choices[0]
          : undefined
        : choices.find((choice) => choice.key === connection)
      : undefined;
  const reached = use?.connection ?? chosenConnection?.key;
  const chosenSlot =
    mode.kind === 'bind'
      ? slot === ''
        ? slots.length === 1
          ? slots[0]
          : undefined
        : slots.find((candidate) => candidate.name === slot)
      : undefined;
  const chosenCredential =
    mode.kind === 'change' ? fits.find((candidate) => candidate.id === credential) : undefined;

  // The slot this is about: the one a change or a clear was opened on, or the one the person chose; and what it holds NOW.
  const at =
    mode.kind === 'bind'
      ? chosenConnection !== undefined && chosenSlot !== undefined
        ? { connection: chosenConnection.key, slot: chosenSlot.name }
        : undefined
      : use === undefined
        ? undefined
        : { connection: use.connection, slot: use.slot };
  const held = at === undefined ? undefined : boundTo(rows, plugin, at.connection, at.slot);
  // A change or a clear was opened on what the slot held then (`current`; none for a slot nothing was bound to): a slot that holds another credential now was changed by another window, and is not changed over.
  const changedMeanwhile = mode.kind !== 'bind' && held?.row.key !== current?.key;
  const target = mode.kind === 'bind' ? mode.row : chosenCredential;
  const same = held !== undefined && held.row.key === target?.key;
  // Binding the credential a slot holds is the host's way to approve the server a connection reports now, which it refused the connection's start for: that, and nothing else, is a bind of what is bound already.
  const approves = same && held.use.approvable;

  // Whether the connection runs is what the window says NOW, not what it said when the sheet opened: for a change or a clear it is read from the slot's use as the rows hold it (they follow the window's connections), and the opening snapshot is only for a slot nothing holds.
  const connected =
    mode.kind === 'bind'
      ? chosenConnection?.connected === true
      : (held?.use ?? use)?.connected === true;
  // Now restarts a connection that runs; it is never sent for one that does not.
  const applied: ApplyMode = apply === 'now' && connected ? 'now' : 'next-start';
  const known = mode.kind === 'bind' ? chosenConnection !== undefined : true;

  const blocked =
    mode.kind !== 'bind' && changedMeanwhile
      ? BIND.moved.off
      : mode.kind === 'clear'
        ? undefined
        : declared === null
          ? BIND.reading
          : ready === undefined
            ? BIND.unread
            : mode.kind === 'bind'
              ? slots.length === 0
                ? BIND.none.slot
                : choices.length === 0
                  ? BIND.none.connection
                  : chosenConnection === undefined
                    ? BIND.choose.connection
                    : chosenSlot === undefined
                      ? BIND.choose.slot
                      : same && !approves
                        ? BIND.same.off
                        : undefined
              : declaredSlot === undefined
                ? BIND.none.declared
                : fits.length === 0
                  ? BIND.none.credential
                  : chosenCredential === undefined
                    ? BIND.choose.credential
                    : same && !approves
                      ? BIND.same.off
                      : undefined;

  const submit = (): void => {
    if (pending || blocked !== undefined) {
      return;
    }

    const given = new AbortController();
    bound.current = mode.kind === 'clear' ? undefined : given;
    // The credential the sheet believes the slot is bound to: what the host is asked to find there before anything is changed.
    const expected = mode.kind === 'bind' ? (held?.row.id ?? '') : (current?.id ?? '');
    const sent =
      mode.kind === 'clear' && use !== undefined
        ? store.unbind(
            plugin,
            use.connection,
            use.slot,
            applied,
            use.slot === '' ? undefined : expected,
          )
        : mode.kind === 'change' && use !== undefined && chosenCredential !== undefined
          ? store.bind(
              plugin,
              use.connection,
              use.slot,
              chosenCredential.id,
              applied,
              expected,
              given.signal,
            )
          : mode.kind === 'bind' && chosenConnection !== undefined && chosenSlot !== undefined
            ? store.bind(
                plugin,
                chosenConnection.key,
                chosenSlot.name,
                mode.row.id,
                applied,
                expected,
                given.signal,
              )
            : undefined;
    if (sent === undefined) {
      return;
    }

    setPending(true);
    setTold(undefined);
    setRefused(undefined);
    void sent.then((result) => {
      setPending(false);
      // A bind that was taken back says nothing: the sheet goes.
      if (result.kind === 'done' || given.signal.aborted) {
        onClose();
      } else if (result.kind === 'refused') {
        setRefused(result.text);
      } else {
        setTold({ now: result.now });
      }
    });
  };

  // A binding that is only read: the connection and the slot a change or a clear is about, and the credential a clear takes away.
  const facts: KeyValueRow[] =
    use === undefined
      ? []
      : [
          {
            label: BIND.field.connection,
            value: <ConnectionLabel connection={{ plugin, key: use.connection, name: use.name }} />,
          },
          ...(use.slot === ''
            ? []
            : [{ label: BIND.field.slot, value: use.slotTitle, mono: use.slotTitle === use.slot }]),
          ...(mode.kind === 'clear' && current?.form === 'credential'
            ? [{ label: BIND.field.credential, value: current.label }]
            : []),
        ];

  const index = chosenConnection === undefined ? -1 : choices.indexOf(chosenConnection);
  const ask = mode.kind === 'bind' || mode.kind === 'change';
  const offline =
    mode.kind === 'bind' && chosenConnection === undefined
      ? BIND.choose.connection
      : BIND.apply.off;

  // Close and Escape wait for the host: a sheet that went while its change ran would leave the next one to be refused as "one at a time", and the first one's end would close it. Cancel takes a bind back, and
  // the sheet goes once the call has ended.
  const cancel = (): void => {
    if (!pending) {
      onClose();
    } else {
      bound.current?.abort();
    }
  };

  // The one thing to say beside the main button, whose name never changes: the credential a bind takes the slot off, or, for the credential a slot holds already, the approval that binding it is.
  const consequence =
    mode.kind === 'clear' || held === undefined
      ? undefined
      : same
        ? approves
          ? BIND.approve.line
          : BIND.same.line
        : replacesWords(held.row);
  // What the slot holds now, for a person who was told it changed: what the host said as the person confirmed, while there is such a word, else what this window's rows say.
  const now = told === undefined ? held?.row.label : told.now;
  const moved = changedMeanwhile || told !== undefined;

  return (
    <ConnectionSheet
      of={reached === undefined ? undefined : { plugin, key: reached }}
      title={words.title}
      icon={mode.kind === 'clear' ? 'unplug' : 'plug'}
      size="narrow"
      meta={mode.kind === 'bind' ? mode.row.label : mode.meta}
      identity={mode.kind === 'bind' ? undefined : mode.identity}
      onClose={onClose}
      closeDisabledReason={pending ? 'Working' : undefined}
      data-cu-part="bind"
      data-ov-form={mode.kind === 'clear' || (ask && ready === undefined) ? undefined : mode.kind}
      footer={
        <FormActions
          lead={
            consequence === undefined ? undefined : <span data-cu-part="holds">{consequence}</span>
          }
          cancel={{ label: 'Cancel', onSelect: cancel }}
          primary={{
            label: words.confirm,
            onSelect: submit,
            busy: pending,
            disabledReason: blocked,
          }}
        />
      }
    >
      {declared === null ? <Notice tone="info">{BIND.reading}</Notice> : null}
      {declared === undefined && mode.kind !== 'clear' ? (
        <Notice tone="error">{BIND.unread}</Notice>
      ) : null}
      {moved ? (
        <Notice tone="warning" data-cu-part="moved">
          {`${BIND.moved.line} ${now === undefined ? BIND.moved.none : BIND.moved.now(now)}`}
        </Notice>
      ) : null}
      {note}
      {ask && ready === undefined ? null : (
        <SectionCard title="Binding" level={3} pad>
          {facts.length === 0 ? null : <KeyValue rows={facts} />}
          {mode.kind === 'bind' && ready !== undefined ? (
            <>
              <Field label={BIND.field.connection} required>
                <RichSelect
                  value={index < 0 ? '' : String(index)}
                  onValueChange={(next) => {
                    setConnection(choices[Number(next)]?.key ?? '');
                    // Now is chosen for the connection it was chosen for: another connection starts at the next start again.
                    setApply('next-start');
                  }}
                  options={choices.map((choice, position) => ({
                    value: String(position),
                    label: choice.name,
                    identity: connectionIdentity({ plugin, key: choice.key, name: choice.name }),
                  }))}
                  placeholder={BIND.pick.connection}
                />
              </Field>
              <Field label={BIND.field.slot} required>
                <Select
                  value={chosenSlot?.name ?? ''}
                  onValueChange={setSlot}
                  options={slots.map((candidate) => ({
                    value: candidate.name,
                    label: candidate.title,
                  }))}
                  placeholder={BIND.pick.slot}
                />
              </Field>
            </>
          ) : null}
          {mode.kind === 'change' ? (
            <Field label={BIND.field.credential} required>
              <Select
                value={chosenCredential?.id ?? ''}
                onValueChange={setCredential}
                options={fits.map((candidate) => ({
                  value: candidate.id,
                  label: candidate.attention
                    ? `${candidate.label} \u00b7 ${candidate.face.word}`
                    : candidate.label,
                }))}
                placeholder={BIND.pick.credential}
              />
            </Field>
          ) : null}
          {builtIn ? null : (
            <Field label={BIND.apply.label} help={known && !connected ? BIND.apply.off : undefined}>
              <SegmentedControl
                label={BIND.apply.label}
                value={applied}
                onValueChange={setApply}
                options={[
                  { value: 'next-start', label: BIND.apply.next },
                  {
                    value: 'now',
                    label: BIND.apply.now,
                    disabledReason: connected ? undefined : offline,
                  },
                ]}
              />
            </Field>
          )}
        </SectionCard>
      )}
      {applied === 'now' ? (
        <Notice tone="warning" data-cu-part="apply-warning">
          {mode.kind === 'clear' ? BIND.warn.clear : BIND.warn.bind}
        </Notice>
      ) : null}
      {refused === undefined ? null : (
        <Notice
          tone="error"
          title={BIND.outcome.refused[mode.kind === 'clear' ? 'clear' : 'bind']}
          live="alert"
          data-cu-part="refused"
        >
          {refused}
        </Notice>
      )}
    </ConnectionSheet>
  );
}
