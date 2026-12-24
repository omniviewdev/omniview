import { Button, Field, FormActions, KeyValue, Notice, SectionCard, Select, Sheet, TextInput } from '@omniviewdev/kit';
import { useEffect, useState, type ReactNode } from 'react';
import { BindSheet } from './BindSheet';
import { boundTo } from './core/bindings';
import { labelProblem, leaseProblem, secondsOf } from './core/issuers';
import type { SlotRow } from './core/slots';
import { offeredOf, slotWaysOf, SUGGESTED, type Offered } from './core/suggestions';
import { BIND, ISSUED } from './core/words';
import styles from './CredentialsPage.module.css';
import { targetOf } from './SlotDetail';
import type { CredentialsSnapshot, CredentialsStore, Making } from './store';

// What the host suggests for a slot that nothing is bound to, and the sheet a person accepts one in. Nothing is chosen for the person, not even where there is one way alone, and nothing is sent to the host until they confirm: each way is listed with all of it (the
// plugin's id, the connection that holds the sign-in, what it signs in as and every setting), and the sheet says all of it again. A way that binds a credential the host holds is confirmed in the page's sheet of a binding, with that credential chosen. A way that makes
// one fixes everything but the name and the longest lease, which its sheet asks for, and the values go back to the host as it said them.

/** The longest name, in bytes, the host keeps of a credential's label. */
const LABEL_BYTES = 256;

/** A way a person chose, for the slot they chose it for. */
type Accepted = { readonly row: SlotRow; readonly offered: Offered };

type SuggestedProps = { readonly row: SlotRow; readonly snapshot: CredentialsSnapshot; readonly store: CredentialsStore };

/**
 * The suggestions of the slot on screen and the sheet of the one a person chose. The sheet stays while the slot it was chosen for is on screen, also once something is bound to it: that it was bound meanwhile is what the sheet then says.
 */
export default function Suggested({ row, snapshot, store }: SuggestedProps) {
  const [accepted, setAccepted] = useState<Accepted | undefined>(undefined);
  return (
    <>
      {row.needsBinding ? <SuggestedBlock row={row} snapshot={snapshot} store={store} onAccept={setAccepted} /> : null}
      {accepted === undefined ? null : (
        <SuggestedSheet
          accepted={accepted}
          snapshot={snapshot}
          store={store}
          onClose={() => {
            setAccepted(undefined);
          }}
        />
      )}
    </>
  );
}

/** The place of the suggestions while there is none to list: one line under their title. */
function Place({ line }: { readonly line: string }) {
  return (
    <SectionCard title={SUGGESTED.title} level={3} pad data-cu-part="suggested">
      <p>{line}</p>
    </SectionCard>
  );
}

type BlockProps = {
  readonly row: SlotRow;
  readonly snapshot: CredentialsSnapshot;
  readonly store: Pick<CredentialsStore, 'suggestions'>;
  readonly onAccept: (accepted: Accepted) => void;
};

function SuggestedBlock({ row, snapshot, store, onAccept }: BlockProps) {
  const { rows, issuers, offering, connectionsOf } = snapshot;
  const { plugin, connection } = row;
  // Asked again when the credentials or the issuers the page holds are others: a way may have become one that binds.
  const held = JSON.stringify([rows.map((listed) => listed.key), issuers.map((issuer) => issuer.key)]);
  // Nothing before the host answered; an answer of `undefined` is a host that could not say.
  const [asked, setAsked] = useState<{ readonly answer: unknown } | undefined>(undefined);
  useEffect(() => {
    let live = true;
    const answered = (answer: unknown): void => {
      if (live) {
        setAsked({ answer });
      }
    };

    void store.suggestions(plugin, connection).then(answered, () => {
      answered(undefined);
    });
    return () => {
      live = false;
    };
  }, [store, plugin, connection, held]);

  if (asked === undefined || asked.answer === undefined) {
    return <Place line={asked === undefined ? SUGGESTED.reading : SUGGESTED.unread} />;
  }

  const { ways, leftOut } = slotWaysOf(asked.answer, row.slot);
  const offered = ways.flatMap((way) =>
    offeredOf(way, {
      plugin,
      rows,
      issuers,
      pluginName: (id) => offering.find((entry) => entry.id === id)?.name,
      connectionName: (of, key) => connectionsOf(of).find((choice) => choice.key === key)?.name,
    }) ?? []);
  const unshown = leftOut + ways.length - offered.length;
  if (offered.length === 0 && unshown === 0) {
    return <Place line={SUGGESTED.none} />;
  }

  return (
    <SectionCard title={SUGGESTED.title} level={3} pad data-cu-part="suggested">
      {offered.map((item, position) => (
        <div key={position} role="group" aria-label={item.title} className={styles.suggestion}>
          <strong>{item.title}</strong>
          <KeyValue rows={item.facts.map((fact) => ({ ...fact }))} />
          {item.why === '' ? null : <p>{item.why}</p>}
          <Button
            size="compact"
            description={item.title}
            onClick={(event) => {
              // The sheet gives the focus back to what opened it, which must hold it when it opens.
              event.currentTarget.focus();
              onAccept({ row, offered: item });
            }}
          >
            {SUGGESTED.review}
          </Button>
        </div>
      ))}
      {unshown === 0 ? null : <p>{SUGGESTED.leftOut(unshown)}</p>}
    </SectionCard>
  );
}

