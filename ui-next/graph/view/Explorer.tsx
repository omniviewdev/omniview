import { Button, Disclosure, Field, FilterList, ListRows, Notice, ResourceGlyph, SearchField, Select, Status, Text, Toggle, type FilterListGroup } from '@omniviewdev/kit';
import { resourceVisualKey, typeVisualKey } from '@omniviewdev/runtime/ui/v1';
import type { ResourceAddress } from '@omniviewdev/runtime/models';
import type { Choice } from '../core/types';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { finderNotesOf, foundWordsOf, olderDetailsLine, problemLine, recordedKinds, recordedOf, withoutAccess, type Say } from '../core/present';
import { addressKeyOf } from '../route';
import { CONNECTION, FILTERS, FINDER, LANDMARK, RECORDED, relationshipTitle, typeStateWord } from '../words';
import { Catalogue } from './Catalogue';
import { ChangesPane, CompareCounts } from './Compare';
import styles from './Page.module.css';

// The pane to find and filter: the connection, a resource by name within a kind, what the graph shows, and what is recorded. It draws what the model says; a choice is a call on the model.

type PaneProps = { readonly model: GraphModel; readonly state: GraphSnapshot };

const choiceValue = (choice: Pick<Choice, 'plugin' | 'key'>): string => JSON.stringify([choice.plugin, choice.key]);

/** The connections to choose from: those that record history and are connected, and the one the page is about whatever its state, so that a select is never blank for the connection it shows. */
function optionsOf(state: GraphSnapshot): { readonly value: string; readonly options: ReadonlyArray<{ readonly value: string; readonly label: string }> } {
  if (state.connections.kind !== 'ready') {
    return { value: '', options: [] };
  }

  const { choices, current } = state.connections;
  const open = choices.filter((choice) => choice.recorded && choice.connected);
  const listed = current === undefined || open.some((choice) => choice.plugin === current.plugin && choice.key === current.key) ? open : [current, ...open];
  return { value: current === undefined ? '' : choiceValue(current), options: listed.map((choice) => ({ value: choiceValue(choice), label: choice.name })) };
}

/**
 * What the host does with the connection, in a word: it follows from the access and from what the host does with each kind, and says nothing while the access is still being read or has failed. It says "Recording" only of a connection whose kinds
 * are all recorded, and how many of them are when some are not.
 */
function RecordingStatus({ state }: { readonly state: GraphSnapshot }) {
  const { access } = state;
  switch (access.kind) {
    case 'ready': {
      const { recorded, meant } = recordedKinds(access.recording);
      if (recorded === meant) {
        return <Status role="running">{CONNECTION.recording}</Status>;
      }

      return recorded === 0 ? <Status role="progress">{CONNECTION.starting}</Status> : <Status role="running">{CONNECTION.recordingSome(recorded, meant)}</Status>;
    }

    case 'starting':
      return <Status role="progress">{CONNECTION.starting}</Status>;
    case 'unrecordable':
      return <Status role="stopped">{withoutAccess(access.recording) ? CONNECTION.withoutAccess : CONNECTION.unrecordable}</Status>;
    case 'not-connected':
      return <Status role="stopped">{CONNECTION.waiting}</Status>;
    case 'off':
      return <Status role="stopped">{CONNECTION.notRecording}</Status>;
    case 'loading':
    case 'choose':
    case 'none':
    case 'failed':
    case 'unavailable':
      return null;
  }
}

function Connection({ model, state }: PaneProps) {
  const { value, options } = optionsOf(state);
  return (
    <>
      <Select
        label={CONNECTION.label}
        value={value}
        options={options}
        placeholder={CONNECTION.placeholder}
        width="fill"
        disabledReason={options.length === 0 ? CONNECTION.none : undefined}
        onValueChange={(chosen) => {
          const parsed: unknown = JSON.parse(chosen);
          if (Array.isArray(parsed) && typeof parsed[0] === 'string' && typeof parsed[1] === 'string') {
            model.chooseConnection(parsed[0], parsed[1]);
          }
        }}
      />
      <RecordingStatus state={state} />
    </>
  );
}

const placeOf = (address: ResourceAddress): string => address.scope.map((entry) => entry.value).join(' / ');

type FinderProps = PaneProps & { readonly say: Say };

