import { compactAge, isIconName, LoadingRegion, Notice, Text, useAge } from '@omniviewdev/kit';
import type {
  DetailPageDefinition,
  DetailPageViewV1,
  DetailSource,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import {
  detailStateOf,
  exactBody,
  typeVisualKey,
  useBinding,
  type ReadTarget,
  type ResourceAddress,
  type ResourceType,
} from '@omniviewdev/runtime/ui/v2';
import {
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useState,
} from 'react';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { DetailPage } from '../../../page';
import {
  ColumnLayoutsContext,
  layoutScope,
  type DetailLayoutBinding,
} from '../../../page/columnLayout';
import type { PageMemory } from '../../../page/memory';
import { clipText } from '../../../page/sectionClip';
import {
  useReportSettled,
  type PageTab,
  type Route,
  type TabId,
  type TabsStore,
} from '../../../shell';
import type { WindowActionHost } from '../actions/host';
import type { ConnectionNames } from '../../../shell/connections/connectionName';
import type { HostConnections } from '../../../shell/connections/contracts';
import { routeKey, textParamsOf } from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';
import { PAGE_POINTS, useOwnerOutlets, useResourceOffers } from '../detail/DetailOutlets';
import {
  linkedPageOf,
  useDetailCommands,
  useHostDeleteEntry,
  useReturnOnceDeleted,
} from '../detail/detailResource';
import type { PageFrames } from '../pages/frameLifetime';
import { useGraphShow, type Graphs } from '../relationships/graphHost';
import { detailAbout, listAbout } from '../pages/pageAbout';
import { SelectionCleared } from '../pages/pageSelection';
import type { PluginEntry } from '../../loader/pluginStore';
import {
  listDeleteTarget,
  usePageResourceDelete,
  type ResourceDeletes,
} from '../detail/resourceDelete';
import { useScope } from '../scopes/scopeHooks';
import type { ScopeSelectionStore } from '../scopes';
import { createRefreshes } from '../relationships/refreshes';
import { FindingsSlot, type FindingsSlotProps } from '../checks/FindingsSlot';
import { RelationshipsSlot } from '../relationships/RelationshipsSlot';
import { useRouteGeneration } from '../pages/useRouteGeneration';
import { cellAt, leavingSince, readWhole, statusCell, valueAt } from './cells';
import { forHowLong, useLeavingLong } from './leaving';
import { claimsDetail, listOf } from '../../../shell/plugins-page/claims';
import { cover, COVERED, useCovered } from './conceal';
import { editRefusal } from './editDraft';
import { preloadEditor, useObjectEditor } from './editor';
import { SCHEMA_OBJECT_PAGE, schemaObjectOf } from './routes';
import { useVouchedSchema } from './schema';
import { CatalogRead, MissingType, SchemaState, useSchemaType } from './type';
import { useOwnView } from './ownView';
import { createLowering } from './view/lower';
import { useViewPathCheck } from './viewPaths';
import { HIDDEN, withheldOf, withholdWriteOnly } from './withheld';

// The host's page of one object of a type that no detail page of its plugin claims. It is the detail page of every object, given what the plugin's catalog says of the type and the one record of the object, read by its ID. The values of a sensitive
// type are not the host's to show, nor are those of a type whose plugin cannot read one object by its ID: the page of either names the object from its route, says why it shows no more, and reads no part of its body: the record's identity alone, where
// something can be done with the object (an action, a Delete or a plugin's entry), and else nothing. Of a
// record that was read only partly it draws no value either. A value that may be secret is covered in the Overview until the person asks for it (`conceal.ts`); the Raw tab leaves out the write-only values alone. The record is given to what a plugin's detail page gives its own: the actions and the Delete of the object (`detailResource.ts`) and the host's points of a resource. Where the plugin
// declares an update of the type, the object can be edited (`ObjectEditorHold`, the host's apply); where it cannot, the page says why. The schema is read by the Raw tab and by an edit alone.

const Raw = lazy(async () => import('./Raw').then(({ Raw: tab }) => ({ default: tab })));
// The trees are asked for as the page opens, so that they are there when the host has said what of the body may be drawn.
const trees = async () => import('./trees');
const ObjectSections = lazy(async () =>
  trees().then(({ ObjectSections: sections }) => ({ default: sections })),
);

/** Says that what stands before it in its boundary is drawn. */
function Drawn({ onDrawn }: { readonly onDrawn: () => void }): null {
  useLayoutEffect(onDrawn, [onDrawn]);
  return null;
}

const SENSITIVE = 'This type is marked sensitive, so its values are not shown.';
const NOT_BY_ID =
  'This plugin cannot read one object of this type by its ID, so its values are not shown.';
const PARTIAL = 'Only part of this object was read, so its values are not shown.';
const NOT_EDITABLE = 'It cannot be edited here.';
const UNJUDGED = 'Reading the schema of this type before its values are shown.';
const UNKNOWN =
  'The host cannot say which values of this type are write-only, so they are not shown.';
const UNSCREENED =
  'The host cannot say which values of this object may be secret, so they are not shown.';
const NOTHING = { kind: 'null' } as const;
/** What the page takes of a record whose values it shows none of. */
const IDENTITY_ONLY = { noBody: true } as const;

type ObjectPageProps = {
  readonly entry: PluginEntry & { readonly phase: 'ready' };
  readonly route: Route;
  readonly connection: string;
  readonly connectionName: string | undefined;
  readonly type: ResourceType;
  readonly target: ReadTarget;
  readonly object: Pick<ResourceAddress, 'id' | 'scope'>;
  readonly frames: PageFrames;
  readonly graphs: Graphs;
  readonly memory: PageMemory;
  readonly findings: Omit<FindingsSlotProps, 'subject'>;
  readonly names: ConnectionNames;
  readonly tabs: TabsStore;
  readonly tabId: TabId;
  readonly location: PageTab['location'];
  readonly actions: WindowActionHost;
  readonly connections: HostConnections | undefined;
  readonly entries: readonly PluginEntry[];
  readonly selection: ScopeSelectionStore | undefined;
  readonly deletes: ResourceDeletes;
  readonly plugins: PluginSource;
};

function ObjectPage({
  entry,
  route,
  connection,
  connectionName,
  type,
  target,
  object,
  frames,
  graphs,
  memory,
  findings,
  names,
  tabs,
  tabId,
  location,
  actions,
  connections,
  entries,
  selection,
  deletes,
  plugins,
}: ObjectPageProps) {
  const { id: plugin, contribution } = entry;
  useEffect(() => {
    trees().catch(() => undefined);
  }, []);
  const graph = graphs.window;
  const address: ResourceAddress = {
    provider: target.provider,
    authority: target.authority,
    type: type.type,
    ...object,
  };
  const withheld =
    type.history?.sensitive === true
      ? SENSITIVE
      : type.queryDimensions.some(({ selectsId }) => selectsId === true)
        ? undefined
        : NOT_BY_ID;
  // Of an object whose values are not shown, the identity is read for what is done with it alone: a read of a sensitive object is one its cluster can log, and one of an object with no read by ID is a read of its whole collection.
  const offered = useResourceOffers(...PAGE_POINTS);
  const used =
    withheld === undefined ||
    offered ||
    type.capabilities.some(({ operation }) => operation === 'delete' || operation === 'action');
  // The catalog held here may be older than the host's: the host is told what it has to find in its own, at every open of an object whose values are drawn.
  const {
    data: record,
    state,
    refresh,
  } = useBinding(
    !used
      ? undefined
      : {
          source: 'object',
          plugin,
          subject: { route: { connection }, reference: { address } },
          ...(withheld === undefined ? { require: 'pointNotSensitive' as const } : {}),
        },
    withheld === undefined ? undefined : IDENTITY_ONLY,
  );
  const notice = withheld ?? (record !== undefined && !readWhole(record) ? PARTIAL : undefined);
  const whole = notice === undefined && record !== undefined ? exactBody(record.record) : undefined;
  // Nothing of the body is drawn before the host says which of its values are write-only, so none is drawn and then taken away.
  const places = useMemo(
    () => (type.writeOnly === undefined ? undefined : withheldOf(type.writeOnly)),
    [type.writeOnly],
  );
  const held = useMemo(
    () =>
      whole === undefined || places === undefined
        ? undefined
        : withholdWriteOnly(whole, places, HIDDEN).body,
    [whole, places],
  );
  // Nor before the host says which of them may be secret. The Raw tab is the body as it is but for its write-only values; the Overview covers those until a person asks for one.
  const incarnation = record?.record.reference.incarnation ?? '';
  const screen = useCovered(plugin, connection, type.type, places, incarnation, held);
  const overview = useMemo(
    () => (screen?.paths === undefined ? undefined : cover(screen.body, screen.paths, COVERED)),
    [screen],
  );
  const unscreened = screen !== undefined && screen.paths === undefined ? UNSCREENED : undefined;
  const unjudged = whole !== undefined && places === undefined;
  // Who lays out the Overview is decided once for this visit: the plugin's file for the type, or the host's own view. An object whose values are not read has no view but the host's.
  // How often a person asked for the object anew, of a plugin that is being written: its author then sees the file as it is now.
  const [askedAnew, setAskedAnew] = useState(0);
  const made = useOwnView(
    withheld === undefined
      ? { plugin, type: type.type, representation: target.representation }
      : undefined,
    askedAnew,
  );
  // A file's view keeps the facts of the type that its first frame was made from: a hint that the host tells later would bring a section or a row.
  const [firstFrame, setFirstFrame] = useState<{
    readonly of: unknown;
    readonly presentation: ResourceType['presentation'];
  }>();
  if (made?.file === true && record !== undefined && firstFrame?.of !== made) {
    setFirstFrame({ of: made, presentation: type.presentation });
  }

  const presentation =
    made?.file === true && firstFrame?.of === made ? firstFrame.presentation : type.presentation;
  // The trees of the fields are drawn where the view places them, and also where the host names no conditions of the type: there they are all that says what is wrong with the object, and a file cannot leave that out.
  const treed =
    made?.sections.some(({ kind }) => kind === 'fields') === true ||
    (made?.file === true && presentation?.conditionsField === undefined);
  // Without the identity, the trees say what it would have said of the object.
  const treeHints = useMemo(
    () =>
      made?.sections.some(({ kind }) => kind === 'identity') === false && presentation !== undefined
        ? { ...presentation, columns: [] }
        : presentation,
    [made, presentation],
  );
  // Whether the sections of the object's values are drawn: their code comes after the page's own on the first object of a window.
  const [sectioned, setSectioned] = useState(false);
  const drewSections = useCallback(() => {
    setSectioned(true);
  }, []);
  // While the host cannot say, the schema is read so that it can, whichever tab is shown. It is read also for the file of a plugin that is being written, whose paths it is asked about.
  const checked = made?.file === true && entry.dev === true ? made : undefined;
  const { unread, document } = useVouchedSchema(
    plugin,
    connection,
    unjudged || checked !== undefined ? type.type : undefined,
  );
  useViewPathCheck(plugin, type.type, checked, document);
  const unsaid = unjudged ? (unread ? UNKNOWN : UNJUDGED) : undefined;
  // No object is shown before the view is known, so that all of a view is there with it.
  const shown = made !== undefined && (withheld !== undefined || record !== undefined);
  // What has ended is said as of any object: a page of an object that is gone, or that is refused, offers nothing on it.
  const ended = state.phase !== 'idle' && state.phase !== 'loading' && state.phase !== 'ready';
  useReportSettled(
    shown ||
      (state.phase !== 'idle' &&
        state.phase !== 'loading' &&
        (made !== undefined || record === undefined)),
  );

  // The header and its line are made from the record without its write-only values: none of them, and no stand-in for one, is said there.
  const said = useMemo(
    () =>
      screen?.paths === undefined || places === undefined
        ? undefined
        : cover(withholdWriteOnly(screen.body, places, NOTHING).body, screen.paths, NOTHING),
    [screen, places],
  );
  const status =
    said === undefined ? undefined : statusCell((path) => valueAt(said, path), type.presentation);
  const since =
    said === undefined ? undefined : leavingSince((path) => valueAt(said, path), type.presentation);
  const goingFor = useAge(since, forHowLong);
  // Read again when an object that is leaving has taken long: the Status row is among the sections.
  const long = useLeavingLong(since);
  const created =
    said === undefined || type.presentation?.createdField === undefined
      ? undefined
      : cellAt(valueAt(said, type.presentation.createdField), 'age');
  const age = useAge(created?.kind === 'age' ? created.at : undefined, compactAge);

  const title = clipText(type.displayName || type.type, CELL_LIMITS.word);
  // Of an object whose values are not read, the route names it: a plugin's name for it may be made of them.
  const displayName = withheld === undefined ? record?.displayName : undefined;
  const named = displayName;
  const name = clipText(named === undefined || named === '' ? object.id : named, CELL_LIMITS.text);
  const visual = typeVisualKey(target.provider, type.type);
  const definition = useMemo<DetailPageDefinition>(
    () => ({
      kind: title,
      tile: { icon: 'box', type: visual },
      identity: { name: 'name' },
      tabs: [
        { id: 'overview', label: 'Overview' },
        ...(withheld === undefined ? [{ id: 'raw', label: 'Raw' }] : []),
      ],
    }),
    [title, visual, withheld],
  );

  // The page's Refresh, told to the Relationships section so that it reads again with the object.
  const [refreshes] = useState(createRefreshes);
  const reread = useCallback(async (): Promise<void> => {
    refreshes.ask();
    if (entry.dev === true) {
      setAskedAnew((times) => times + 1);
    }

    await refresh().catch(() => undefined);
  }, [refreshes, refresh, entry.dev]);
  // The edit of this object is held above the page: the page tells it what it reads.
  const { open, read, came, held: saving } = useObjectEditor();
  // The editor is told the values of an object: of one whose values are not read it is told none.
  const edited = withheld === undefined ? record : undefined;
  const gone = record === undefined && state.phase === 'not-found';
  useLayoutEffect(() => {
    read({ record: edited, gone, type, refresh: reread });
    return () => {
      read(undefined);
    };
  }, [read, edited, gone, type, reread]);
  const uneditable =
    notice !== undefined
      ? NOT_EDITABLE
      : record === undefined || unjudged
        ? undefined
        : editRefusal(type, record);
  const editable = uneditable === undefined && !saving && !unjudged ? record : undefined;
  const offersEdit = editable !== undefined;
  useEffect(() => {
    if (offersEdit) {
      void preloadEditor();
    }
  }, [offersEdit]);
  // A table keeps its columns and rows while nothing they are made from changes. The address is the route's and the target's, so its parts name it.
  const [lower] = useState(createLowering);
  // Of a body that is still to be judged the page draws still bars; of one that it cannot draw, that it is not known.
  const missing =
    notice !== undefined || unscreened !== undefined || unsaid === UNKNOWN ? 'unknown' : 'pending';
  const sections = useMemo(
    () =>
      made === undefined
        ? []
        : lower(made, {
            address: {
              provider: target.provider,
              authority: target.authority,
              type: type.type,
              ...object,
            },
            displayName,
            body: overview,
            missing,
            presentation,
          }),
    // `long` is not read here: the Status row is built from the clock, and is built again when the object has taken long.
    // oxlint-disable-next-line react/exhaustive-deps
    [lower, made, target, type, object, displayName, overview, missing, presentation, long],
  );
  // The words the identity says, which the object's bookkeeping does not say again.
  const identified = useMemo(
    () => [
      ['name', object.id] as const,
      ...object.scope.map(({ dimension, value }) => [dimension, value] as const),
    ],
    [object],
  );
  const facts = [
    { text: title },
    // The line holds four facts, and the age is kept.
    ...object.scope
      .filter(({ value }) => value !== '')
      .slice(0, 2)
      .map(({ value }) => ({ text: clipText(value, CELL_LIMITS.word) })),
    ...(age === '' ? [] : [{ text: age }]),
  ];
  // The header draws no tip, so for how long an object has been leaving is in the words.
  const chip: DetailView['state'] =
    status?.kind === 'status'
      ? { label: `${status.label}${goingFor}`, role: status.role }
      : undefined;
  const chosen = useScope(selection, plugin, connection, contribution.scopes);
  const host = { entry, route, tabs, tabId, connections: connections?.store };
  const deleteEntry = useHostDeleteEntry(actions);
  const { bind, ask } = usePageResourceDelete(
    deletes,
    plugins,
    host,
    connection,
    deleteEntry !== undefined,
  );
  // The record the page shows now, as a plugin's page vouches for its own: a record kept of an object that has ended is not it.
  const current = ended ? undefined : record;
  const recordOf = useCallback(() => current, [current]);
  // Delete is the host's, asked as the list asks it of the object's row: the same target, and offered where the type has it.
  const deletable = type.capabilities.some(({ operation }) => operation === 'delete');
  const remove = useMemo(() => {
    const what =
      deletable && current !== undefined && ask !== undefined
        ? listDeleteTarget(recordOf, true, title, connection)?.(current)
        : undefined;
    return what === undefined || deleteEntry === undefined || ask === undefined
      ? undefined
      : {
          id: deleteEntry.id,
          label: deleteEntry.label,
          icon: isIconName(deleteEntry.icon) ? deleteEntry.icon : undefined,
          onSelect: () => {
            ask([what]);
          },
        };
  }, [deletable, current, recordOf, ask, title, connection, deleteEntry]);
  const view: DetailView | undefined = shown
    ? {
        facts,
        ...(chip === undefined ? {} : { state: chip }),
        ...(editable === undefined && remove === undefined
          ? {}
          : {
              commands: {
                ...(editable === undefined
                  ? {}
                  : {
                      secondary: [
                        {
                          id: 'edit',
                          label: 'Edit',
                          icon: 'pencil' as const,
                          onSelect: () => {
                            open({ plugin, connection, name, type, base: editable });
                          },
                        },
                      ],
                    }),
                ...(remove === undefined ? {} : { danger: remove }),
              },
            }),
        tabs: {
          overview: { kind: 'overview', sections },
          ...(withheld === undefined
            ? {
                raw: {
                  kind: 'custom',
                  fill: true,
                  content:
                    held === undefined ? (
                      <Notice>{notice ?? unsaid}</Notice>
                    ) : (
                      <Suspense fallback={<LoadingRegion label="Loading the raw object" />}>
                        <Raw
                          plugin={plugin}
                          connection={connection}
                          address={address}
                          body={held}
                        />
                      </Suspense>
                    ),
                },
              }
            : {}),
        },
      }
    : undefined;
  const source: DetailSource = {
    state:
      withheld === undefined || ended
        ? detailStateOf(state, () => {
            refresh().catch(() => undefined);
          })
        : { kind: 'ready' },
    view,
    refreshing: state.phase === 'loading' && record !== undefined,
    refresh: reread,
  };

  const reference = current?.record.reference;
  const evidence: DetailPageViewV1 = { source, resourceReference: reference, record: recordOf };
  const {
    guardedCommands,
    menuRevision,
    onMenuNotice,
    source: displayed,
    gone: deleted,
    requested,
    operationFallback,
  } = useDetailCommands(
    { actions, entry, tabId, location, connection, selection, chosen, deletes, bind },
    evidence,
  );
  // What the person arranged of the tabs is filed under the type, as for a plugin's page of it and its list.
  const windowLayouts = useContext(ColumnLayoutsContext);
  const layout = useMemo<DetailLayoutBinding | undefined>(
    () =>
      windowLayouts === undefined
        ? undefined
        : {
            store: windowLayouts.detailsOf(plugin),
            scope: layoutScope(visual, SCHEMA_OBJECT_PAGE),
          },
    [windowLayouts, plugin, visual],
  );
  const relationshipsSource = graph?.relationships;
  const linked = linkedPageOf(plugin, connection, reference, relationshipsSource, names, tabId);
  const outlets = useOwnerOutlets({ ...host, source, layout }, entries, name, graphs.page, linked, {
    record: recordOf,
    relationships: relationshipsSource,
    names,
    filling:
      (unjudged && !unread) ||
      (held !== undefined &&
        (screen === undefined || (screen.paths !== undefined && treed && !sectioned))),
  });

  // A neighbourhood is read from the collections the object stands among, so only an object whose values the page shows has one.
  const show = useGraphShow(graph, plugin, connection);
  const relationships =
    relationshipsSource === undefined || record === undefined || held === undefined ? undefined : (
      <RelationshipsSlot
        source={relationshipsSource}
        request={{ plugin, connection, reference: record.record.reference }}
        refreshes={refreshes}
        present={state.phase === 'ready'}
        show={state.phase === 'ready' ? show : undefined}
      />
    );

  // The object by the address its record says it has; one whose values are not read has none, and is named by the route.
  const subject =
    record?.record.reference.address ?? (withheld === undefined ? undefined : address);

  const pluginName = contribution.plugin.name;
  const listRoute = useMemo(() => {
    const listed = listOf(contribution.pages, target.provider, type);
    return listed === undefined
      ? undefined
      : { plugin, contribution: listed.page, params: { ...listed.params, connection } };
  }, [contribution, target, type, plugin, connection]);
  useReturnOnceDeleted(requested, deleted, { tabs, tabId, route, list: listRoute });
  const face = useMemo(() => {
    return {
      tab: { title: `${name} · ${title}`, icon: 'box' as const, visual },
      path: [pluginName, ...(connectionName === undefined ? [] : [connectionName]), title, name],
      scope: [
        {
          label: 'Connection',
          role: 'connection' as const,
          icon: 'server' as const,
          text: connectionName ?? '',
        },
      ],
      ...(listRoute === undefined ? {} : { list: listRoute }),
    };
  }, [name, title, visual, pluginName, connectionName, listRoute]);
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    const about = detailAbout(recordOf) ?? listAbout(target);
    frames.publish(routeKey(route), {
      ...face,
      ...(about === undefined ? {} : { about: { ...about, connection } }),
    });
  }, [frames, route, face, recordOf, target, connection, generation]);

  return (
    <>
      <SelectionCleared />
      {outlets.follower}
      <DetailPage
        definition={definition}
        params={{ name }}
        source={{ ...displayed, refresh: reread }}
        onRefresh={refreshes.press}
        memory={memory}
        guardedCommands={guardedCommands}
        menuRevision={menuRevision}
        onMenuNotice={onMenuNotice}
        operationFallback={operationFallback}
        renderStrip={outlets.renderStrip}
        extendMenu={outlets.extendMenu}
        layout={layout}
        hostSections={
          <>
            {subject === undefined ? null : (
              <FindingsSlot {...findings} subject={{ plugin, connection, address: subject }} />
            )}
            {came === undefined ? null : <Notice live="status">{came}</Notice>}
            {notice === undefined ? null : <Notice>{notice}</Notice>}
            {unsaid === undefined ? null : <Notice>{unsaid}</Notice>}
            {unscreened === undefined ? null : <Notice>{unscreened}</Notice>}
            {uneditable === undefined ? null : (
              <Text as="p" tone="muted">
                {uneditable}
              </Text>
            )}
            {screen?.paths === undefined || !treed ? null : (
              <Suspense fallback={null}>
                <ObjectSections
                  body={screen.body}
                  covered={screen.paths}
                  declared={screen.declared}
                  incarnation={incarnation}
                  presentation={treeHints}
                  said={identified}
                />
                <Drawn onDrawn={drewSections} />
              </Suspense>
            )}
          </>
        }
        relationships={relationships}
      />
    </>
  );
}

