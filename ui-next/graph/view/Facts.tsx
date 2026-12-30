import {
  Badge,
  Chip,
  Disclosure,
  formatSeverity,
  KeyValue,
  Status,
  type KeyValueRow,
} from '@omniviewdev/kit';
import { useEffect, useState } from 'react';
import type { EdgeFacts, NodeFacts } from '../core/disclosure';
import type { EdgeExplanationView, ExplainEdge } from '../core/explainEdge';
import type { Say } from '../core/present';
import { DISCLOSURE, INSPECTOR, relationshipSense } from '../words';
import styles from './Page.module.css';

// What a card on the canvas and the inspector both say of a resource or a relationship. The facts are made once (`core/disclosure.ts`, by `inspectNode` and `inspectEdge`), and these parts draw them, so that the card says nothing the inspector does not and the other way
// round. Neither reads the history: the one read here is why a relationship links its ends, asked only while its disclosure is open.

function StatusValue({
  facts,
  say,
}: {
  readonly facts: NonNullable<NodeFacts['status']>;
  readonly say: Say;
}) {
  const { label, role, since } = facts;
  return (
    <span className={styles.marks}>
      {role === undefined ? label : <Status role={role}>{label}</Status>}
      {since === undefined ? null : (
        <span className={styles.more}>{`· ${DISCLOSURE.since(say.moment(since))}`}</span>
      )}
    </span>
  );
}

function FindingsValue({ findings }: { readonly findings: NonNullable<NodeFacts['findings']> }) {
  return (
    <span className={styles.marks}>
      <Badge
        severity={findings.severity}
        label={DISCLOSURE.findingsName}
        count={findings.count}
        focusable={false}
      />
      {DISCLOSURE.findingCount(findings.count, formatSeverity(findings.severity))}
    </span>
  );
}

/** The status, the findings, the chips and the relationships of a resource, as rows of facts. A resource that has none of a kind has no row for it. */
export function NodeFactsView({ facts, say }: { readonly facts: NodeFacts; readonly say: Say }) {
  const { status, findings, chips, relations } = facts;
  const rows: KeyValueRow[] = [];
  if (status !== undefined) {
    rows.push({
      id: 'status',
      label: status.recorded ? DISCLOSURE.recordedStatus : DISCLOSURE.status,
      value: <StatusValue facts={status} say={say} />,
    });
  }

  if (findings !== undefined) {
    rows.push({
      id: 'findings',
      label: DISCLOSURE.findings,
      value: <FindingsValue findings={findings} />,
    });
  }

  if (chips.length > 0) {
    rows.push({
      id: 'facts',
      label: DISCLOSURE.facts,
      value: (
        <span className={styles.marks}>
          {chips.map((chip) => (
            <Chip key={chip.id} tone={chip.tone} icon={chip.icon} tip={chip.tip}>
              {chip.text}
            </Chip>
          ))}
        </span>
      ),
    });
  }

  if (relations.length > 0) {
    rows.push({
      id: 'relationships',
      label: DISCLOSURE.relationships,
      value: relations
        .map(({ type, direction, count }) =>
          DISCLOSURE.relationCount(relationshipSense(type, direction), count),
        )
        .join(' · '),
    });
  }

  return rows.length === 0 ? null : <KeyValue rows={rows} data-graph-facts="node" />;
}

type Answered = { readonly id: string; readonly view: EdgeExplanationView };

/** What the host says joins the two ends: the one hop it read between them, asked when the disclosure opens and not before. */
function Explanation({ ask, id }: { readonly ask: ExplainEdge; readonly id: string }) {
  const [answered, setAnswered] = useState<Answered | undefined>();
  useEffect(() => {
    let current = true;
    void ask(id).then((view) => {
      if (current) {
        setAnswered({ id, view });
      }
    });
    return () => {
      current = false;
    };
  }, [ask, id]);

  // A picture that changed asks again, and the answer for the same relationship stays until the new one comes: nothing is blanked for a read that says the same.
  const view: EdgeExplanationView = answered?.id === id ? answered.view : { kind: 'loading' };
  switch (view.kind) {
    case 'loading':
      return <span className={styles.more}>{DISCLOSURE.loading}</span>;
    case 'failed':
      return <span className={styles.more}>{DISCLOSURE.failed}</span>;
    case 'unavailable':
      return <span className={styles.more}>{DISCLOSURE.unavailable}</span>;
    case 'ready': {
      const { hop } = view;
      const via = hop.via;
      const rows: KeyValueRow[] = [
        {
          id: 'reason',
          label: DISCLOSURE.reason,
          value:
            DISCLOSURE.reasons[
              hop.origin === 'keys' || hop.origin === 'live' ? hop.origin : 'stored'
            ],
        },
      ];
      if (via !== undefined) {
        rows.push(
          {
            id: 'joined',
            label: DISCLOSURE.joinedBy,
            value: [
              via.kind,
              via.value,
              via.with === undefined ? '' : `+ ${via.with.kind} ${via.with.value}`,
            ]
              .filter((part) => part !== '')
              .join(' '),
            mono: true,
          },
          { id: 'rule', label: DISCLOSURE.rule, value: via.rule, mono: true },
        );
      }

      return <KeyValue rows={rows} data-graph-facts="why" />;
    }
  }
}

/** The facts of a relationship, and why it links its ends when the host can say. `explain` is the model's for the picture that is drawn. */
export function EdgeFactsView({
  facts,
  say,
  id,
  explain,
}: {
  readonly facts: EdgeFacts;
  readonly say: Say;
  readonly id: string;
  readonly explain: ExplainEdge | undefined;
}) {
  const rows: KeyValueRow[] = [];
  if (facts.since !== undefined) {
    rows.push({ id: 'since', label: INSPECTOR.since, value: say.moment(facts.since) });
  }

  if (facts.until !== undefined) {
    rows.push({ id: 'until', label: INSPECTOR.until, value: say.moment(facts.until) });
  }

  rows.push(
    { id: 'strength', label: DISCLOSURE.strength, value: DISCLOSURE[facts.strength] },
    { id: 'origin', label: DISCLOSURE.origin, value: DISCLOSURE.origins[facts.origin] },
    { id: 'sense', label: DISCLOSURE.sense, value: DISCLOSURE.senses[facts.sense] },
  );
  return (
    <>
      <KeyValue rows={rows} data-graph-facts="edge" />
      {explain === undefined ? null : (
        <Disclosure title={DISCLOSURE.whyLinked}>
          <Explanation ask={explain} id={id} />
        </Disclosure>
      )}
    </>
  );
}
