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
import { useLayoutEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import { changesOf, draftOf, problemOf, type Changed, type Draft } from './draft';
import type { Drafting, Standing } from './drafts';
import { EditForm, Facts, Precedence } from './Editor';
import { useFocusPlace } from './focus';
import { isBare, isOn, isOverridden, seenOf, type Item } from './items';
import styles from './ResourceVisualsPage.module.css';
import { tellProblem, type VisualCatalog, type VisualPreview } from './rules';
import { Question } from '../../../shell/Question';

// The entry beside the list: what it is called and what can be done to it, its fields, and whose word stands.

export type Actions = {
  readonly begin: (item: Item, field?: keyof Changed) => void;
  readonly change: (item: Item, draft: Draft) => void;
  readonly image: (item: Item, file: File) => void;
  readonly cancel: (item: Item) => void;
  readonly save: (item: Item) => void;
  /** Goes on with a draft whose entry another window changed or deleted. */
  readonly keep: (item: Item) => void;
  /** Takes what the person has over a pack away. */
  readonly reset: (item: Item) => Promise<void>;
  readonly enable: (item: Item, enabled: boolean) => Promise<void>;
  readonly move: (item: Item, step: -1 | 1) => Promise<void>;
  readonly remove: (item: Item) => Promise<void>;
};

const WORDS: Readonly<Record<keyof Changed, string>> = {
  visual: 'Visual',
  tone: 'Color',
  identity: 'Spoken as',
  conditions: 'Conditions',
  parts: 'On',
  propagate: 'Owned objects',
};

/** What a reset takes away that is worth a question: a picture of the person's own, or more than one thing. */
function lostBy(item: Item): readonly string[] {
  const draft = draftOf(item);
  const lost = Object.entries(changesOf(item, draft)).flatMap(([field, changed]) =>
    changed ? [WORDS[field as keyof Changed]] : [],
  );
  return lost.length > 1 || draft.style.asset !== undefined ? lost : [];
}

const SAID: Readonly<Record<Exclude<Standing, 'same'>, string>> = {
  changed: 'This rule was changed in another window.',
  gone: 'This rule was deleted in another window.',
  lost: 'This rule is no longer in its pack.',
  joined: 'This rule is one with its other parts again.',
};

/** The second press of a double click is of what stood there before. */
const once =
  (call: () => void) =>
  (event: MouseEvent): void => {
    if (event.detail < 2) {
      call();
    }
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
  standing,
  there,
  alone,
  catalog,
  packs,
  neighbours,
  blocked,
  actions,
  answer,
}: {
  readonly item: Item;
  readonly drafting: Drafting | undefined;
  /** What became of the entry since the draft began. */
  readonly standing: Standing;
  /** The entry is there, and not for its draft alone. */
  readonly there: boolean;
  /** It stands in the list's place. */
  readonly alone: boolean;
  readonly catalog: VisualCatalog;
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
  const [asking, setAsking] = useState<readonly string[]>();
  const root = useRef<HTMLDivElement>(null);
  const commands = useFocusPlace<HTMLSpanElement>(
    'commands',
    '[data-ov-variant="primary"]',
    'button',
  );
  const form = useFocusPlace<HTMLDivElement>(
    'form',
    'input:not([type="file"]), [role="radio"][tabindex="0"], button',
  );
  // The list went, and the pressed row with it.
  useLayoutEffect(() => {
    if (alone && document.activeElement === document.body) {
      root.current?.focus();
    }
  }, [alone, root]);
  const draft = drafting?.draft;
  const types = useMemo(() => typesOf(answer), [answer]);
  const tile = drafting?.tile ?? item.shown;
  const run = async (call: () => Promise<void>): Promise<void> => {
    setBusy(true);
    setProblem(undefined);
    try {
      await call();
    } catch (error) {
      tellProblem(error, 'The visual rules could not be saved.', setProblem);
    } finally {
      setBusy(false);
    }
  };

  const bare = isBare(item);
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
  const seen = seenOf(item);
  const has =
    item.kind === 'own'
      ? seen.rules.length + seen.changes.length > 0 || seen.type !== undefined
      : isOverridden(item);
  const reset = async (): Promise<void> => {
    const lost = lostBy(item);
    if (lost.length > 0) {
      setAsking(lost);
    } else {
      await actions.reset(item);
    }
  };
  const turn = action('enable', isOn(item) ? 'Turn off' : 'Turn on', async () =>
    actions.enable(item, !isOn(item)),
  );
  // What the engine leaves out is not turned on by a switch.
  const canTurn = item.kind === 'rule' && item.issue === undefined;
  const end = { kind: 'separator', id: 'end' } as const;
  const saving = drafting?.busy === 'saving';
  const more: MenuItem[] =
    !has || saving || !there
      ? []
      : item.kind === 'own'
        ? [
            ...(bare
              ? []
              : [
                  turn,
                  action('up', 'Move up', async () => actions.move(item, -1), !neighbours.above),
                  action('down', 'Move down', async () => actions.move(item, 1), !neighbours.below),
                  end,
                ]),
            { ...action('delete', 'Delete', async () => actions.remove(item)), destructive: true },
          ]
        : [
            ...(canTurn ? [turn] : []),
            // While it is changed, each field goes back by itself.
            ...(draft === undefined
              ? [
                  ...(canTurn ? [end] : []),
                  { ...action('reset', 'Reset…', reset), destructive: true },
                ]
              : []),
          ];
  const menu = useMenu(more);
  const wrong =
    draft === undefined
      ? undefined
      : standing !== 'same'
        ? SAID[standing]
        : drafting?.busy === 'uploading'
          ? 'Adding the image'
          : (problemOf(item, draft) ??
            (drafting?.touched === true ? undefined : 'Nothing changed'));
  const begin = (field?: keyof Changed): void => {
    setProblem(undefined);
    actions.begin(item, field);
  };

  return (
    <div
      ref={root}
      className={styles.detail}
      data-ov-scrolls="pane"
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
        <span ref={commands} className={styles.commands} data-visual-commands="">
          {drafting !== undefined ? (
            <>
              <Button
                key="cancel"
                disabledReason={saving ? 'Saving' : undefined}
                onClick={() => {
                  setProblem(undefined);
                  actions.cancel(item);
                }}
              >
                Cancel
              </Button>
              <Button
                key="save"
                variant="primary"
                busy={saving}
                disabledReason={blocked ?? wrong}
                onClick={once(() => {
                  actions.save(item);
                })}
              >
                Save
              </Button>
            </>
          ) : bare ? null : has ? (
            <Button key="edit" busy={busy} disabledReason={blocked} onClick={once(begin)}>
              Edit
            </Button>
          ) : (
            <Button
              key="override"
              variant="primary"
              busy={busy}
              disabledReason={blocked}
              onClick={once(begin)}
            >
              Override
            </Button>
          )}
          {more.length === 0 ? null : (
            <IconButton
              key="more"
              icon="ellipsis"
              label={`Actions for ${item.name}`}
              variant="ghost"
              aria-haspopup="menu"
              {...menuTrigger(menu)}
            />
          )}
        </span>
      </header>
      {standing === 'same' ? null : (
        <Notice
          tone="warning"
          live="alert"
          actions={
            standing === 'lost' || (standing === 'joined' && !there) ? undefined : (
              <Button
                onClick={() => {
                  actions.keep(item);
                }}
              >
                Keep mine
              </Button>
            )
          }
        >
          {SAID[standing]}
        </Notice>
      )}
      {[problem, standing === 'same' ? drafting?.problem : undefined].map((message, at) =>
        message === undefined ? null : (
          <Notice key={at} tone="error" live="alert">
            {message}
          </Notice>
        ),
      )}
      {item.kind !== 'type' && item.issue !== undefined ? (
        <Notice tone="warning">{item.issue}</Notice>
      ) : null}
      {drafting === undefined ? (
        bare ? null : (
          <Facts item={item} tile={tile} onReset={begin} />
        )
      ) : (
        <div ref={form} className={styles.form} inert={saving}>
          <EditForm
            item={item}
            draft={drafting.draft}
            tile={drafting.tile}
            catalog={catalog}
            uploading={drafting.busy === 'uploading'}
            onDraft={(next) => {
              actions.change(item, next);
            }}
            onImage={(file) => {
              actions.image(item, file);
            }}
          />
        </div>
      )}
      {bare ? null : (
        <Precedence
          item={item}
          tile={tile}
          drafted={draft !== undefined}
          types={types}
          typesName={typesPack(catalog, types, packs)}
        />
      )}
      {asking === undefined ? null : (
        <Question
          of="visuals"
          title={`Reset ${item.name}?`}
          message={`This deletes your changes: ${asking.join(', ')}.`}
          confirmLabel="Reset"
          tone="danger"
          onCancel={() => {
            setAsking(undefined);
          }}
          onConfirm={() => {
            setAsking(undefined);
            void run(async () => actions.reset(item));
          }}
        />
      )}
    </div>
  );
}