type SheetProps = {
  readonly accepted: Accepted;
  readonly snapshot: CredentialsSnapshot;
  readonly store: CredentialsStore;
  readonly onClose: () => void;
};

function SuggestedSheet({ accepted, snapshot, store, onClose }: SheetProps) {
  const { row, offered } = accepted;
  const facts = (
    <SectionCard title={SUGGESTED.title} level={3} pad>
      <KeyValue rows={[{ label: SUGGESTED.facts.target, value: `${row.name}, ${row.slotTitle}` }, ...offered.facts]} />
    </SectionCard>
  );
  if (offered.way.action === 'bind') {
    return (
      <BindSheet
        mode={{ kind: 'change', plugin: row.plugin, meta: row.name, use: targetOf(row), current: undefined, chosen: offered.way.credential }}
        rows={snapshot.rows}
        connectionsOf={snapshot.connectionsOf}
        store={store}
        note={facts}
        onClose={onClose}
      />
    );
  }

  return <CreateSheet accepted={accepted} snapshot={snapshot} store={store} onClose={onClose} facts={facts} />;
}

function CreateSheet({ accepted, snapshot, store, onClose, facts }: SheetProps & { readonly facts: ReactNode }) {
  const { row, offered } = accepted;
  const [label, setLabel] = useState(offered.name);
  const [leaseChoice, setLeaseChoice] = useState('0');
  const [seconds, setSeconds] = useState('');
  const [pending, setPending] = useState(false);
  // The credential that was made and not bound: the next try binds it and makes no other.
  const [made, setMade] = useState<string | undefined>(undefined);
  const [failure, setFailure] = useState<string | undefined>(undefined);
  const [told, setTold] = useState<{ readonly now: string | undefined } | undefined>(undefined);
  const [tried, setTried] = useState(false);

  // The slot was bound meanwhile: by what this window's rows say, or by what the host said as the person confirmed.
  const holds = boundTo(snapshot.rows, row.plugin, row.connection, row.slot);
  const moved = told !== undefined || holds !== undefined;
  const now = told === undefined ? holds?.row.label : told.now;
  const lease = leaseChoice === 'custom' ? seconds : leaseChoice;
  const labelled = made === undefined ? labelProblem(label, LABEL_BYTES) : undefined;
  const leased = made === undefined ? leaseProblem(lease) : undefined;

  const submit = (): void => {
    setTried(true);
    if (pending || moved || labelled !== undefined || leased !== undefined) {
      return;
    }

    const { way } = offered;
    setPending(true);
    setFailure(undefined);
    const request = {
      issuerPlugin: way.issuerPlugin,
      issuer: way.issuer,
      parameters: { candidate: way.candidate, maxLeaseSeconds: secondsOf(lease) ?? 0 },
      issuerParameters: Object.fromEntries(way.settings.map((setting) => [setting.name, setting.sent])),
      inputs: {},
      label: label.trim(),
    };
    let id = made;
    const making: Making = async (client) => (id ??= await client.createIssued(row.plugin, request));
    void store.bind(row.plugin, row.connection, row.slot, making, 'next-start', '').then((result) => {
      setPending(false);
      setMade(id);
      if (result.kind === 'done') {
        onClose();
      } else if (result.kind === 'refused') {
        setFailure(result.text);
      } else {
        setTold({ now: result.now });
      }
    });
  };

  // Cancel waits for the host as Close and Escape do.
  const cancel = (): void => {
    if (!pending) {
      onClose();
    }
  };

  return (
    <Sheet
      title={ISSUED.title}
      icon="key-round"
      size="standard"
      meta={row.name}
      onClose={onClose}
      closeDisabledReason={pending ? 'Working' : undefined}
      data-cu-part="suggested-sheet"
      footer={<FormActions lead={<span>{SUGGESTED.next}</span>} cancel={{ label: 'Cancel', onSelect: cancel }} primary={{ label: made === undefined ? SUGGESTED.create : SUGGESTED.bind, onSelect: submit, busy: pending, disabledReason: moved ? BIND.moved.off : undefined }} />}
    >
      {moved ? (
        <Notice tone="warning" data-cu-part="moved">
          {`${BIND.moved.line} ${now === undefined ? BIND.moved.none : BIND.moved.now(now)}`}
        </Notice>
      ) : null}
      {facts}
      <SectionCard title={ISSUED.sections.credential} level={3} pad>
        <Field label={ISSUED.fields.name} required lane message={tried && labelled !== undefined ? { kind: 'error', text: labelled } : undefined}>
          <TextInput value={label} onValueChange={setLabel} disabledReason={made === undefined ? undefined : SUGGESTED.named} />
        </Field>
        <Field label={ISSUED.fields.lease}>
          <Select value={leaseChoice} onValueChange={setLeaseChoice} options={[...ISSUED.leases, ISSUED.custom]} />
        </Field>
        {leaseChoice === 'custom' ? (
          <Field label={ISSUED.fields.seconds} required lane message={leased !== undefined && (tried || seconds !== '') ? { kind: 'error', text: leased } : undefined}>
            <TextInput value={seconds} onValueChange={setSeconds} />
          </Field>
        ) : null}
      </SectionCard>
      {made === undefined || failure === undefined ? null : <Notice tone="warning">{SUGGESTED.made}</Notice>}
      {failure === undefined ? null : <Notice tone="error">{failure}</Notice>}
    </Sheet>
  );
}
