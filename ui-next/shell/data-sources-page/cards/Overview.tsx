import { Button, CardGrid, Disclosure, EmptyState, Notice, SearchField, SectionCard, Stack, Text } from '@omniviewdev/kit';
import { useEffect, useRef } from 'react';
import { addressOf, givesOf, hostOf, keyOf, nameOf, problemOf, productName, typeOf, usersOf, type Source } from '../model';
import type { Page } from '../page';
import type { Target } from '../types';
import { ChoiceCard } from '../parts/ChoiceCard';
import { GivesStrip } from '../parts/GivesStrip';
import { ProblemPanel } from '../parts/ProblemPanel';
import { SourceCard } from '../parts/SourceCard';
import { SourceMark } from '../parts/SourceMark';
import { readersOf, UsedBy, type UsedByActions } from '../parts/UsedBy';
import styles from './Cards.module.css';

/** The sources from which a search is offered. */
const SEARCH_FROM = 10;
/** The problems shown in full above the sources; the rest are counted and named. */
const PROBLEMS_SHOWN = 2;

export const healthOf = (page: Page, source: Source) =>
  page.snapshot.health.find((each) => each.pluginId === source.keeper.target.plugin && each.connection === source.keeper.target.connection && each.datasource === source.datasource.id);

export const stoppedNames = (page: Page, source: Source): readonly string[] =>
  (healthOf(page, source)?.stopped ?? []).map((stopped) => nameOf(page.connections.find((each) => each.plugin === stopped.pluginId && each.key === stopped.connection)?.name ?? stopped.connection));

/** A source's problem, or that it has no sign-in, with what to do. */
function Problem({ page, source }: { readonly page: Page; readonly source: Source }) {
  const name = nameOf(source.datasource.name);
  const open = () => {
    page.store.set(() => ({ view: { kind: 'source', key: source.key } }));
  };

  const change = <Button disabledReason={page.busy ? 'Working' : undefined} onClick={() => {
    page.bindSignIn(source);
  }}>Change sign-in</Button>;
  if (page.signInMissing(source)) {
    return <ProblemPanel tone="warning" name={name} title="has no sign-in" actions={change}>{`${productName({ keeper: source.keeper, type: typeOf(source.form, source.datasource) })} needs one, so nothing can be read from it.`}</ProblemPanel>;
  }

  const problem = problemOf(healthOf(page, source), stoppedNames(page, source));
  return problem === undefined ? null : (
    <ProblemPanel name={name} title={problem.title} actions={problem.denied && source.datasource.credentialSlot !== '' ? change : <Button onClick={open}>Open</Button>}>{problem.body}</ProblemPanel>
  );
}

type ActionsFor = (provider: Target, datasource: string) => UsedByActions;

/** Plugins that serve signals on their own connections and take no datasource: what their connections give, and who reads them. */
function Native({ page, actionsFor }: { readonly page: Page; readonly actionsFor: ActionsFor }) {
  const native = page.snapshot.providers.flatMap((provider) => {
    const kept = [...page.snapshot.kept.values()].filter((each) => each.keeper.provider.pluginId === provider.pluginId);
    const own = page.connections.filter((each) => each.plugin === provider.pluginId);
    return own.length === 0 || kept.length === 0 || kept.some((each) => each.kind !== 'none') ? [] : [{ provider, own, kept }];
  });
  if (native.length === 0) {
    return null;
  }

  return (
    <SectionCard title="Comes with your connections" meta="Nothing to set up">
      {native.map(({ provider, own, kept }) => {
        const gives = givesOf(kept.flatMap((each) => page.snapshot.routes.get(keyOf(each.keeper.target))?.signals ?? []).map((signal) => signal.kind));
        return (
          <div key={provider.pluginId} className={styles.native}>
            <div className={styles.nativeHead}>
              <strong data-ov-clip="">{nameOf(provider.name)}</strong>
              <Text variant="caption" tone="muted">{`${String(own.length)} ${own.length === 1 ? 'connection' : 'connections'}`}</Text>
              <span className={styles.end}><GivesStrip gives={gives} /></span>
            </div>
            {kept.filter((each) => readersOf(page.snapshot, page.connections, each.keeper.target).length > 0).map((each) => (
              <Disclosure key={keyOf(each.keeper.target)} title={`Who reads ${each.keeper.name}`} level={4}>
                <UsedBy snapshot={page.snapshot} provider={each.keeper.target} datasource="" connections={page.connections} busy={page.busy} refused={page.refused} actions={actionsFor(each.keeper.target, '')} />
              </Disclosure>
            ))}
          </div>
        );
      })}
    </SectionCard>
  );
}

