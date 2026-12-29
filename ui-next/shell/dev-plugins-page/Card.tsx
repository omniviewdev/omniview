import {
  Button,
  Disclosure,
  KeyValue,
  Line,
  MiddleEllipsis,
  Notice,
  ProblemList,
  SectionCard,
  Stack,
  Status,
  Text,
  compactAge,
  useAge,
  type KeyValueRow,
} from '@omniviewdev/kit';
import { memo } from 'react';
import { cardOf, type CardAction, type StageFact } from './core/model';
import type { Action, Build, Face, Plugin } from './core/types';
import { durationOf, FACTS, NO_BUILD, omittedWords, PROBLEMS_LABEL, SECTIONS } from './core/words';
import { OutputPane } from './OutputPane';
import styles from './DevPluginsPage.module.css';
import type { DevPluginsStore } from './store';

// One plugin a developer linked, as a card (the mock's `serverCard`, shell-page-devtools.js 854-871): its name and version, where it stands and what can be done to it in the heading lane, its facts, why it failed when it did, the problems it left, and its output. The card draws
// the host's descriptor of the plugin (`core/model.ts`) and decides none of it: the stages are the host's, the actions are the host's, in the host's order and with the host's reasons for the ones that cannot run now. It is drawn again only when its own plugin, its own
// asked action or its own failure changed: the store keeps the object of a plugin that says what it said.

/** The age of a build and how long it took: `2m ago · 3.1 s`. The age is kept current by the page's one age clock, so a card wakes only when its own label changes. */
function LastBuild({ build }: { readonly build: Build }) {
  const age = useAge(build.at, compactAge);
  return (
    <>
      {age === '' ? null : `${age} ago \u00b7 `}
      {durationOf(build.durationMs)}
    </>
  );
}

/** A state: the glyph of its role and its word. A state that is progress may be queued, which has a glyph of its own. */
export function FaceStatus({ face }: { readonly face: Face }) {
  return face.role === 'progress' ? (
    <Status role="progress" queued={face.queued}>
      {face.word}
    </Status>
  ) : (
    <Status role={face.role}>{face.word}</Status>
  );
}

/** The stages, one after the other: each is a `Line` of its name, muted, and how it stands, on one baseline. */
function Stages({ stages }: { readonly stages: readonly StageFact[] }) {
  return (
    <ul className={styles.stages} aria-label={FACTS.stages}>
      {stages.map(({ name, face }) => (
        <Line key={name} as="li" gap={4}>
          <Text tone="muted">{name}</Text>
          <FaceStatus face={face} />
        </Line>
      ))}
    </ul>
  );
}

/** The facts the source says a card has: where it is linked from, the dev server of an interface and the last build of a backend, and the stages of a plugin that runs. */
function factsOf(plugin: Plugin, stages: readonly StageFact[]): readonly KeyValueRow[] {
  const rows: KeyValueRow[] = [
    {
      id: 'source',
      label: FACTS.source,
      value:
        plugin.source === '' ? undefined : <MiddleEllipsis path>{plugin.source}</MiddleEllipsis>,
      mono: true,
    },
  ];
  if (plugin.ui) {
    rows.push({ id: 'dev-server', label: FACTS.devServer, value: plugin.devServer, mono: true });
  }

  if (plugin.backend) {
    rows.push({
      id: 'last-build',
      label: FACTS.lastBuild,
      value: plugin.lastBuild === undefined ? NO_BUILD : <LastBuild build={plugin.lastBuild} />,
    });
  }

  if (stages.length > 0) {
    rows.push({ id: 'stages', label: FACTS.stages, value: <Stages stages={stages} /> });
  }

  return rows;
}

function ActionButton({
  action,
  onRun,
}: {
  readonly action: CardAction;
  readonly onRun: (action: Action) => void;
}) {
  return (
    <Button
      size="row"
      icon={action.icon}
      busy={action.busy}
      disabledReason={action.disabled}
      data-dp-action={action.action}
      onClick={() => {
        onRun(action.action);
      }}
    >
      {action.label}
    </Button>
  );
}

type CardProps = {
  readonly plugin: Plugin;
  /** The action this window asked of the plugin and the host has not answered. */
  readonly asked: Action | undefined;
  /** Why the last action this window asked of the plugin failed. */
  readonly failure: string | undefined;
  readonly store: Pick<DevPluginsStore, 'run' | 'dismiss' | 'output'>;
};

function CardView({ plugin, asked, failure, store }: CardProps) {
  const card = cardOf(plugin, asked);
  const run = (action: Action): void => {
    void store.run(plugin.id, action);
  };

  return (
    <SectionCard
      title={plugin.name}
      meta={plugin.version === '' ? undefined : plugin.version}
      pad
      data-dp-card={plugin.id}
      data-dp-phase={plugin.phase}
      actions={
        <>
          <FaceStatus face={card.status} />
          {card.actions.map((action) => (
            <ActionButton key={action.action} action={action} onRun={run} />
          ))}
        </>
      }
    >
      <Stack gap={8}>
        <KeyValue rows={factsOf(plugin, card.stages)} labelWidth={96} />
        {plugin.error === undefined ? null : (
          <Notice tone="error" data-dp-part="error">
            {plugin.error}
          </Notice>
        )}
        {failure === undefined ? null : (
          <Notice
            tone="error"
            live="alert"
            data-dp-part="failure"
            dismiss={{
              label: 'Dismiss',
              onDismiss: () => {
                store.dismiss(plugin.id);
              },
            }}
          >
            {failure}
          </Notice>
        )}
        {card.problems.length === 0 ? null : (
          <Disclosure
            title={SECTIONS.problems}
            meta={card.summary}
            defaultOpen={plugin.errors > 0}
            data-dp-part="problems"
          >
            <ProblemList label={PROBLEMS_LABEL(plugin.name)} problems={card.problems} />
            {card.omitted === 0 ? null : (
              <Text variant="caption" tone="muted">
                {omittedWords(card.omitted)}
              </Text>
            )}
          </Disclosure>
        )}
        <Disclosure title={SECTIONS.output} data-dp-part="output-section">
          <OutputPane output={store.output(plugin.id)} name={plugin.name} />
        </Disclosure>
      </Stack>
    </SectionCard>
  );
}

export const Card = memo(CardView);
