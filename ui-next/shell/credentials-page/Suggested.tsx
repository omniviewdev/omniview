import {
  Button,
  Field,
  FormActions,
  KeyValue,
  Notice,
  SectionCard,
  Select,
  TextInput,
  type KeyValueRow,
} from '@omniviewdev/kit';
import { ConnectionSheet } from '../organization/environment';
import { useEffect, useRef, useState } from 'react';
import { ConnectionLabel } from '../ConnectionLabel';
import { boundTo } from './core/bindings';
import { bindingsOf } from './core/read';
import { labelProblem, leaseProblem, secondsOf } from './core/issuers';
import type { SlotRow } from './core/slots';
import { offeredOf, slotWaysOf, SUGGESTED, type Fact, type Offered } from './core/suggestions';
import { BIND, ISSUED } from './core/words';
import styles from './CredentialsPage.module.css';
import type { CredentialsSnapshot, CredentialsStore, Making } from './store';

// What the host suggests for a slot that nothing is bound to, and the sheet a person accepts one in. Nothing is chosen for the person, not even where there is one way alone, and nothing is sent to the host until they confirm: each way is listed with all of it (the
// plugin's id, the connection that holds the sign-in, what it signs in as and every setting), and the sheet says all of it again, with why. What the sheet binds is what it says: a credential the host holds is fixed in it, as is everything of one to be made but its
// name and longest lease, and the values go back to the host as it said them.

/** The longest name, in bytes, the host keeps of a credential's label. */
const LABEL_BYTES = 256;

/** A fact of a way as a row: the connection it names has its tile. */
const factRow = ({ label, value, connection }: Fact): KeyValueRow => ({
  label,
  value:
    connection === undefined ? (
      value
    ) : (
      <ConnectionLabel connection={{ ...connection, name: value }} />
    ),
});

/** A way a person chose, for the slot they chose it for. */
type Accepted = { readonly row: SlotRow; readonly offered: Offered };

type SuggestedProps = {
  readonly row: SlotRow;
  readonly snapshot: CredentialsSnapshot;
  readonly store: CredentialsStore;
};

/**
 * The suggestions of the slot on screen and the sheet of the one a person chose. The sheet stays while the slot it was chosen for is on screen, also once something is bound to it: that it was bound meanwhile is what the sheet then says.
 */
