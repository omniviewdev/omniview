import {
  Button,
  FormActions,
  KeyValue,
  Notice,
  SectionCard,
  Sheet,
  Status,
  compactAge,
  tip,
  useAge,
  type KeyValueRow,
} from '@omniviewdev/kit';
import {
  leasesOf,
  REVOCATIONS_SHOWN,
  revocationLine,
  revocationTally,
  REVOKING,
  type RevocationFacts,
  type RevocationNotice,
  type RevocationTime,
} from './core/revocations';
import { localOf, stampOf } from './core/text';
import type { Row } from './core/types';
import styles from './CredentialsPage.module.css';
import type { Revocations } from './store';

// What the page says of the leases of the issuers that revoke, from the host's journal: the detail's section for an issued credential (each lease it made, by where it stands), the page's notice of what is not revoked yet, and the sheet that notice opens, which is the one place
// a lease of a credential that was deleted can be read. Every word of a state and a reason is the host's fixed word in the page's own (`core/revocations.ts`); the instants are the host's, and the page adds only the countdown to or from each (the kit's shared age clock).

/** An instant as the page says every time: how long to or since, and the exact instant. */
function Moment({ time }: { readonly time: RevocationTime }) {
  const age = useAge(time.at, compactAge);
  return (
    <>
      <span data-cu-part="revocation-time">{age.startsWith('in ') ? age : `${age} ago`}</span>{' '}
      <span tabIndex={0} data-ov-tip-target="" className={styles.muted} {...tip(stampOf(time.at))}>
        {localOf(time.at)}
      </span>
      {time.note === '' ? null : (
        <span className={styles.note} data-cu-part="revocation-cause">
          {time.note}
        </span>
      )}
    </>
  );
}

/** One lease: where it stands, the instants that matter in that state, how many times the issuer was asked and why it stands there. Only what is true of the state is drawn. */
function Lease({
  entry,
  lead,
}: {
  readonly entry: RevocationFacts;
  readonly lead?: KeyValueRow | undefined;
}) {
  const line = revocationLine(entry);
  const rows: readonly KeyValueRow[] = [
    ...(lead === undefined ? [] : [lead]),
    {
      label: 'State',
      value: (
        <Status role={line.face.role} motion="still">
          {line.face.word}
        </Status>
      ),
    },
    ...line.times.map((time): KeyValueRow => ({
      id: time.label,
      label: time.label,
      value: <Moment time={time} />,
    })),
    ...(line.tries === '' ? [] : [{ label: 'Tries', value: line.tries }]),
    ...(line.why === '' ? [] : [{ label: 'Why', value: line.why }]),
  ];
  return (
    <div className={styles.lease} data-cu-part="lease-line" data-cu-lease={entry.state}>
      <KeyValue rows={rows} labelWidth={96} />
    </div>
  );
}

type CardProps = { readonly row: Row; readonly revocations: Revocations };

/**
 * The leases an issued credential made, newest first, under its Lease: the latest few in full, and the rest by their words (a credential whose lease lasts an hour makes a lease an hour). A host that could not be read says so, and where it holds nothing of the credential
 * it says that and nothing else: a section that drew nothing would say that there is nothing to revoke.
 */
export function RevocationCard({ row, revocations }: CardProps) {
  if (row.form !== 'credential' || row.kind !== 'issued') {
    return null;
  }

  const made = leasesOf(revocations.entries, row.id);
  const unread = revocations.failed ? (
    <Notice tone="warning" data-cu-part="revocation-unread">
      {REVOKING.unread}
    </Notice>
  ) : null;
  if (made.length === 0) {
    return unread;
  }

  const earlier = revocationTally(made.slice(REVOCATIONS_SHOWN));
  return (
    <>
      {unread}
      <SectionCard
        title={REVOKING.section}
        level={3}
        pad
        count={made.length}
        data-cu-part="revocation"
      >
        {made.slice(0, REVOCATIONS_SHOWN).map((entry) => (
          <Lease key={entry.id} entry={entry} />
        ))}
        {earlier === '' ? null : (
          <p className={styles.tally} data-cu-part="revocation-earlier">
            {`${REVOKING.earlier}: ${earlier}.`}
          </p>
        )}
      </SectionCard>
    </>
  );
}

type NoticeProps = { readonly notice: RevocationNotice; readonly onShow: () => void };

/** The page's notice: how many leases are not revoked yet and how they stand, and the command that lists them. */
export function RevocationBanner({ notice, onShow }: NoticeProps) {
  return (
    <div className={styles.notice} data-cu-part="revocation-notice">
      <Notice
        tone={notice.tone}
        title={notice.title}
        live="status"
        actions={
          <Button
            size="compact"
            variant="secondary"
            onClick={(event) => {
              // The sheet gives the focus back to what opened it, which must hold it when it opens: a Mac browser does not focus a button that was pressed.
              event.currentTarget.focus();
              onShow();
            }}
          >
            {REVOKING.show}
          </Button>
        }
      >
        {notice.line}
      </Notice>
    </div>
  );
}

type SheetProps = {
  readonly entries: readonly RevocationFacts[];
  readonly rows: readonly Row[];
  /** Every credential of every plugin was read, so that one the page does not list is one that was deleted. Until then a lease is named by its label and nothing is said of what became of its credential. */
  readonly settled: boolean;
  readonly onClose: () => void;
};

/** The leases that are not revoked yet, each under the credential it was made for: by its name where the page lists it, and by the label the host kept where it was deleted, which is the only place a lease of a deleted credential can be read. */
export function RevocationsSheet({ entries, rows, settled, onClose }: SheetProps) {
  const listed = new Set(rows.map((row) => row.id));
  const nameOf = (entry: RevocationFacts): string => {
    if (!settled || listed.has(entry.credential)) {
      return entry.label;
    }

    return entry.label === '' ? REVOKING.deleted : `${entry.label} \u00b7 ${REVOKING.deleted}`;
  };

  return (
    <Sheet
      title={REVOKING.sheet.title}
      meta={REVOKING.sheet.meta}
      size="narrow"
      onClose={onClose}
      data-cu-part="revocations-sheet"
      footer={<FormActions cancel={{ label: REVOKING.sheet.close, onSelect: onClose }} />}
    >
      {/* The sheet's body scrolls where the leases are many, and holds nothing to press: the list is a tab stop of its own, so that the keys that scroll can reach it. */}
      <div
        role="region"
        aria-label={REVOKING.sheet.title}
        tabIndex={0}
        data-ov-scroll-region=""
        className={styles.leases}
        data-cu-part="revocations-list"
      >
        {entries.length === 0 ? <Notice tone="success">{REVOKING.sheet.none}</Notice> : null}
        {entries.map((entry) => (
          <Lease
            key={entry.id}
            entry={entry}
            lead={{ label: REVOKING.credential, value: nameOf(entry) }}
          />
        ))}
      </div>
    </Sheet>
  );
}
