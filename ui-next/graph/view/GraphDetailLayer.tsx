import {
  ResourceGlyph,
  ResourceRef,
  Text,
  type GraphCanvasReady,
  type HoverCardContent,
} from '@omniviewdev/kit';
import { calledOf, type Scene } from '@omniviewdev/runtime/api';
import type { GraphResource } from '@omniviewdev/runtime/models';
import type { GraphSignalSubject } from '@omniviewdev/runtime/api';
import type { GraphChipHint } from '@omniviewdev/runtime/ui/v2';
import {
  createContext,
  useContext,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import {
  inspectEdge,
  inspectNode,
  inspectMissing,
  inspectStub,
  nameOf,
  type EdgeInspector,
} from '../core/inspector';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { sayOf } from '../core/present';
import { DISCLOSURE, INSPECTOR, MISSING, relationshipWord } from '../words';
import { EdgeFactsView, NodeFactsView } from './Facts';
import { GraphMeasureChoice, type GraphMeasures } from './GraphMeasureChoice';
import {
  GraphSignalObserver,
  type GraphSignalChoice,
  type GraphSignalThresholds,
} from './GraphSignalObserver';
import { Marks } from './Marks';
import styles from './Page.module.css';

// What the canvas of Explore asks of the page beyond the picture: which cards are in view (the signals are asked for them and no others), and what a card says when the person rests on a card or a line. The cards say what the inspector says: both are made by
// `inspectNode` and `inspectEdge` and drawn by `Facts.tsx`. The values the signals answer go back to the model (`hearValues`), which draws them as the last chips of the cards, in the card, the list and the inspector alike.

type CanvasProps = Pick<GraphCanvasReady, 'onVisibleNodes' | 'renderNodeHover' | 'renderEdgeHover'>;

type Detail = {
  readonly canvas: CanvasProps;
  readonly measures: GraphMeasures;
  readonly choices: readonly GraphSignalChoice[];
  readonly onMeasures: (measures: GraphMeasures) => void;
};

const GraphDetailContext = createContext<Detail | undefined>(undefined);

/** What the canvas is given by the layer above it, to spread on the canvas. Nothing where there is none: a canvas of another page asks for no cards and no signals. */
export function useGraphDetail(): CanvasProps | undefined {
  return useContext(GraphDetailContext)?.canvas;
}

/** The choice of the live measures, in the toolbar: only where the picture can have values. */
export function LiveMeasures({ valuesOn }: { readonly valuesOn: boolean }) {
  const detail = useContext(GraphDetailContext);
  return detail === undefined || !valuesOn ? null : (
    <GraphMeasureChoice
      measures={detail.measures}
      choices={detail.choices}
      onChange={detail.onMeasures}
    />
  );
}

type CardProps = {
  readonly model: GraphModel;
  readonly id: string;
  readonly timeZone: string | undefined;
};

/** The model's own picture, for as long as a card is open: the card is drawn by the window's hover host, outside the page, so it follows the model itself and keeps what is open when the picture changes. */
function useCard({ model, id, timeZone }: CardProps) {
  const state = useSyncExternalStore(model.subscribe, model.getSnapshot);
  const say = useMemo(
    () => sayOf(state.ui.zone, timeZone, state.now),
    [state.ui.zone, timeZone, state.now],
  );
  return { state, say, id };
}

function NodeCard(props: CardProps) {
  const { state, say, id } = useCard(props);
  const { scene } = state;
  const inspected = useMemo(
    () => (scene === undefined ? undefined : inspectNode(scene, id)),
    [scene, id],
  );
  if (inspected === undefined) {
    return null;
  }

  const { address } = inspected.node.resource.reference;
  const called = calledOf(inspected.node);
  // The card on the canvas may cut where the resource is, so its hover card says the whole of it.
  const place = address.scope.map((entry) => entry.value).join(' / ');
  return (
    <div className={styles.card} data-graph-card="node">
      <div className={styles.cardHead}>
        <ResourceGlyph
          visual={inspected.visual.visual}
          type={inspected.visual.type}
          fallback={inspected.visual.fallback ?? 'box'}
          size={20}
        />
        <Text variant="title">{called.name}</Text>
        <Text variant="caption" tone="muted">
          {state.kindName(address.type)}
        </Text>
        {called.id === undefined ? null : (
          <Text variant="caption" tone="muted">
            {called.id}
          </Text>
        )}
        {place === '' ? null : (
          <Text variant="caption" tone="muted">
            {place}
          </Text>
        )}
      </div>
      <NodeFactsView facts={inspected.facts} say={say} />
    </div>
  );
}

const edgeTitle = (
  { source, target, edge }: EdgeInspector,
  kindName: (type: string) => string,
): string =>
  INSPECTOR.edgeTitle(
    nameOf(source, kindName),
    relationshipWord(edge.edge.type),
    nameOf(target, kindName),
  );

/** The card of a stub: the mark of its plugin's kind, the kind, and that it is not readable. Nothing else is known of it. */
function StubCard(props: CardProps) {
  const { state, id } = useCard(props);
  const { scene } = state;
  const inspected = useMemo(
    () => (scene === undefined ? undefined : inspectStub(scene, id)),
    [scene, id],
  );
  if (inspected === undefined) {
    return null;
  }

  const kind = state.kindName(inspected.stub.type);
  return (
    <div className={styles.card} data-graph-card="stub">
      <div className={styles.cardHead}>
        <ResourceRef kind={kind} type={inspected.visual.type} state="stub" />
      </div>
      <Marks marks={[{ icon: 'shield-off', ...INSPECTOR.marks.stub }]} focusable={false} />
    </div>
  );
}

/** The card of something that a resource leads to and the connection does not have. */
function MissingCard(props: CardProps) {
  const { state, id } = useCard(props);
  const missing = state.scene?.missing.get(id);
  return missing === undefined ? null : (
    <div className={styles.card} data-graph-card="missing">
      <div className={styles.cardHead}>
        <Text variant="title">{missing.name}</Text>
        <Text variant="caption" tone="muted">
          {missing.kind}
        </Text>
      </div>
      <Marks marks={[{ icon: 'triangle-alert', tone: 'warning', ...MISSING }]} focusable={false} />
      <Text variant="caption">{MISSING.description}</Text>
    </div>
  );
}

/** What the card of a resource says, from the picture that the model holds when the card is asked for: nothing for a resource it does not hold. The card follows the model from then on. */
export function nodeCard(
  model: GraphModel,
  timeZone: string | undefined,
): (id: string) => HoverCardContent | undefined {
  return (id) => {
    const { scene, kindName } = model.getSnapshot();
    const inspected = scene === undefined ? undefined : inspectNode(scene, id);
    if (inspected !== undefined) {
      return {
        label: DISCLOSURE.cardLabel(calledOf(inspected.node).name),
        content: <NodeCard model={model} id={id} timeZone={timeZone} />,
      };
    }

    const missing = scene === undefined ? undefined : inspectMissing(scene, id);
    if (missing !== undefined) {
      return {
        label: DISCLOSURE.cardLabel(missing.missing.name),
        content: <MissingCard model={model} id={id} timeZone={timeZone} />,
      };
    }

    const stub = scene === undefined ? undefined : inspectStub(scene, id);
    return stub === undefined
      ? undefined
      : {
          label: DISCLOSURE.cardLabel(kindName(stub.stub.type)),
          content: <StubCard model={model} id={id} timeZone={timeZone} />,
        };
  };
}

/** The same for the card of a relationship. */
export function edgeCard(
  model: GraphModel,
  timeZone: string | undefined,
): (id: string) => HoverCardContent | undefined {
  return (id) => {
    const { scene, kindName } = model.getSnapshot();
    const inspected = scene === undefined ? undefined : inspectEdge(scene, id);
    return inspected === undefined
      ? undefined
      : {
          label: DISCLOSURE.cardLabel(edgeTitle(inspected, kindName)),
          content: <EdgeCard model={model} id={id} timeZone={timeZone} />,
        };
  };
}

function EdgeCard(props: CardProps) {
  const { state, say, id } = useCard(props);
  const { scene } = state;
  const inspected = useMemo(
    () => (scene === undefined ? undefined : inspectEdge(scene, id)),
    [scene, id],
  );
  if (inspected === undefined) {
    return null;
  }

  return (
    <div className={styles.card} data-graph-card="edge">
      <div className={styles.cardHead}>
        <Text variant="title">{edgeTitle(inspected, state.kindName)}</Text>
        <Text variant="caption" tone="muted">
          {INSPECTOR.relationship}
        </Text>
      </div>
      <EdgeFactsView facts={inspected.facts} say={say} id={id} explain={state.explainEdge} />
    </div>
  );
}

/** The subjects of the cards in view that the signals may be asked about: resources that exist now and were observed, as the picture holds them. */
function subjectsOf(
  byId: Scene<GraphResource>['byId'] | undefined,
  ids: readonly string[],
): readonly GraphSignalSubject[] {
  const subjects: GraphSignalSubject[] = [];
  for (const id of ids) {
    const node = byId?.get(id);
    if (node?.state === 'live' && !node.unobserved && !node.unresolved) {
      subjects.push({ id, resource: node.resource });
    }
  }

  return subjects;
}

type Props = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly timeZone: string | undefined;
  readonly children: ReactNode;
};

