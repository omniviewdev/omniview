import {
  Button,
  IconButton,
  KindTile,
  menuTrigger,
  Notice,
  Text,
  useMenu,
  type MenuAction,
  type MenuItem,
} from '@omniviewdev/kit';
import { addressOfKey } from '@omniviewdev/runtime/api';
import { useMemo, useState } from 'react';
import { problemOf, type Changed, type Draft } from './draft';
import type { Drafting } from './drafts';
import { EditForm, Facts, Precedence } from './Editor';
import { isOverridden, type Item } from './items';
import styles from './ResourceVisualsPage.module.css';
import {
  visualProblem,
  type VisualCatalog,
  type VisualEngineClient,
  type VisualPreview,
} from './rules';

// The entry beside the list: what it is called and what can be done to it, its fields, and whose word stands.

export type Actions = {
  readonly begin: (item: Item, field?: keyof Changed) => void;
  readonly change: (item: Item, draft: Draft) => void;
  readonly cancel: (item: Item) => void;
  readonly save: (item: Item, draft: Draft) => Promise<void>;
  /** Takes the person's rules over a pack's away. */
  readonly reset: (item: Item) => Promise<void>;
  readonly enable: (item: Item, enabled: boolean) => Promise<void>;
  readonly move: (item: Item, step: -1 | 1) => Promise<void>;
  readonly remove: (item: Item) => Promise<void>;
};

const typesOf = (answer: VisualPreview | string | undefined) => {
  const types = new Map<string, { readonly provider: string; readonly type: string }>();
  for (const { key } of typeof answer === 'object' ? answer.items : []) {
    const address = key.startsWith('res:') ? addressOfKey(key.slice(4)) : undefined;
    if (address !== undefined && types.size < 3) {
      types.set(address.type, { provider: address.provider, type: address.type });
    }
  }

  return [...types.values()];
};

/** The pack that styles the types of the matches by themselves. */
const typesPack = (
  catalog: VisualCatalog,
  types: ReturnType<typeof typesOf>,
  names: ReadonlyMap<string, string>,
): string =>
  names.get(
    catalog.packs.find(({ types: styled }) =>
      styled.some(
        ({ target }) =>
          target.type === types[0]?.type ||
          (target.type === '*' && target.provider === types[0]?.provider),
      ),
    )?.id ?? '',
  ) ?? 'Types';

export function Detail({
  item,
  drafting,
  catalog,
  engine,
  packs,
  neighbours,
  blocked,
  actions,
  answer,
}: {
  readonly item: Item;
  readonly drafting: Drafting | undefined;
  readonly catalog: VisualCatalog;
  readonly engine: VisualEngineClient;
  readonly packs: ReadonlyMap<string, string>;
  /** Whether a rule of the person's has another above it and under it. */
  readonly neighbours: { readonly above: boolean; readonly below: boolean };
  readonly blocked: string | undefined;
  readonly actions: Actions;
  /** What the engine says of the matches. */
  readonly answer: VisualPreview | string | undefined;
}) {
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const draft = drafting?.draft;
  const types = useMemo(() => typesOf(answer), [answer]);
  const tile = drafting?.tile ?? item.shown;
  const run = async (call: () => Promise<void>): Promise<void> => {
    setBusy(true);
    setProblem(undefined);
    try {
      await call();
    } catch (error) {
      setProblem(visualProblem(error, 'The visual rules could not be saved.'));
    } finally {
      setBusy(false);
    }
  };

  const unreadable = item.kind === 'own' && item.stored.some(({ rule }) => rule === undefined);
  const action = (
    id: string,
    label: string,
    call: () => Promise<void>,
    disabled = false,
  ): MenuAction => ({
    kind: 'action',
    id,
    label,
    disabled,
    onSelect: () => {
      void run(call);
    },
  });
  const more: MenuItem[] =
    item.kind !== 'own' || item.stored.length === 0
      ? []
      : [
          ...(unreadable
            ? []
            : [
                action('enable', item.enabled ? 'Turn off' : 'Turn on', async () =>
                  actions.enable(item, !item.enabled),
                ),
                action('up', 'Move up', async () => actions.move(item, -1), !neighbours.above),
                action('down', 'Move down', async () => actions.move(item, 1), !neighbours.below),
                { kind: 'separator', id: 'end' } as const,
              ]),
          { ...action('delete', 'Delete', async () => actions.remove(item)), destructive: true },
        ];
  const menu = useMenu(more);
  const wrong = draft === undefined ? undefined : problemOf(item, draft);
  const begin = (field?: keyof Changed): void => {
    setProblem(undefined);
    actions.begin(item, field);
  };

  return (
    <div
      className={styles.detail}
      role="region"
      aria-label={item.name}
      data-ov-scroll-region=""
      tabIndex={0}
    >
      <header className={styles.head}>
        <span className={styles.big}>
          <KindTile icon="box" size={32} visual={tile} />
        </span>
        <div className={styles.titles}>
          <Text as="h2" variant="heading">
            {draft !== undefined && item.kind === 'own' && draft.name.trim() !== ''
              ? draft.name
              : item.name}
          </Text>
          <Text variant="caption" tone="muted">
            {item.kind === 'own' ? item.heading : `${item.pack.name}, ${item.heading}`}
          </Text>
        </div>
        <span className={styles.space} />
        {more.length === 0 ? null : (
          <IconButton
            icon="ellipsis"
            label={`Actions for ${item.name}`}
            variant="ghost"
            aria-haspopup="menu"
            {...menuTrigger(menu)}
          />
        )}
        {draft !== undefined ? (
          <>
            <Button
              onClick={() => {
                setProblem(undefined);
                actions.cancel(item);
              }}
            >
              Cancel
            </Button>
            <Button
              variant="primary"
              busy={busy}
              disabledReason={blocked ?? wrong}
              onClick={() => {
                void run(async () => actions.save(item, draft));
              }}
            >
              Save
            </Button>
          </>
        ) : unreadable ? null : item.kind !== 'own' && !isOverridden(item) ? (
          <Button
            variant="primary"
            disabledReason={blocked}
            onClick={() => {
              begin();
            }}
          >
            Override
          </Button>
        ) : (
          <>
            {item.kind === 'own' ? null : (
              <Button
                busy={busy}
                disabledReason={blocked}
                onClick={() => {
                  void run(async () => actions.reset(item));
                }}
              >
                Reset
              </Button>
            )}
            <Button
              disabledReason={blocked}
              onClick={() => {
                begin();
              }}
            >
              Edit
            </Button>
          </>
        )}
      </header>
      {problem === undefined ? null : (
        <Notice tone="error" live="alert">
          {problem}
        </Notice>
      )}
      {item.kind === 'own' && item.issue !== undefined ? (
        <Notice tone="warning">{item.issue}</Notice>
      ) : null}
      {drafting === undefined ? (
        unreadable ? null : (
          <Facts item={item} tile={tile} onReset={begin} />
        )
      ) : (
        <EditForm
          item={item}
          draft={drafting.draft}
          tile={drafting.tile}
          catalog={catalog}
          engine={engine}
          onDraft={(next) => {
            actions.change(item, next);
          }}
          onProblem={setProblem}
        />
      )}
      {unreadable ? null : (
        <Precedence
          item={item}
          tile={tile}
          drafted={draft !== undefined}
          types={types}
          typesName={typesPack(catalog, types, packs)}
        />
      )}
    </div>
  );
}
