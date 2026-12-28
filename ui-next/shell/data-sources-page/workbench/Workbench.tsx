import { Button, RovingGroup, SearchField, Stack, Text } from '@omniviewdev/kit';
import { useEffect, useRef, type ReactNode } from 'react';
import { Native, nativeOf } from '../cards/Overview';
import { SourceView } from '../cards/SourceView';
import { unsaved } from '../edits';
import {
  addressOf,
  makerOf,
  nameOf,
  productName,
  typeOf,
  usersOf,
  type Product,
  type Source,
} from '../model';
import type { Page } from '../page';
import { takeFocus } from '../parts/focus';
import { FoundRest, FoundView, placeOf, saysFound, titleOf, useFirst } from '../parts/Found';
import { Notices } from '../parts/Notices';
import { Scroller } from '../parts/Scroller';
import { useNarrow } from '../parts/narrow';
import { SourceMark } from '../parts/SourceMark';
import type { UsedByActions } from '../parts/UsedBy';
import { forgetSecrets } from '../state';
import type { Datasource, Target } from '../types';
import { Setup } from './Setup';
import styles from './Workbench.module.css';

/** The sources from which a search is offered. */
const SEARCH_FROM = 10;
type Props = {
  readonly page: Page;
  readonly actionsFor: (provider: Target, datasource: string) => UsedByActions;
  readonly onAdd: (product?: string) => void;
  readonly onSaved: (made: Datasource, product: Product) => void;
  readonly late: boolean;
};