export default function Suggested({ row, snapshot, store }: SuggestedProps) {
  const [accepted, setAccepted] = useState<Accepted | undefined>(undefined);
  // The detail the sheet was opened from: it takes the focus where the button that opened the sheet went with the block (the slot was bound meanwhile).
  const detail = useRef<HTMLElement | null>(null);
  return (
    <>
      {row.needsBinding ? (
        <SuggestedBlock
          row={row}
          snapshot={snapshot}
          store={store}
          onAccept={(chosen, from) => {
            detail.current = from.closest('[data-cu-part="detail"]');
            setAccepted(chosen);
          }}
        />
      ) : null}
      {accepted === undefined ? null : (
        <SuggestedSheet
          accepted={accepted}
          snapshot={snapshot}
          store={store}
          onClose={() => {
            setAccepted(undefined);
            if (!row.needsBinding) {
              // Once the sheet is gone, which gives the focus back to a button that is not there any more.
              queueMicrotask(() => detail.current?.focus());
            }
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
  readonly onAccept: (accepted: Accepted, from: HTMLElement) => void;
};

function SuggestedBlock({ row, snapshot, store, onAccept }: BlockProps) {
  const { rows, issuers, offering, connectionsOf, reading } = snapshot;
  const { plugin, connection } = row;
  // Nothing before the host answered; an answer of `undefined` is a host that could not say.
  const [asked, setAsked] = useState<{ readonly answer: unknown } | undefined>(undefined);
  // Asked again when what the page holds was read again or moved (a Refresh, a plugin that started or stopped, a connection that changed: each makes the rows anew), once the read is over. A request that is left, or overtaken, is cancelled.
  useEffect(() => {
    if (reading) {
      return undefined;
    }

    const controller = new AbortController();
    const answered = (answer: unknown): void => {
      if (!controller.signal.aborted) {
        setAsked({ answer });
      }
    };

    void store.suggestions(plugin, connection, controller.signal).then(answered, () => {
      answered(undefined);
    });
    return () => {
      controller.abort();
    };
  }, [store, plugin, connection, rows, reading]);

  if (asked === undefined || asked.answer === undefined) {
    return <Place line={asked === undefined ? SUGGESTED.reading : SUGGESTED.unread} />;
  }

  const { ways, leftOut, unanswered } = slotWaysOf(asked.answer, row.slot);
  const offered = ways.flatMap(
    (way) =>
      offeredOf(way, {
        plugin,
        rows,
        issuers,
        pluginName: (id) => offering.find((entry) => entry.id === id)?.name,
        connectionName: (of, key) => connectionsOf(of).find((choice) => choice.key === key)?.name,
      }) ?? [],
  );
  const unshown = leftOut + ways.length - offered.length;
  if (offered.length === 0 && unshown === 0) {
    return <Place line={unanswered ? SUGGESTED.unanswered : SUGGESTED.none} />;
  }

  return (
    <SectionCard title={SUGGESTED.title} level={3} pad data-cu-part="suggested">
      {offered.map((item, position) => (
        <div key={position} role="group" aria-label={item.title} className={styles.suggestion}>
          <strong>{item.title}</strong>
          <KeyValue rows={item.facts.map(factRow)} />
          {item.why === '' ? null : <p>{item.why}</p>}
          <Button
            size="compact"
            description={item.title}
            onClick={(event) => {
              // The sheet gives the focus back to what opened it, which must hold it when it opens.
              event.currentTarget.focus();
              onAccept({ row, offered: item }, event.currentTarget);
            }}
          >
            {SUGGESTED.review}
          </Button>
        </div>
      ))}
      {unshown === 0 ? null : <p>{SUGGESTED.leftOut(unshown)}</p>}
      {unanswered ? <p>{SUGGESTED.unanswered}</p> : null}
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
  const binds = offered.way.action === 'bind';
  const [label, setLabel] = useState(offered.name);
  const [leaseChoice, setLeaseChoice] = useState('0');
  const [seconds, setSeconds] = useState('');
  const [pending, setPending] = useState(false);
  // The credential there is to bind: the one the host holds, or the one that was made here, so that the next try binds it and makes no other.
  const [made, setMade] = useState<string | undefined>(binds ? offered.way.credential : undefined);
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
    let id = made;
    const making: Making = async (client) => {
      if (id === undefined) {
        // Nothing is made for a slot that is bound by now; the store says what it holds.
        if (
          bindingsOf(
            await client.bindings(row.plugin, row.connection, new AbortController().signal),
          ).some((entry) => !entry.damaged && entry.slot === row.slot)
        ) {
          return '';
        }

        id = await client.createIssued(row.plugin, {
          issuerPlugin: way.issuerPlugin,
          issuer: way.issuer,
          parameters: { candidate: way.candidate, maxLeaseSeconds: secondsOf(lease) ?? 0 },
          issuerParameters: Object.fromEntries(
            way.settings.map((setting) => [setting.name, setting.sent]),
          ),
          inputs: {},
          label: label.trim(),
        });
      }

      return id;
    };

    void store
      .bind(row.plugin, row.connection, row.slot, making, 'next-start', '')
      .then((result) => {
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

  const settled = made === undefined ? undefined : SUGGESTED.named;
  return (
    <ConnectionSheet
      of={{ plugin: row.plugin, key: row.connection }}
      title={binds ? BIND.bind.title : ISSUED.title}
      icon={binds ? 'plug' : 'key-round'}
      size="standard"
      meta={row.name}
      onClose={onClose}
      closeDisabledReason={pending ? 'Working' : undefined}
      data-cu-part="suggested-sheet"
      footer={
        <FormActions
          lead={<span>{SUGGESTED.next}</span>}
          cancel={{ label: 'Cancel', onSelect: cancel }}
          primary={{
            label: made === undefined ? SUGGESTED.create : SUGGESTED.bind,
            onSelect: submit,
            busy: pending,
            disabledReason: moved ? BIND.moved.off : undefined,
          }}
        />
      }
    >
      {moved ? (
        <Notice tone="warning" data-cu-part="moved">
          {`${BIND.moved.line} ${now === undefined ? BIND.moved.none : BIND.moved.now(now)}`}
        </Notice>
      ) : null}
      <SectionCard title={SUGGESTED.title} level={3} pad>
        <KeyValue
          rows={[
            {
              label: SUGGESTED.facts.target,
              value: (
                <ConnectionLabel
                  connection={{ plugin: row.plugin, key: row.connection, name: row.name }}
                  more={`, ${row.slotTitle}`}
                />
              ),
            },
            ...offered.facts.map(factRow),
          ]}
        />
        {offered.why === '' ? null : <p>{offered.why}</p>}
      </SectionCard>
      {binds ? null : (
        <SectionCard title={ISSUED.sections.credential} level={3} pad>
          <Field
            label={ISSUED.fields.name}
            required
            lane
            message={
              tried && labelled !== undefined ? { kind: 'error', text: labelled } : undefined
            }
          >
            <TextInput value={label} onValueChange={setLabel} disabledReason={settled} />
          </Field>
          <Field label={ISSUED.fields.lease}>
            <Select
              value={leaseChoice}
              onValueChange={setLeaseChoice}
              options={[...ISSUED.leases, ISSUED.custom]}
              disabledReason={settled}
            />
          </Field>
          {leaseChoice === 'custom' ? (
            <Field
              label={ISSUED.fields.seconds}
              required
              lane
              message={
                leased !== undefined && (tried || seconds !== '')
                  ? { kind: 'error', text: leased }
                  : undefined
              }
            >
              <TextInput value={seconds} onValueChange={setSeconds} disabledReason={settled} />
            </Field>
          ) : null}
        </SectionCard>
      )}
      {binds || made === undefined || pending ? null : (
        <Notice tone="warning">{SUGGESTED.made}</Notice>
      )}
      {failure === undefined ? null : <Notice tone="error">{failure}</Notice>}
    </ConnectionSheet>
  );
}