/** What is left of the list: the button for the next page, or what became of asking for it. */
function More({ model, state }: PaneProps) {
  const { results } = state.finder;
  if (results.kind !== 'ready') {
    return null;
  }

  const { more } = results;
  switch (more.kind) {
    case 'end':
      return null;
    case 'limit':
      return <p className={styles.note}>{FINDER.limit}</p>;
    case 'looking':
      return <Status role="progress">{FINDER.looking(more.pages)}</Status>;
    case 'reading':
      return <Status role="progress">{FINDER.reading}</Status>;
    case 'failed':
      return (
        <Notice
          tone="error"
          title={FINDER.moreFailed}
          actions={
            <Button
              size="row"
              onClick={() => {
                model.retry('finder');
              }}
            >
              {FINDER.retry}
            </Button>
          }
        >
          {problemLine(more.problem)}
        </Notice>
      );
    case 'available':
      return (
        <Button
          size="row"
          onClick={() => {
            model.findMore();
          }}
        >
          {results.scanCut ? FINDER.keepLooking : FINDER.showMore}
        </Button>
      );
  }
}

function Results({ model, state, say }: FinderProps) {
  const { results } = state.finder;
  const centre = state.request.resource === undefined ? '' : addressKeyOf(state.request.resource);
  switch (results.kind) {
    case 'idle':
      return null;
    case 'loading':
      return <Status role="progress">{FINDER.reading}</Status>;
    case 'failed':
      return (
        <Notice
          tone="error"
          title={FINDER.failed}
          actions={
            <Button
              size="row"
              onClick={() => {
                model.retry('finder');
              }}
            >
              {FINDER.retry}
            </Button>
          }
        >
          {problemLine(results.problem)}
        </Notice>
      );
    case 'ready':
      return (
        <>
          {finderNotesOf(results, say, state.request.at).map((note) => (
            <Notice key={note.id} tone={note.tone}>
              {note.message}
            </Notice>
          ))}
          {results.found.length === 0 ? (
            results.more.kind === 'end' ? (
              <p className={styles.note}>{state.request.at === undefined ? FINDER.none : FINDER.noneAt(say.moment(state.request.at))}</p>
            ) : null
          ) : (
            <ListRows
              label={FINDER.results}
              rows={results.found.map((found) => {
                const words = foundWordsOf(found, placeOf(found.address), say);
                return {
                  id: found.addressKey,
                  title: found.address.id,
                  detail: words.detail,
                  meta: words.meta,
                  tip: words.tip,
                  icon: <ResourceGlyph visual={resourceVisualKey(found.addressKey)} type={typeVisualKey(found.address.provider, found.address.type)} fallback="box" size={16} />,
                  selected: found.addressKey === centre,
                  onActivate: () => {
                    model.openFound(found);
                  },
                };
              })}
            />
          )}
          <More model={model} state={state} />
        </>
      );
  }
}

function Finder({ model, state, say }: FinderProps) {
  const { finder } = state;
  return (
    <section className={styles.section} aria-label={FINDER.name}>
      {finder.types.length === 0 ? (
        <p className={styles.note}>{FINDER.noKinds}</p>
      ) : (
        <>
          <Select label={FINDER.kind} value={finder.type ?? ''} options={finder.types.map((type) => ({ value: type.id, label: type.label }))} placeholder={FINDER.kindPlaceholder} width="fill" onValueChange={model.setFinderType} />
          {finder.type === undefined ? (
            <p className={styles.note}>{FINDER.chooseKind}</p>
          ) : (
            <>
              <div className={styles.field}>
                <SearchField label={FINDER.name} value={finder.text} onValueChange={model.setFinderText} />
              </div>
              <Field label={FINDER.includeRemoved} layout="row">
                <Toggle checked={finder.includeRemoved} onCheckedChange={model.setFinderRemoved} />
              </Field>
              <Results model={model} state={state} say={say} />
            </>
          )}
        </>
      )}
      <p className={styles.note}>{FINDER.help(state.request.at !== undefined, finder.includeRemoved)}</p>
    </section>
  );
}

