import { LoadingRegion, Notice, Text } from '@omniviewdev/kit';
import type { ContributionV1, DetailPageDefinition, DetailSource, DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import { detailStateOf, typeVisualKey, useBinding, type HostRecord, type ReadTarget, type ResourceAddress, type ResourceType } from '@omniviewdev/runtime/ui/v2';
import { lazy, Suspense, useLayoutEffect, useMemo, useState } from 'react';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { DetailPage } from '../../../page';
import type { PageMemory } from '../../../page/memory';
import { clipText } from '../../../page/sectionClip';
import { useReportSettled, type Route } from '../../../shell';
import { routeKey, textParamsOf } from '../contributions';
import type { PageFrames } from '../frameLifetime';
import { useHistory, type HistoryHosts } from '../historyHost';
import { detailAbout, listAbout } from '../pageAbout';
import { SelectionCleared } from '../pageSelection';
import { createRefreshes } from '../relationships/refreshes';
import { RelationshipsSlot } from '../relationships/RelationshipsSlot';
import { useRouteGeneration } from '../useRouteGeneration';
import { readWhole } from './cells';
import { claimsDetail } from './claims';
import { EditSheet } from './edit';
import { editRefusal } from './editDraft';
import { overviewSections } from './overview';
import { schemaObjectOf } from './routes';
import { ObjectSections } from './trees';
import { CatalogRead, SchemaState, useSchemaType } from './type';

// The host's page of one object of a type that no detail page of its plugin claims. It is the detail page of every object, given what the plugin's catalog says of the type and the one record of the object, read by its ID. A type whose
// plugin cannot read one object by its ID would be read as its whole collection, and the values of a sensitive type are not the host's to show: the page of either names the object from its route, says why it shows no more, and reads no record. Of a
// record that was read only partly it draws no value either. Where the plugin declares an update of the type, the object can be edited (`EditSheet`, the host's apply); where it cannot, the page says why. The schema is read by the Raw tab and by
// an edit alone.

const Raw = lazy(async () => import('./Raw').then(({ Raw: tab }) => ({ default: tab })));

const SENSITIVE = 'This type is marked sensitive, so its values are not shown.';
const NOT_BY_ID = 'This plugin cannot read one object of this type by its ID, so its values are not shown.';
const PARTIAL = 'Only part of this object was read, so its values are not shown.';
const NOT_EDITABLE = 'It cannot be edited here.';
const SAVED = 'Saved. The object is shown as the plugin stores it.';
const UNSURE = 'The change may have been saved. Check the object before you try again.';

type ObjectPageProps = {
  readonly plugin: string;
  readonly contribution: ContributionV1;
  readonly route: Route;
  readonly connection: string;
  readonly connectionName: string | undefined;
  readonly type: ResourceType;
  readonly target: ReadTarget;
  readonly object: Pick<ResourceAddress, 'id' | 'scope'>;
  readonly frames: PageFrames;
  readonly historyHosts: HistoryHosts | undefined;
  readonly memory: PageMemory;
};

function ObjectPage({ plugin, contribution, route, connection, connectionName, type, target, object, frames, historyHosts, memory }: ObjectPageProps) {
  const address: ResourceAddress = { provider: target.provider, authority: target.authority, type: type.type, ...object };
  const withheld = type.history?.sensitive === true ? SENSITIVE : type.queryDimensions.some(({ selectsId }) => selectsId === true) ? undefined : NOT_BY_ID;
  // The catalog held here may be older than the host's: the host is told what it has to find in its own, at every open.
  const { data: record, state, refresh } = useBinding(withheld === undefined ? { source: 'object', plugin, subject: { route: { connection }, reference: { address } }, require: 'pointNotSensitive' } : undefined);
  const notice = withheld ?? (record !== undefined && !readWhole(record) ? PARTIAL : undefined);
  const body = notice === undefined ? record?.record.body : undefined;
  const shown = withheld !== undefined || record !== undefined;
  useReportSettled(shown || (state.phase !== 'idle' && state.phase !== 'loading'));

  const title = clipText(type.displayName || type.type, CELL_LIMITS.word);
  const named = record?.displayName;
  const name = clipText(named === undefined || named === '' ? object.id : named, CELL_LIMITS.text);
  const visual = typeVisualKey(target.provider, type.type);
  const definition = useMemo<DetailPageDefinition>(() => ({
    kind: title,
    tile: { icon: 'box', type: visual },
    identity: { name: 'name' },
    tabs: [{ id: 'overview', label: 'Overview' }, ...(withheld === undefined ? [{ id: 'raw', label: 'Raw' }] : [])],
  }), [title, visual, withheld]);

  // The page's Refresh, told to the Relationships section so that it reads again with the object.
  const [refreshes] = useState(createRefreshes);
  const reread = async (): Promise<void> => {
    refreshes.ask();
    await refresh().catch(() => undefined);
  };

  // The record an edit began from, while one is open, and what the last one came to.
  const [editing, setEditing] = useState<HostRecord>();
  const [came, setCame] = useState<string>();
  const uneditable = notice !== undefined ? NOT_EDITABLE : record === undefined ? undefined : editRefusal(type, record);
  const editable = uneditable === undefined && record !== undefined ? record : undefined;
  // A table keeps its columns and rows while nothing they are made from changes. The address is the route's and the target's, so its parts name it.
  const sections = useMemo(
    () => overviewSections({ provider: target.provider, authority: target.authority, type: type.type, ...object }, record?.displayName, body, type.presentation),
    [target, type, object, record, body],
  );
  const view: DetailView | undefined = shown
    ? {
      ...(editable === undefined ? {} : {
        commands: {
          secondary: [{
            id: 'edit', label: 'Edit', icon: 'pencil' as const, onSelect: () => {
              setCame(undefined);
              setEditing(editable);
            },
          }],
        },
      }),
      tabs: {
        overview: { kind: 'overview', sections },
        ...(withheld === undefined ? {
          raw: {
            kind: 'custom',
            fill: true,
            content: body === undefined ? <Notice>{notice}</Notice> : (
              <Suspense fallback={<LoadingRegion label="Loading the raw object" />}>
                <Raw plugin={plugin} connection={connection} address={address} body={body} />
              </Suspense>
            ),
          },
        } : {}),
      },
    }
    : undefined;
  const source: DetailSource = {
    state: withheld === undefined ? detailStateOf(state, () => {
      refresh().catch(() => undefined);
    }) : { kind: 'ready' },
    view,
    refreshing: state.phase === 'loading' && record !== undefined,
    refresh: reread,
  };

  // A neighbourhood is read from the collections the object stands among, so only an object whose values the page shows has one.
  const history = useHistory(historyHosts, plugin, connection);
  const graph = historyHosts?.relationships;
  const relationships = graph === undefined || record === undefined || body === undefined ? undefined : (
    <RelationshipsSlot source={graph} request={{ plugin, connection, reference: record.record.reference }} refreshes={refreshes} history={state.phase === 'ready' ? history : undefined} />
  );

  const pluginName = contribution.plugin.name;
  const face = useMemo(() => ({
    tab: { title: `${name} · ${title}`, icon: 'box' as const, visual },
    path: [pluginName, ...(connectionName === undefined ? [] : [connectionName]), title, name],
    scope: [{ label: 'Connection', role: 'connection' as const, icon: 'server' as const, text: connectionName ?? 'Choose connection' }],
  }), [name, title, visual, pluginName, connectionName]);
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    const about = detailAbout(() => record) ?? listAbout(target);
    frames.publish(routeKey(route), { ...face, ...(about === undefined ? {} : { about: { ...about, connection } }) });
  }, [frames, route, face, record, target, connection, generation]);

  return (
    <>
      <SelectionCleared />
      <DetailPage
        definition={definition}
        params={{ name }}
        source={source}
        memory={memory}
        hostSections={(
          <>
            {came === undefined ? null : <Notice live="status">{came}</Notice>}
            {notice === undefined ? null : <Notice>{notice}</Notice>}
            {uneditable === undefined ? null : <Text as="p" tone="muted">{uneditable}</Text>}
            {body === undefined ? null : <ObjectSections body={body} presentation={type.presentation} />}
          </>
        )}
        relationships={relationships}
      />
      {editing === undefined ? null : (
        <EditSheet
          plugin={plugin}
          connection={connection}
          type={type}
          base={editing}
          latest={record}
          name={name}
          refresh={() => {
            void reread();
          }}
          onClose={(unsure) => {
            setEditing(undefined);
            if (unsure) {
              setCame(UNSURE);
              void reread();
            }
          }}
          onSaved={() => {
            setEditing(undefined);
            void reread().then(() => {
              setCame(SAVED);
            });
          }}
        />
      )}
    </>
  );
}