/**
 * Wraps what draws the canvas of Explore. The canvas is given the functions of its cards (while the picture is one picture: a comparison has two times, and its cards would say neither) and, while the picture can have values and the person chose measures, the report of the
 * cards in view. Nothing is asked of the signals for a card that is not in view, or at all while the picture is not a current flow of live status or no measure is chosen; the demand hook paces and bounds what is asked.
 */
export function GraphDetailLayer({ model, state, timeZone, children }: Props) {
  const [measures, setMeasures] = useState<GraphMeasures>([]);
  const [choices, setChoices] = useState<readonly GraphSignalChoice[]>([]);
  const [visible, setVisible] = useState<readonly string[]>([]);
  const cards = state.request.compare === undefined;
  // Each function is one authority for the cards it draws: a new one closes the card that is open, so they change with the model and the zone alone, never with the picture.
  const renderNodeHover = useMemo(() => nodeCard(model, timeZone), [model, timeZone]);
  const renderEdgeHover = useMemo(() => edgeCard(model, timeZone), [model, timeZone]);

  const asking = state.valuesOn && (measures === 'catalog' || measures.length > 0);
  const detail = useMemo<Detail>(
    () => ({
      canvas: {
        onVisibleNodes: asking ? setVisible : undefined,
        ...(cards ? { renderNodeHover, renderEdgeHover } : {}),
      },
      measures,
      choices,
      onMeasures: setMeasures,
    }),
    [asking, cards, renderNodeHover, renderEdgeHover, measures, choices],
  );

  const byId = state.scene?.byId;
  const subjects = useMemo(
    () => (asking ? subjectsOf(byId, visible) : []),
    [asking, byId, visible],
  );
  // The thresholds that the plugin declared for the cards in view, to paint a value that is above its own: they are declarations, and never part of what is asked.
  const thresholds = useMemo<GraphSignalThresholds>(() => {
    const held = new Map<
      string,
      { readonly subject: GraphSignalSubject; readonly metrics: ReadonlyMap<string, GraphChipHint> }
    >();
    for (const subject of subjects) {
      const metrics = byId?.get(subject.id)?.signalAlerts;
      if (metrics?.size !== undefined && metrics.size > 0) {
        held.set(subject.id, { subject, metrics });
      }
    }

    return held;
  }, [subjects, byId]);
  return (
    <GraphDetailContext.Provider value={detail}>
      {children}
      <GraphSignalObserver
        subjects={subjects}
        measures={measures}
        thresholds={thresholds}
        enabled={asking}
        onValues={model.hearValues}
        onChoices={setChoices}
      />
    </GraphDetailContext.Provider>
  );
}