function Filters({ model, state }: PaneProps) {
  const { scene, access } = state;
  if (scene === undefined || access.kind !== 'ready') {
    return null;
  }

  const groups: readonly FilterListGroup[] = [
    { id: 'kinds', label: FILTERS.kinds, items: scene.kindFacets.map((facet) => ({ id: facet.id, label: facet.label, checked: facet.checked, count: facet.count, visual: facet.visual })) },
    {
      id: 'relationships',
      label: FILTERS.relationships,
      items: [
        ...scene.relationshipFacets.map((facet) => ({ id: facet.id, label: facet.label, checked: facet.checked, count: facet.count })),
        ...access.recording.unrecordedRelationships.map((type) => ({ id: `unrecorded:${type}`, label: relationshipTitle(type), checked: false, note: FILTERS.notRecordedYet, disabledReason: FILTERS.notRecordedReason })),
      ],
    },
  ];
  return (
    <Disclosure title={FILTERS.show} defaultOpen>
      <div className={styles.section}>
        <FilterList
          label={FILTERS.label}
          groups={groups}
          onChange={(group, item) => {
            if (group === 'kinds') {
              model.toggleKind(item);
            } else {
              model.toggleRelationship(item);
            }
          }}
        />
        <Field label={FILTERS.showRemoved} layout="row">
          <Toggle checked={state.ui.showRemoved} onCheckedChange={model.setShowRemoved} />
        </Field>
      </div>
    </Disclosure>
  );
}

function Recorded({ state, say }: { readonly state: GraphSnapshot; readonly say: Say }) {
  const recorded = recordedOf(state);
  if (recorded === undefined) {
    return null;
  }

  const older = recorded.kinds.flatMap((kind) => {
    const line = olderDetailsLine(kind, say);
    return line === undefined ? [] : [{ id: kind.id, line }];
  });

  return (
    <Disclosure title={RECORDED.title}>
      <div className={styles.section}>
        {recorded.kinds.length === 0 ? (
          <p className={styles.note}>{RECORDED.nothing}</p>
        ) : (
          <ListRows label={RECORDED.kinds} rows={recorded.kinds.map((kind) => ({ id: kind.id, title: kind.label, detail: kind.detail, meta: typeStateWord(kind.state) }))} />
        )}
        {recorded.kinds.some((kind) => kind.partial) ? <p className={styles.note}>{RECORDED.partial}</p> : null}
        {older.length === 0 ? null : (
          <>
            <Text as="h4" variant="title">
              {RECORDED.older.title}
            </Text>
            {older.map(({ id, line }) => (
              <p key={id} className={styles.note} data-graph-part="older-details">
                {line}
              </p>
            ))}
          </>
        )}
        {recorded.unrecorded.length === 0 ? null : (
          <>
            <Text as="h4" variant="title">
              {RECORDED.unrecorded}
            </Text>
            <ListRows label={RECORDED.unrecorded} rows={recorded.unrecorded.map((type) => ({ id: type, title: relationshipTitle(type) }))} />
          </>
        )}
      </div>
    </Disclosure>
  );
}

/** The body of the pane: the finder, the filters and what is recorded; while two times are compared the changes between them take its place, since a finder finds at one time and a comparison is about two. */
function Listing({ model, state, say, timeZone }: FinderProps & { readonly timeZone: string | undefined }) {
  // The Advanced view reads statements, not a resource: the pane lists what the history holds, which a statement is written from.
  if (state.request.view === 'advanced') {
    return <Catalogue model={model} state={state} />;
  }

  if (state.request.compare !== undefined) {
    return (
      <div className={styles.changes}>
        <div className={styles.counts}>
          <CompareCounts state={state} />
        </div>
        <div className={styles.changesList}>
          <ChangesPane model={model} state={state} say={say} timeZone={timeZone} />
        </div>
      </div>
    );
  }

  return (
    <div className={styles.scroll}>
      <Finder model={model} state={state} say={say} />
      {state.request.view === 'explore' ? <Filters model={model} state={state} /> : null}
      <Recorded state={state} say={say} />
    </div>
  );
}

export function Explorer({ model, state, say, timeZone }: FinderProps & { readonly timeZone: string | undefined }) {
  return (
    <aside className={styles.explorer} aria-label={state.request.view === 'advanced' ? LANDMARK.catalogue : LANDMARK.explorer}>
      <div className={styles.head}>
        <Connection model={model} state={state} />
      </div>
      {state.access.kind === 'ready' ? <Listing model={model} state={state} say={say} timeZone={timeZone} /> : null}
    </aside>
  );
}