export type SchemaObjectProps = Pick<ObjectPageProps, 'plugin' | 'contribution' | 'route' | 'connectionName' | 'frames' | 'historyHosts' | 'memory'> & {
  /** The connection the page is read in. */
  readonly connection: string | undefined;
};

/** The host's page of the object a route names, or what the host says where it serves none. Nothing of the object is read before the route names one object of a type that no detail page of the plugin claims. */
export function SchemaObject({ connection, ...page }: SchemaObjectProps) {
  const name = textParamsOf(page.route).type ?? '';
  const read = useSchemaType(page.plugin, connection, name);
  const dimensions = read.found ? read.type.identityDimensions : undefined;
  // One object for as long as the route and the type say the same, for what is made from it.
  const object = useMemo(() => (dimensions === undefined ? undefined : schemaObjectOf(textParamsOf(page.route), dimensions)), [page.route, dimensions]);
  const unavailable = <SchemaState title={name} state={{ kind: 'failed', message: 'A detail page for this type is not available.' }} />;
  if (!read.found) {
    return read.state === undefined ? unavailable : <SchemaState title={name} state={read.state} />;
  }

  const { type, target, reading } = read;
  // A route with no connection finds no type.
  if (connection === undefined || object === undefined || claimsDetail(page.contribution.pages, typeVisualKey(target.provider, type.type))) {
    return unavailable;
  }

  // Another object is another page: its tab, its bindings and its sections begin again.
  return (
    <CatalogRead key={routeKey(page.route)} reading={reading} title={name}>
      <ObjectPage {...page} connection={connection} type={type} target={target} object={object} />
    </CatalogRead>
  );
}