/** The sources as cards: what needs a person first, then each source, what comes with the connections, and what can be added. */
export function Overview({ page, actionsFor, onAdd, late }: { readonly page: Page; readonly actionsFor: ActionsFor; readonly onAdd: (product?: string) => void; /** The host has had long enough, and some of the sources are not read. */ readonly late: boolean }) {
  const { snapshot, state, store, sources, products } = page;
  // The card of the source that was open gets the focus back.
  const list = useRef<HTMLUListElement>(null);
  const from = state.view.kind === 'overview' ? state.view.from : undefined;
  useEffect(() => {
    if (from !== undefined) {
      const cards = list.current?.querySelectorAll<HTMLElement>('li[data-source] > button');
      const at = sources.findIndex((source) => source.key === from);
      ([...(cards ?? [])].find((card) => card.parentElement?.dataset.source === from) ?? cards?.[Math.max(0, at)])?.focus();
    }
    // Once, as the sources are shown.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const kept = [...snapshot.kept.values()];
  const dropped = kept.reduce((count, each) => count + each.droppedValues, 0);
  const unread = kept.find((each) => each.unread !== undefined);
  const needle = state.search.trim().toLocaleLowerCase();
  const rank = (source: Source) => (page.standing(source).role === 'error' ? 0 : page.standing(source).role === 'attention' ? 1 : 2);
  const shown = sources
    .filter((source) => needle === '' || `${source.datasource.name}\n${addressOf(source.form, source.datasource)}\n${productName({ keeper: source.keeper, type: typeOf(source.form, source.datasource) })}\n${page.usersOf(source).join('\n')}`.toLocaleLowerCase().includes(needle))
    .map((source) => ({ source, rank: rank(source) }))
    .sort((a, b) => a.rank - b.rank)
    .map(({ source }) => source);
  const draft = state.draft;
  const drafted = products.find((product) => product.key === draft?.product);
  const loading = kept.some((each) => each.kind === 'loading');
  const off = snapshot.idle.length === 0 ? undefined : `${snapshot.idle.join(' and ')} ${snapshot.idle.length === 1 ? 'is' : 'are'} not running`;
  // A plugin that does not run cannot say whether it keeps any source.
  const offHint = `Any sources ${snapshot.idle.length === 1 ? 'it keeps come back when it runs' : 'they keep come back when they run'}.`;
  const troubled = sources.filter((source) => page.signInMissing(source) || healthOf(page, source)?.since !== 0 && healthOf(page, source) !== undefined);
  const unshown = troubled.slice(PROBLEMS_SHOWN);
  const plugins = page.openPlugins === undefined ? undefined : <Button onClick={page.openPlugins}>Open Plugins</Button>;
  const cards = (
    <CardGrid
      label="Add a source"
      items={products}
      getKey={(product) => product.key}
      renderCard={(product) => (
        <ChoiceCard
          title={productName(product)}
          note={product.type === undefined ? undefined : nameOf(product.keeper.provider.name)}
          description={product.type === undefined ? undefined : nameOf(product.type.description)}
          icon={page.iconOf(product)}
          gives={givesOf(product.type?.kinds ?? [])}
          onSelect={() => {
            onAdd(product.key);
          }}
        />
      )}
    />
  );

  return (
    <Stack gap={16}>
      {draft === undefined || drafted === undefined ? null : (
        <div className={styles.draft} role="group" aria-label="Not saved yet">
          <SourceMark icon={page.iconOf(drafted)} size={24} />
          <span className={styles.draftName} data-ov-clip="">
            <strong><bdi>{nameOf(draft.name) || productName(drafted)}</bdi></strong> is not saved yet
          </span>
          <span className={styles.end}>
            <Button variant="ghost" onClick={() => {
              store.set(() => ({ draft: undefined }));
            }}>Discard</Button>
            <Button onClick={() => {
              onAdd();
            }}>Continue</Button>
          </span>
        </div>
      )}
      {troubled.slice(0, PROBLEMS_SHOWN).map((source) => <Problem key={source.key} page={page} source={source} />)}
      {unshown.length === 0 ? null : (
        <div>
          <Button variant="ghost" onClick={() => {
            store.set(() => ({ view: { kind: 'source', key: unshown[0].key } }));
          }}>{`${String(unshown.length)} more ${unshown.length === 1 ? 'source needs' : 'sources need'} you: ${unshown.map((source) => nameOf(source.datasource.name)).join(', ')}`}</Button>
        </div>
      )}
      {late && loading ? <ProblemPanel tone="warning" title="Some sources are not read yet" actions={<Button onClick={page.reload}>Try again</Button>}>A plugin has not answered.</ProblemPanel> : null}
      {off === undefined || sources.length === 0 ? null : <ProblemPanel tone="warning" title={off} actions={plugins}>{offHint}</ProblemPanel>}
      {unread === undefined ? null : (
        <ProblemPanel name={`${nameOf(unread.keeper.provider.name)} \u00b7 ${unread.keeper.name}`} title="could not be read" actions={<Button disabledReason={page.busy ? 'Working' : undefined} onClick={page.reload}>Try again</Button>}>
          {unread.unread}
        </ProblemPanel>
      )}
      {dropped === 0 ? null : <Notice tone="warning">{`${String(dropped)} values were left out for reading as secrets.`}</Notice>}
      {page.refused === undefined ? null : <Notice tone="error" live="alert">{page.refused}</Notice>}
      {sources.length < SEARCH_FROM ? null : (
        <SearchField label="Search sources" placeholder="Name, address or product" value={state.search} count={needle === '' ? undefined : `${String(shown.length)} of ${String(sources.length)}`} onValueChange={(search) => {
          store.set(() => ({ search }));
        }} />
      )}
      {needle !== '' && sources.length >= SEARCH_FROM && shown.length === 0 ? <Text as="p" tone="muted">{`No source matches \u201c${nameOf(state.search.trim())}\u201d.`}</Text> : null}
      {sources.length === 0 ? null : (
        <ul ref={list} className={styles.grid} aria-label="Sources">
          {shown.map((source) => {
            const type = typeOf(source.form, source.datasource);
            const claimed = [...snapshot.routes.values()].flatMap((routes) => routes.signals).filter((signal) => signal.source.datasourceUid === source.datasource.id).map((signal) => signal.kind);
            return (
              <li key={source.key} data-source={source.key}>
                <SourceCard
                  name={nameOf(source.datasource.name)}
                  address={nameOf(hostOf(addressOf(source.form, source.datasource)))}
                  icon={page.iconOf(source)}
                  standing={page.standing(source)}
                  gives={givesOf(type?.kinds ?? claimed)}
                  users={usersOf(page.usersOf(source))}
                  onOpen={() => {
                    store.set(() => ({ view: { kind: 'source', key: source.key } }));
                  }}
                />
              </li>
            );
          })}
        </ul>
      )}
      {sources.length > 0 || loading ? null : off !== undefined && products.length === 0 ? (
        <EmptyState icon="puzzle" title="Your sources cannot be listed" hint={`${off}. ${offHint}`} action={page.openPlugins === undefined ? undefined : { label: 'Open Plugins', onSelect: page.openPlugins }} />
      ) : products.length > 0 ? (
        <Stack gap={4}>
          <Text as="h2" variant="title">Connect your first source</Text>
          <Text as="p" tone="muted">Your connections show what is happening now. A source adds the history that they do not keep.</Text>
        </Stack>
      ) : unread === undefined ? <EmptyState icon="cable" title="No data sources to set up" hint="No connection of a plugin takes one." /> : null}
      {sources.length === 0 && products.length > 0 ? cards : null}
      <Native page={page} actionsFor={actionsFor} />
      {sources.length > 0 && products.length > 0 ? (
        <Stack gap={8}>
          <Text as="h2" variant="title">Add a source</Text>
          {cards}
        </Stack>
      ) : null}
    </Stack>
  );
}
