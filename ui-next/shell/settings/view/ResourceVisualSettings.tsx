import {
  Button,
  ConfirmDialog,
  Disclosure,
  IconButton,
  KindTile,
  Notice,
  Stack,
  Text,
  Toggle,
  isIconName,
} from '@omniviewdev/kit';
import { Activity, useContext, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { SettingsWindowShown } from '../context';
import {
  EMPTY_VISUAL_DOCUMENT,
  MAX_VISUAL_RULES,
  assetSource,
  createVisualDocumentStore,
  moved,
  skippedRules,
  visualProblem,
  withPack,
  withRule,
  without,
  type StoredRule,
  type VisualCatalog,
  type VisualEngineClient,
  type VisualPackRule,
  type VisualRule,
  type VisualSettingsClient,
  type VisualTarget,
} from '../model/visualRules';
import { runtimeClient } from '../runtime';
import { visualEngine } from '../visualService';
import {
  tileVisualOf,
  VisualRuleEditor,
  type VisualRuleEditorProps,
} from './ResourceVisualRuleEditor';
import styles from './ResourceVisualSettings.module.css';

// Resource Visuals in Settings: the person's rules (made, changed, turned off, put in order, deleted), the packs the plugins bring (turned on or off; a pack's rule can be overridden by a rule of the person's), and a
// reset that is always there. The backend's engine applies all of it; this edits the one document the host stores and asks the engine what it knows and what a draft would do.

type Level = 'h3' | 'h4';

type Editing = {
  readonly serial: number;
  readonly trigger: HTMLButtonElement;
  /** The rule being changed, as the person saw it; absent for a new one. */
  readonly initial?: StoredRule | undefined;
  readonly seed?: VisualRuleEditorProps['seed'];
  /** The id of the rule: a new one's is made once, so a draft and a retried save stay one rule. */
  readonly id: string;
};

type CatalogState =
  | { readonly phase: 'loading' }
  | { readonly phase: 'ready'; readonly catalog: VisualCatalog }
  | { readonly phase: 'failed'; readonly message: string };

const newRuleId = (): string =>
  `user/${Array.from(crypto.getRandomValues(new Uint32Array(2)), (part) => part.toString(16).padStart(8, '0')).join('')}`;

function targetWords(target: VisualTarget, catalog: VisualCatalog | undefined): string {
  if ('provider' in target) {
    const known = catalog?.targets.find(
      (candidate) => candidate.provider === target.provider && candidate.type === target.type,
    );
    return known === undefined
      ? `${target.provider} · ${target.type}`
      : `${known.label} (${target.provider})`;
  }

  return 'connection' in target
    ? `Connections of ${target.connection.plugin}`
    : `Folders of ${target.folder.plugin}`;
}

/** The tile of a rule of the person's, drawn from its own style. */
function RuleTile({ rule }: { readonly rule: VisualRule }) {
  const { icon, asset, tone, identity } = rule.style;
  return (
    <KindTile
      icon={'provider' in rule.target ? 'box' : 'connection' in rule.target ? 'server' : 'folder'}
      tone={tone}
      visual={{
        icon: icon !== undefined && isIconName(icon) ? icon : undefined,
        src: asset === undefined ? undefined : assetSource(asset),
        mode: 'image',
        tone,
        identity,
      }}
    />
  );
}

function PackRuleRow({
  rule,
  catalog,
  disabledReason,
  onOverride,
}: {
  readonly rule: VisualPackRule;
  readonly catalog: VisualCatalog;
  readonly disabledReason: string | undefined;
  readonly onOverride: (trigger: HTMLButtonElement) => void;
}) {
  const name = rule.label ?? rule.id;
  return (
    <li className={styles.row}>
      <div className={styles.match}>
        <KindTile icon="box" visual={tileVisualOf(rule.style)} />
        <Stack gap={4}>
          <Text>{name}</Text>
          <Text
            variant="caption"
            tone="muted"
          >{`${targetWords(rule.target, catalog)}${rule.part === undefined ? '' : ` · each ${rule.part}`}`}</Text>
        </Stack>
      </div>
      <Button
        size="row"
        disabledReason={disabledReason}
        onClick={(event) => {
          onOverride(event.currentTarget);
        }}
      >
        Override…
      </Button>
    </li>
  );
}

export type ResourceVisualSettingsProps = {
  readonly level: Level;
  /** The host's settings service. Absent: the runtime's. */
  readonly settings?: VisualSettingsClient | undefined;
  /** The engine's editing calls. Absent: the host's binding. */
  readonly engine?: VisualEngineClient | undefined;
};

export function ResourceVisualSettings({
  level,
  settings,
  engine = visualEngine,
}: ResourceVisualSettingsProps) {
  const shown = useContext(SettingsWindowShown);
  // Hidden with its window, not dropped: a rule that is being written stays, and nothing runs meanwhile.
  return (
    <Activity mode={shown ? 'visible' : 'hidden'}>
      <Editor level={level} settings={settings} engine={engine} />
    </Activity>
  );
}

function Editor({
  level,
  settings,
  engine,
}: {
  readonly level: Level;
  readonly settings: VisualSettingsClient | undefined;
  readonly engine: VisualEngineClient;
}) {
  const [store] = useState(() => createVisualDocumentStore(settings ?? runtimeClient()));
  const { phase, document } = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const [catalogState, setCatalogState] = useState<CatalogState>({ phase: 'loading' });
  const [catalogSerial, setCatalogSerial] = useState(0);
  const [editing, setEditing] = useState<Editing>();
  const [serial, setSerial] = useState(0);
  const [pending, setPending] = useState<'change' | 'reset'>();
  const [problem, setProblem] = useState<string>();
  const [resetting, setResetting] = useState(false);
  const [resetProblem, setResetProblem] = useState<string>();

  // What the engine knows, asked again whenever the stored document changes (its account of the person's rules follows it) and when the person asks.
  useEffect(() => {
    let live = true;
    engine.catalog().then(
      (catalog) => {
        if (live) {
          setCatalogState({ phase: 'ready', catalog });
        }
      },
      (error: unknown) => {
        if (live) {
          setCatalogState({
            phase: 'failed',
            message: visualProblem(error, 'What the visual engine knows is unavailable.'),
          });
        }
      },
    );
    return () => {
      live = false;
    };
  }, [engine, document, catalogSerial]);

  const catalog = catalogState.phase === 'ready' ? catalogState.catalog : undefined;
  const issues = useMemo(
    () => new Map((catalog?.userIssues ?? []).map((issue) => [issue.index, issue.message])),
    [catalog],
  );
  const skipped = useMemo(() => skippedRules(catalog?.userIssues ?? []), [catalog]);
  const blocked = pending !== undefined || phase !== 'ready' ? 'Unavailable' : undefined;
  const newRuleBlocked =
    blocked ??
    (catalog === undefined
      ? 'Loading what the engine knows'
      : document.rules.length >= MAX_VISUAL_RULES
        ? 'Rule limit reached'
        : undefined);

  const begin = (
    trigger: HTMLButtonElement,
    initial?: StoredRule,
    seed?: Editing['seed'],
  ): void => {
    setSerial(serial + 1);
    setEditing({
      serial: serial + 1,
      trigger,
      initial,
      seed,
      id: initial?.rule?.id ?? newRuleId(),
    });
  };

  const close = (): void => {
    if (editing?.trigger.isConnected === true) {
      editing.trigger.focus();
    }

    setEditing(undefined);
  };

  const change = async (update: Parameters<typeof store.change>[0]): Promise<void> => {
    setPending('change');
    setProblem(undefined);
    try {
      await store.change(update);
    } catch (error) {
      setProblem(visualProblem(error, 'The visual rules could not be saved.'));
    } finally {
      setPending(undefined);
    }
  };

  const reset = async (): Promise<void> => {
    setPending('reset');
    setResetProblem(undefined);
    try {
      await store.change((current) =>
        current.rules.length === 0 && current.disabledPacks.length === 0
          ? current
          : EMPTY_VISUAL_DOCUMENT,
      );
      setResetting(false);
      setEditing(undefined);
      setProblem(undefined);
    } catch (error) {
      setResetProblem(visualProblem(error, 'The visual rules could not be reset.'));
    } finally {
      setPending(undefined);
    }
  };

  return (
    <Stack gap={12}>
      {phase === 'loading' ? (
        <Text as="p" tone="muted">
          Loading visual rules…
        </Text>
      ) : null}
      {phase === 'failed' ? (
        <Notice
          tone="error"
          live="alert"
          actions={
            <Button
              onClick={() => {
                void store.refresh();
              }}
            >
              Retry
            </Button>
          }
        >
          The visual rules are unavailable.
        </Notice>
      ) : null}
      {catalogState.phase === 'failed' ? (
        <Notice
          tone="error"
          actions={
            <Button
              onClick={() => {
                setCatalogSerial(catalogSerial + 1);
              }}
            >
              Retry
            </Button>
          }
        >
          {catalogState.message}
        </Notice>
      ) : null}
      {problem === undefined ? null : (
        <Notice tone="error" live="alert">
          {problem}
        </Notice>
      )}
      <Stack gap={8}>
        <Text as={level} variant="title">
          Rules
        </Text>
        <Text as="p" variant="caption" tone="muted">
          Among rules that match a resource as specifically, the one higher in the list wins. Your
          rules win over the plugins' packs.
        </Text>
        <div className={styles.actions}>
          <Button
            icon="plus"
            variant="primary"
            disabledReason={newRuleBlocked}
            onClick={(event) => {
              begin(event.currentTarget);
            }}
          >
            New rule
          </Button>
          <Button
            disabledReason={pending === undefined ? undefined : 'Working'}
            onClick={() => {
              setResetting(true);
            }}
          >
            Reset visual rules…
          </Button>
        </div>
        {editing === undefined || catalog === undefined ? null : (
          <VisualRuleEditor
            key={editing.serial}
            catalog={catalog}
            engine={engine}
            initial={editing.initial?.rule}
            seed={editing.seed}
            id={editing.id}
            onSave={async (rule) =>
              store.change((current) => withRule(current, rule, editing.initial))
            }
            onClose={close}
          />
        )}
        {document.rules.length === 0 ? (
          <Text tone="muted">No rules</Text>
        ) : (
          <ol aria-label="Your rules" className={styles.list}>
            {document.rules.map((stored, index) => {
              const { rule } = stored;
              const issue = issues.get(index);
              if (rule === undefined) {
                return (
                  <li key={`unreadable-${String(index)}`} className={styles.row}>
                    <Stack gap={4}>
                      <Text variant="title">Unreadable rule</Text>
                      <Text variant="caption" tone="muted">
                        {issue ?? 'This rule cannot be shown. It is skipped.'}
                      </Text>
                    </Stack>
                    <IconButton
                      icon="trash"
                      label={`Delete unreadable rule ${String(index + 1)}`}
                      tone="danger"
                      disabledReason={blocked}
                      onClick={() => {
                        void change((current) => without(current, stored));
                      }}
                    />
                  </li>
                );
              }

              const name = rule.label ?? rule.id;
              return (
                <li key={rule.id} className={styles.row}>
                  <div className={styles.match}>
                    <RuleTile rule={rule} />
                    <Stack gap={4}>
                      <Text variant="title">{name}</Text>
                      <Text
                        variant="caption"
                        tone="muted"
                      >{`${targetWords(rule.target, catalog)}${rule.part === undefined ? '' : ` · each ${rule.part}`}`}</Text>
                      {issue === undefined ? null : (
                        <Text variant="caption" tone="muted">{`Skipped: ${issue}`}</Text>
                      )}
                    </Stack>
                  </div>
                  <div className={styles.actions}>
                    <Toggle
                      checked={rule.enabled !== false}
                      label={`Enable ${name}`}
                      disabledReason={blocked}
                      onCheckedChange={(enabled) => {
                        void change((current) => withRule(current, { ...rule, enabled }, stored));
                      }}
                    />
                    <IconButton
                      icon="pencil"
                      label={`Edit ${name}`}
                      disabledReason={
                        blocked ??
                        (catalog === undefined ? 'Loading what the engine knows' : undefined)
                      }
                      onClick={(event) => {
                        begin(event.currentTarget, stored);
                      }}
                    />
                    <IconButton
                      icon="arrow-up"
                      label={`Move ${name} up`}
                      disabledReason={blocked ?? (index === 0 ? 'First rule' : undefined)}
                      onClick={() => {
                        void change((current) => moved(current, stored, -1, skipped));
                      }}
                    />
                    <IconButton
                      icon="arrow-down"
                      label={`Move ${name} down`}
                      disabledReason={
                        blocked ?? (index === document.rules.length - 1 ? 'Last rule' : undefined)
                      }
                      onClick={() => {
                        void change((current) => moved(current, stored, 1, skipped));
                      }}
                    />
                    <IconButton
                      icon="trash"
                      label={`Delete ${name}`}
                      tone="danger"
                      disabledReason={blocked}
                      onClick={() => {
                        void change((current) => without(current, stored));
                      }}
                    />
                  </div>
                </li>
              );
            })}
          </ol>
        )}
      </Stack>
      <Stack gap={8}>
        <Text as={level} variant="title">
          Rule packs
        </Text>
        {catalog === undefined ? null : catalog.packs.length === 0 ? (
          <Text tone="muted">No rule packs</Text>
        ) : (
          <ul aria-label="Rule packs" className={styles.list}>
            {catalog.packs.map((pack) => {
              const enabled = !document.disabledPacks.includes(pack.id);
              return (
                <li key={pack.id} className={styles.group}>
                  <Disclosure
                    title={pack.id}
                    meta={`${pack.plugin} · ${pack.rules.length === 1 ? '1 rule' : `${String(pack.rules.length)} rules`}`}
                    level={4}
                    aside={
                      <Toggle
                        label={`Enable ${pack.id}`}
                        checked={enabled}
                        disabledReason={blocked}
                        onCheckedChange={(next) => {
                          void change((current) => withPack(current, pack.id, next));
                        }}
                      />
                    }
                  >
                    <Stack gap={8}>
                      {pack.issues.map((issue, at) => (
                        <Notice key={at} tone="warning">
                          {issue.message}
                        </Notice>
                      ))}
                      <ul aria-label={`Rules of ${pack.id}`} className={styles.list}>
                        {pack.rules.map((rule) => (
                          <PackRuleRow
                            key={rule.id}
                            rule={rule}
                            catalog={catalog}
                            disabledReason={newRuleBlocked}
                            onOverride={(trigger) => {
                              begin(trigger, undefined, {
                                target: rule.target,
                                when: rule.when,
                                part: rule.part,
                                style: {
                                  ...(rule.style?.icon === undefined
                                    ? {}
                                    : { icon: rule.style.icon }),
                                  ...(rule.style?.tone === undefined
                                    ? {}
                                    : { tone: rule.style.tone }),
                                },
                              });
                            }}
                          />
                        ))}
                      </ul>
                    </Stack>
                  </Disclosure>
                </li>
              );
            })}
          </ul>
        )}
      </Stack>
      {resetting ? (
        <ConfirmDialog
          title="Reset visual rules?"
          message="This deletes your rules and turns every rule pack back on."
          confirmLabel="Reset"
          tone="danger"
          busy={pending === 'reset'}
          phase={pending === 'reset' ? 'pending' : undefined}
          error={resetProblem}
          onCancel={() => {
            setResetting(false);
          }}
          onConfirm={() => {
            void reset();
          }}
        />
      ) : null}
    </Stack>
  );
}