export type SchemaObjectProps = Omit<
  ObjectPageProps,
  'connection' | 'type' | 'target' | 'object'
> & {
  /** The connection the page is read in. */
  readonly connection: string | undefined;
};

/** The host's page of the object a route names, or what the host says where it serves none. Nothing of the object is read before the route names one object of a type that no detail page of the plugin claims. */
export function SchemaObject({ connection, ...page }: SchemaObjectProps) {
  const name = textParamsOf(page.route).type ?? '';
  const read = useSchemaType(page.entry.id, connection, name);
  const dimensions = read.found ? read.type.identityDimensions : undefined;
  // One object for as long as the route and the type say the same, for what is made from it.
  const object = useMemo(
    () =>
      dimensions === undefined ? undefined : schemaObjectOf(textParamsOf(page.route), dimensions),
    [page.route, dimensions],
  );
  const unavailable = (
    <SchemaState
      title={name}
      state={{ kind: 'failed', message: 'A detail page for this type is not available.' }}
    />
  );
  if (!read.found) {
    return read.state === undefined ? (
      <MissingType name={name} frames={page.frames} route={page.route} />
    ) : (
      <SchemaState title={name} state={read.state} />
    );
  }

  const { type, target, reading } = read;
  // A route with no connection finds no type.
  if (
    connection === undefined ||
    object === undefined ||
    claimsDetail(page.entry.contribution.pages, typeVisualKey(target.provider, type.type))
  ) {
    return unavailable;
  }

  // Another object is another page: its tab, its bindings and its sections begin again.
  return (
    <CatalogRead key={routeKey(page.route)} reading={reading} title={name}>
      <ObjectPage {...page} connection={connection} type={type} target={target} object={object} />
    </CatalogRead>
  );
}
