import {
  Badge,
  Button,
  Disclosure,
  Field,
  FilterList,
  ListRows,
  Notice,
  ResourceGlyph,
  SearchField,
  Select,
  Status,
  Text,
  Toggle,
  type FilterListGroup,
  RichSelect,
  type RichSelectOption,
} from '@omniviewdev/kit';
import { resourceVisualKey, typeVisualKey, connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import type { ResourceAddress } from '@omniviewdev/runtime/models';
import type { Choice } from '../core/types';
import type { GraphModel, GraphSnapshot } from '../core/model';
import {
  finderMarksOf,
  foundRowOf,
  kindStateMark,
  problemLine,
  recordedKinds,
  recordedMarksOf,
  recordedOf,
  withoutAccess,
  type Say,
} from '../core/present';
import { subjectKey } from '../route';
import {
  CONNECTION,
  FILTERS,
  FINDER,
  LANDMARK,
  RECORDED,
  relationshipTitle,
  typeStateLabel,
} from '../words';
import { Catalogue } from './Catalogue';
import { ChangesPane, CompareCounts } from './Compare';
import { Marks } from './Marks';
import styles from './Page.module.css';

// The pane to find and filter: the connection, a resource by name within a kind, what the graph shows, and what is recorded. It draws what the model says; a choice is a call on the model. It carries no sentence: what the finder or a list cannot say is a mark with a name, and the
// sentence of each mark is its tip.

type PaneProps = { readonly model: GraphModel; readonly state: GraphSnapshot };

const choiceValue = (choice: Pick<Choice, 'plugin' | 'key'>): string =>
  JSON.stringify([choice.plugin, choice.key]);

/** The connections to choose from: those that record history and are connected, and the one the page is about whatever its state, so that a select is never blank for the connection it shows. */
function optionsOf(state: GraphSnapshot): {
  readonly value: string;
  readonly options: readonly RichSelectOption[];
} {
  if (state.connections.kind !== 'ready') {
    return { value: '', options: [] };
  }

  const { choices, current } = state.connections;
  const open = choices.filter((choice) => choice.recorded && choice.connected);
  const listed =
    current === undefined ||
    open.some((choice) => choice.plugin === current.plugin && choice.key === current.key)
      ? open
      : [current, ...open];
  return {
    value: current === undefined ? '' : choiceValue(current),
    options: listed.map((choice) => ({
      value: choiceValue(choice),
      label: choice.name,
      identity: connectionIdentity(choice),
    })),
  };
}

/** Recording, as the rail says it: the vocabulary's static dot and the word (the dot that pulses is Live, which follows now; the play glyph is Run). The dot names it, for the tip and for assistive technology, so the word is not read twice. */
export function Recording({ children }: { readonly children: string }) {
  return (
    <span className={styles.recording} data-graph-part="recording">
      <Badge icon="dot" tone="success" label={children} focusable={false} />
      <span aria-hidden="true">{children}</span>
    </span>
  );
}

/**
 * What the host does with the connection, in a word: it follows from the access and from what the host does with each kind, and says nothing while the access is still being read or has failed. It says "Recording" only of a connection whose kinds
 * are all recorded, and how many of them are when some are not.
 */
export function RecordingStatus({ state }: { readonly state: GraphSnapshot }) {
  const { access } = state;
  switch (access.kind) {
    case 'ready': {
      const { recorded, meant } = recordedKinds(access.recording);
      if (recorded === meant) {
        return <Recording>{CONNECTION.recording}</Recording>;
      }

      return recorded === 0 ? (
        <Status role="progress">{CONNECTION.starting}</Status>
      ) : (
        <Recording>{CONNECTION.recordingSome(recorded, meant)}</Recording>
      );
    }

    case 'starting':
      return <Status role="progress">{CONNECTION.starting}</Status>;
    case 'unrecordable':
      return (
        <Status role="stopped">
          {withoutAccess(access.recording) ? CONNECTION.withoutAccess : CONNECTION.unrecordable}
        </Status>
      );
    case 'not-connected':
      return <Status role="stopped">{CONNECTION.waiting}</Status>;
    case 'off':
      return <Status role="stopped">{CONNECTION.notRecording}</Status>;
    // The pane says that the history is being cleared, and the rail does not say it twice.
    case 'clearing':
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
      <RichSelect
        label={CONNECTION.label}
        data-page-entry={state.access.kind === 'choose' ? '' : undefined}
        value={value}
        options={options}
        placeholder={CONNECTION.placeholder}
        disabledReason={options.length === 0 ? CONNECTION.none : undefined}
        onValueChange={(chosen) => {
          const parsed: unknown = JSON.parse(chosen);
          if (
            Array.isArray(parsed) &&
            typeof parsed[0] === 'string' &&
            typeof parsed[1] === 'string'
          ) {
            model.chooseConnection(parsed[0], parsed[1]);
          }
        }}
      />
      <RecordingStatus state={state} />
    </>
  );
}

const placeOf = (address: ResourceAddress): string =>
  address.scope.map((entry) => entry.value).join(' / ');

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
      return (
        <Marks
          marks={[
            {
              icon: 'status-warning',
              tone: 'warning',
              count: results.found.length,
              atLeast: true,
              ...FINDER.marks.limit,
            },
          ]}
        />
      );
    case 'looking':
      return (
        <Marks
          marks={[
            {
              icon: 'loader-circle',
              spin: true,
              tone: 'info',
              ...FINDER.marks.looking(more.pages),
            },
          ]}
        />
      );
    case 'reading':
      return <Status role="progress">{FINDER.reading}</Status>;
    case 'failed':
      return (
        <Notice
          tone="error"
          title={FINDER.moreFailed}
          description={problemLine(more.problem)}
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
        />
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
  const centre = subjectKey(state.request);
  switch (results.kind) {
    case 'idle':
      return null;
    case 'waiting':
      return <Marks marks={[kindStateMark(results.state)]} />;
    case 'loading':
      return <Status role="progress">{FINDER.reading}</Status>;
    case 'failed':
      return (
        <Notice
          tone="error"
          title={FINDER.failed}
          description={problemLine(results.problem)}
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
        />
      );
    case 'ready':
      return (
        <>
          <Marks marks={finderMarksOf(results, say, state.request.at)} />
          {results.found.length === 0 ? (
            results.more.kind === 'end' ? (
              <p className={styles.note}>{FINDER.none}</p>
            ) : null
          ) : (
            <ListRows
              label={FINDER.results}
              rows={results.found.map((found) => {
                const row = foundRowOf(found, say);
                const detail = [placeOf(found.address), row.time]
                  .filter((part) => part !== undefined && part !== '')
                  .join(' · ');
                return {
                  id: found.addressKey,
                  title: found.address.id,
                  detail: detail === '' ? undefined : detail,
                  meta:
                    row.mark === undefined ? undefined : <Badge {...row.mark} focusable={false} />,
                  tip: row.tip,
                  removed: row.removed,
                  icon: (
                    <ResourceGlyph
                      visual={resourceVisualKey(found.addressKey)}
                      type={typeVisualKey(found.address.provider, found.address.type)}
                      fallback="box"
                      size={16}
                    />
                  ),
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
          <Select
            label={FINDER.kind}
            data-page-entry={finder.type === undefined ? '' : undefined}
            value={finder.type ?? ''}
            options={finder.types.map((type) => ({ value: type.id, label: type.label }))}
            placeholder={FINDER.kindPlaceholder}
            width="fill"
            onValueChange={model.setFinderType}
          />
          {finder.type === undefined ? null : (
            <>
              <div className={styles.field} onFocus={model.openFinder}>
                <SearchField
                  label={FINDER.name}
                  value={finder.text}
                  onValueChange={model.setFinderText}
                  data-page-entry=""
                />
              </div>
              <Results model={model} state={state} say={say} />
            </>
          )}
        </>
      )}
    </section>
  );
}

/** The one switch of the removed resources: what the canvas draws and what the finder finds, a kind or a name alike. It stands in the Explorer whatever the view. */
function RemovedSwitch({ model, state }: PaneProps) {
  return (
    <Field label={FILTERS.showRemoved} layout="line">
      <Toggle checked={state.ui.showRemoved} onCheckedChange={model.setShowRemoved} />
    </Field>
  );
}

function Filters({ model, state }: PaneProps) {
  const { scene, access } = state;
  if (scene === undefined || access.kind !== 'ready') {
    return <RemovedSwitch model={model} state={state} />;
  }

  const groups: readonly FilterListGroup[] = [
    {
      id: 'kinds',
      label: FILTERS.kinds,
      items: scene.kindFacets.map((facet) => ({
        id: facet.id,
        label: facet.label,
        checked: facet.checked,
        count: facet.count,
        visual: facet.visual,
      })),
    },
    {
      id: 'relationships',
      label: FILTERS.relationships,
      items: [
        ...scene.relationshipFacets.map((facet) => ({
          id: facet.id,
          label: facet.label,
          checked: facet.checked,
          count: facet.count,
        })),
        ...access.recording.unrecordedRelationships.map((type) => ({
          id: `unrecorded:${type}`,
          label: relationshipTitle(type),
          checked: false,
          mark: {
            icon: 'eye-off',
            label: FILTERS.notRecorded,
            description: FILTERS.notRecordedReason,
          } as const,
          disabledReason: FILTERS.notRecorded,
        })),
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
        <RemovedSwitch model={model} state={state} />
      </div>
    </Disclosure>
  );
}

function Recorded({ state, say }: { readonly state: GraphSnapshot; readonly say: Say }) {
  const recorded = recordedOf(state);
  if (recorded === undefined) {
    return null;
  }

  return (
    <Disclosure title={RECORDED.title}>
      <div className={styles.section}>
        {recorded.kinds.length === 0 ? (
          <p className={styles.note}>{RECORDED.nothing}</p>
        ) : (
          <ListRows
            label={RECORDED.kinds}
            rows={recorded.kinds.map((kind) => ({
              id: kind.id,
              title: kind.label,
              tip: typeStateLabel(kind.state),
              meta: <Marks marks={recordedMarksOf(kind, say)} focusable={false} />,
            }))}
          />
        )}
        {recorded.unrecorded.length === 0 ? null : (
          <>
            <Text as="h4" variant="title">
              {RECORDED.unrecorded}
            </Text>
            <ListRows
              label={RECORDED.unrecorded}
              rows={recorded.unrecorded.map((type) => ({
                id: type,
                title: relationshipTitle(type),
                meta: (
                  <Badge
                    icon="eye-off"
                    label={FILTERS.notRecorded}
                    description={FILTERS.notRecordedReason}
                    focusable={false}
                  />
                ),
              }))}
            />
          </>
        )}
      </div>
    </Disclosure>
  );
}

/** The body of the pane: the finder, the filters and what is recorded; while two times are compared the changes between them take its place, since a finder finds at one time and a comparison is about two. */
function Listing({
  model,
  state,
  say,
  timeZone,
}: FinderProps & { readonly timeZone: string | undefined }) {
  // The Query view reads statements, not a resource: the pane lists what the history holds, which a statement is written from.
  if (state.request.view === 'query') {
    return <Catalogue model={model} state={state} />;
  }

  if (state.request.compare !== undefined) {
    return (
      <div className={styles.changes}>
        <div className={styles.counts}>
          <CompareCounts state={state} say={say} />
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
      {state.request.view === 'explore' ? (
        <Filters model={model} state={state} />
      ) : (
        <RemovedSwitch model={model} state={state} />
      )}
      <Recorded state={state} say={say} />
    </div>
  );
}

export function Explorer({
  model,
  state,
  say,
  timeZone,
}: FinderProps & { readonly timeZone: string | undefined }) {
  return (
    <aside
      className={styles.explorer}
      aria-label={state.request.view === 'query' ? LANDMARK.catalogue : LANDMARK.explorer}
    >
      <div className={styles.head}>
        <Connection model={model} state={state} />
      </div>
      {state.access.kind === 'ready' ? (
        <Listing model={model} state={state} say={say} timeZone={timeZone} />
      ) : null}
    </aside>
  );
}