/** The sources as a list on the left and the one chosen beside it, changed in place; a new source is a row of the list from its first step. */
export function Workbench({ page, actionsFor, onAdd, onSaved, late }: Props) {
  const { state, store, sources } = page;
  const { view, draft, edits } = state;
  const { ref, narrow } = useNarrow();
  const adding = view.kind === 'wizard' && draft !== undefined;
  const drafted = page.products.find((each) => each.key === draft?.product);
  const native = view.kind === 'native' ? view.plugin : undefined;
  const offer =
    view.kind === 'found' ? page.found.find((each) => each.key === view.key) : undefined;
  const source =
    adding || native !== undefined || offer !== undefined
      ? undefined
      : sources.find((each) => each.key === page.selected);
  // A thing was chosen, so a narrow page shows it; else it shows the list.
  const chosen = view.kind !== 'overview' && (view.kind !== 'found' || offer !== undefined);

  // The row that is named gets the focus once it is there: of a source just saved, beside one deleted, or of the one that was left.
  const list = useRef<HTMLDivElement>(null);
  const from = view.kind === 'overview' ? view.from : undefined;
  const given = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (from === undefined) {
      given.current = undefined;
      return;
    }

    const row = [...(list.current?.querySelectorAll<HTMLElement>('[data-row]') ?? [])].find(
      (each) => each.dataset.row === from,
    );
    if (given.current !== from && row !== undefined) {
      given.current = from;
      takeFocus(row);
    }
  });

  const needle = state.search.trim().toLocaleLowerCase();
  const shown = page.ordered.filter(
    (each) =>
      needle === '' ||
      `${each.datasource.name}\n${addressOf(each.form, each.datasource)}\n${productName({ keeper: each.keeper, type: typeOf(each.form, each.datasource) })}\n${page.usersOf(each).join('\n')}`
        .toLocaleLowerCase()
        .includes(needle),
  );
  const troubled = (each: Source): boolean => {
    const { role } = page.standing(each);
    return role === 'error' || role === 'attention';
  };

  const row = (
    key: string,
    open: () => void,
    mark: ReactNode,
    name: string,
    note: string,
    current: boolean,
    maker?: string,
    whole = false,
  ) => (
    <button
      key={key}
      type="button"
      data-row={key}
      className={styles.row}
      aria-current={current ? 'true' : undefined}
      onClick={() => {
        // Leaving the steps forgets a typed secret, as it does in the other layout.
        if (adding) {
          forgetSecrets(store);
        }

        open();
      }}
    >
      {mark}
      <span className={styles.words}>
        <strong data-ov-clip="">
          <bdi>{name}</bdi>
        </strong>
        <small className={whole ? styles.whole : undefined} data-ov-clip={whole ? undefined : ''}>
          {note}
        </small>
        {maker === undefined ? null : <small data-ov-clip="">{maker}</small>}
      </span>
    </button>
  );

  const sourceRow = (each: Source) => {
    const standing = page.standing(each);
    const users = page.usersOf(each);
    const bad = standing.role === 'error' || standing.role === 'attention';
    const note = unsaved(each, edits.get(each.key))
      ? 'Changes not saved'
      : standing.role === 'healthy' && users.length > 0
        ? usersOf(users)
        : standing.word;
    return row(
      each.key,
      () => {
        store.set(() => ({ view: { kind: 'source', key: each.key } }));
      },
      <SourceMark icon={page.iconOf(each)} status={bad ? standing.role : undefined} size={24} />,
      nameOf(each.datasource.name),
      note,
      source?.key === each.key,
      makerOf(each),
    );
  };

  const groups = [
    { title: 'Needs you', rows: shown.filter(troubled) },
    { title: 'Sources', rows: shown.filter((each) => !troubled(each)) },
  ].filter((group) => group.rows.length > 0);
  const own = nativeOf(page);
  const first = useFirst(page.found);

  return (
    <div ref={ref} className={styles.split}>
      {narrow === undefined || (narrow && chosen) ? null : (
        <div ref={list} className={narrow ? styles.only : styles.list}>
          {sources.length < SEARCH_FROM ? null : (
            <div className={styles.search}>
              <SearchField
                label="Search sources"
                value={state.search}
                count={
                  needle === '' ? undefined : `${String(shown.length)} of ${String(sources.length)}`
                }
                onValueChange={(search) => {
                  store.set(() => ({ search }));
                }}
              />
            </div>
          )}
          <Scroller store={store} at="list" className={styles.rows}>
            <RovingGroup label="Sources" kind="column" role="toolbar" align="stretch">
              {draft === undefined
                ? null
                : row(
                    'new',
                    () => {
                      onAdd();
                    },
                    drafted === undefined ? null : (
                      <SourceMark icon={page.iconOf(drafted)} size={24} />
                    ),
                    drafted === undefined ? 'New source' : nameOf(draft.name),
                    'Not saved yet',
                    adding,
                    drafted === undefined ? undefined : makerOf(drafted),
                  )}
              {groups.map((group) => [
                <h3 key={group.title} className={styles.group}>
                  {group.title}
                  <span>{group.rows.length}</span>
                </h3>,
                ...group.rows.map(sourceRow),
              ])}
              {needle !== '' && shown.length === 0 ? (
                <Text
                  as="p"
                  tone="muted"
                >{`No source matches \u201c${nameOf(state.search.trim())}\u201d.`}</Text>
              ) : null}
              {own.length === 0 ? null : (
                <h3 className={styles.group}>Comes with your connections</h3>
              )}
              {own.map(({ provider, own: connections }) =>
                row(
                  `own-${provider.pluginId}`,
                  () => {
                    store.set(() => ({ view: { kind: 'native', plugin: provider.pluginId } }));
                  },
                  null,
                  nameOf(provider.name),
                  `${String(connections.length)} ${connections.length === 1 ? 'connection' : 'connections'}`,
                  native === provider.pluginId,
                ),
              )}
              {!saysFound(page) ? null : (
                <h3 className={styles.group}>
                  Found in your connections<span>{page.found.length}</span>
                </h3>
              )}
              {first.shown.map((each) =>
                row(
                  `found-${each.key}`,
                  () => {
                    store.set(() => ({ view: { kind: 'found', key: each.key } }));
                  },
                  <SourceMark icon={page.iconOf(each.product)} size={24} />,
                  titleOf(each),
                  placeOf(each),
                  offer?.key === each.key,
                  makerOf(each.product),
                  true,
                ),
              )}
              {first.rest}
              <FoundRest page={page} />
            </RovingGroup>
          </Scroller>
        </div>
      )}
      {narrow === undefined || (narrow && !chosen) ? null : (
        <div className={styles.detail}>
          {narrow && (adding || native !== undefined) ? (
            <div className={styles.back}>
              <Button
                variant="ghost"
                icon="arrow-left"
                onClick={() => {
                  forgetSecrets(store);
                  store.set(() => ({
                    view: { kind: 'overview', from: adding ? 'new' : `own-${native ?? ''}` },
                  }));
                }}
              >
                Sources
              </Button>
            </div>
          ) : null}
          {adding ? (
            <Setup page={page} onSaved={onSaved} />
          ) : offer !== undefined ? (
            <Scroller store={store} at={`found:${offer.key}`} className={styles.body}>
              <FoundView page={page} found={offer} />
            </Scroller>
          ) : (
            <Scroller
              store={store}
              at={source === undefined ? `native:${native ?? ''}` : `source:${source.key}`}
              className={styles.body}
            >
              <Stack gap={12}>
                <Notices page={page} late={late} />
                {source === undefined && page.refused !== undefined ? (
                  <Text tone="muted">{page.refused}</Text>
                ) : null}
                {native === undefined ? null : (
                  <Native page={page} actionsFor={actionsFor} only={native} />
                )}
                {source === undefined ? null : (
                  <SourceView
                    key={source.key}
                    page={page}
                    source={source}
                    actions={actionsFor(source.keeper.target, source.datasource.id)}
                    takes={narrow}
                    keeps
                  />
                )}
              </Stack>
            </Scroller>
          )}
        </div>
      )}
    </div>
  );
}
