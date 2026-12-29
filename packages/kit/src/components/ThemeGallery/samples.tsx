import { useId, useRef, useState, type ReactNode } from 'react';
import { THEME_TOKEN_PREFIX } from '../../generated/themePalettes';
import { COLOR_ROLES } from '../../generated/tokenNames';
import { dataColorVar, DATA_COLORS } from '../../theme/dataColor';
import { tokenVar } from '../../theme/tokenVar';
import type { EditorSyntaxRole } from '../CodeEditor';
import { SYNTAX_ROLES } from '../CodeEditor/syntax';
import { Button } from '../Button';
import { DiffView, diffRecords, type DiffEnd } from '../DiffView';
import { Field } from '../Field';
import {
  GraphCanvas,
  type CanvasEdge,
  type GraphKind,
  type CanvasNode,
  type GraphView,
} from '../GraphCanvas';
import { Icon } from '../Icon';
import { SegmentedControl } from '../SegmentedControl';
import { TextInput } from '../TextInput';
import type { ThemeGalleryDefinition } from './paint';
import styles from './ThemeGallery.module.css';

function Tile({ title, children }: { readonly title: string; readonly children: ReactNode }) {
  return (
    <section className={styles.tile} data-ov-area="content" aria-label={title}>
      <h3 className={styles.heading}>{title}</h3>
      {children}
    </section>
  );
}

const code = [
  [['// Launch a service', 'comment']],
  [['@managed', 'annotation']],
  [
    ['let', 'keyword'],
    [' '],
    ['app', 'variable'],
    [':', 'operator'],
    [' '],
    ['Service', 'type'],
    [' = ', 'operator'],
    ['launch', 'function'],
    ['('],
  ],
  [
    ['  { '],
    ['name', 'key'],
    [': ', 'operator'],
    ['"gateway"', 'string'],
    [', '],
    ['replicas', 'key'],
    [': ', 'operator'],
    ['3', 'number'],
    [' }'],
  ],
  [[')']],
] as const satisfies ReadonlyArray<ReadonlyArray<readonly [text: string, role?: EditorSyntaxRole]>>;

// Monaco's theme is global. Draw the preview with the same syntax roles without opening an editor or changing its theme.
export function EditorSample({ syntaxStyle }: Pick<ThemeGalleryDefinition, 'syntaxStyle'>) {
  return (
    <Tile title="Code editor">
      <pre className={styles.editor} data-ov-selectable>
        <code>
          {code.map((line, row) => (
            <span className={styles.codeLine} key={row}>
              <span className={styles.lineNumber} aria-hidden="true">
                {row + 1}
              </span>
              <span>
                {line.map(([text, role], column) => {
                  if (role === undefined) {
                    return text;
                  }

                  const style = syntaxStyle?.[`syntax-${role}`];
                  return (
                    <span
                      key={column}
                      className={styles.ink}
                      style={{ '--_ink': SYNTAX_ROLES[role] }}
                      data-bold={style?.includes('bold') ? '' : undefined}
                      data-italic={style?.includes('italic') ? '' : undefined}
                      data-underline={style?.includes('underline') ? '' : undefined}
                    >
                      {text}
                    </span>
                  );
                })}
              </span>
            </span>
          ))}
        </code>
      </pre>
    </Tile>
  );
}

const ansiRoles = COLOR_ROLES.filter((role) => role.startsWith('ansi-'));

export function TerminalSample() {
  return (
    <Tile title="Terminal">
      <div className={styles.terminal} data-ov-selectable>
        <code>
          $ show-palette <span className={styles.cursor}>_</span>
        </code>
        <ul className={styles.ansi} role="list" aria-label="ANSI colors">
          {ansiRoles.map((role) => (
            <li
              className={styles.ink}
              key={role}
              style={{ '--_ink': tokenVar(`${THEME_TOKEN_PREFIX}${role}`) }}
            >
              {role.slice('ansi-'.length)}
            </li>
          ))}
        </ul>
        <code>
          <span className={styles.terminalSelected}>Selected</span>{' '}
          <span className={styles.terminalInactive}>Inactive</span>
        </code>
      </div>
    </Tile>
  );
}

const chartHeight = {
  blue: 52,
  green: 43,
  amber: 34,
  red: 18,
  purple: 62,
  cyan: 38,
  gray: 27,
} as const;

export function ChartSample() {
  return (
    <Tile title="Chart">
      <div className={styles.chart}>
        <svg viewBox="0 0 274 92" role="img" aria-label="Bar chart with seven series">
          <path className={styles.chartGrid} d="M10 26H268 M10 48H268 M10 68H268" />
          <path className={styles.chartAxis} d="M10 8V86H268" />
          {DATA_COLORS.map((hue, index) => (
            <g key={hue}>
              <rect
                x={18 + index * 36}
                y={86 - chartHeight[hue]}
                width="26"
                height={chartHeight[hue]}
                fill={dataColorVar(hue)}
              />
              <text x={31 + index * 36} y={82} textAnchor="middle" className={styles.barValue}>
                {chartHeight[hue]}
              </text>
            </g>
          ))}
        </svg>
        <ul className={styles.chartLegend} role="list" aria-label="Chart series">
          {DATA_COLORS.map((hue) => (
            <li
              key={hue}
              style={{
                '--_tint': tokenVar(`${THEME_TOKEN_PREFIX}tint-${hue}`),
                '--_hue': dataColorVar(hue),
              }}
            >
              {hue}
            </li>
          ))}
        </ul>
      </div>
    </Tile>
  );
}

const graphTimes = [
  { value: 'live', label: 'Live' },
  { value: 'past', label: 'Past' },
] as const;
const graphNouns = {
  node: { noun: 'resource', plural: 'resources' },
  edge: { noun: 'connection', plural: 'connections' },
} as const;
const graphKinds = {
  service: { label: 'Service', hue: 'blue', glyph: 'box' },
  store: { label: 'Store', hue: 'purple', glyph: 'database' },
  worker: { label: 'Worker', hue: 'cyan', glyph: 'server' },
} as const satisfies Readonly<Record<string, GraphKind>>;
const graphNodes = [
  { id: 'gateway', kind: 'service', label: 'Gateway', step: 0, state: 'present' },
  { id: 'cache', kind: 'store', label: 'Cache', step: 1, state: 'present' },
  { id: 'worker', kind: 'worker', label: 'Worker', step: 1, state: 'last-seen' },
  { id: 'index', kind: 'store', label: 'Index', step: 1, state: 'present' },
] as const satisfies readonly CanvasNode[];
const graphEdges = [
  { id: 'uses', from: 'gateway', to: 'cache', state: 'present' },
  { id: 'dispatches', from: 'gateway', to: 'worker', state: 'unavailable' },
  { id: 'reads', from: 'gateway', to: 'index', state: 'present' },
] as const satisfies readonly CanvasEdge[];

export function GraphSample() {
  const [node, setNode] = useState<string | undefined>('cache');
  const [time, setTime] = useState<(typeof graphTimes)[number]['value']>('live');
  const [view, setView] = useState<GraphView>('graph');
  return (
    <Tile title="Graph">
      <div className={styles.graphOptions}>
        <SegmentedControl
          label="Graph time"
          options={graphTimes}
          value={time}
          onValueChange={setTime}
        />
      </div>
      <div className={styles.graph}>
        <GraphCanvas
          label="Example resource graph"
          state="ready"
          nodes={graphNodes}
          edges={graphEdges}
          kinds={graphKinds}
          nouns={graphNouns}
          steps={1}
          centreId="gateway"
          selectedId={node}
          onSelect={setNode}
          time={time}
          view={view}
          onViewChange={setView}
        />
      </div>
    </Tile>
  );
}

const before: DiffEnd = { label: 'Before', at: '1764576000000000', state: 'present' };
const after: DiffEnd = { label: 'After', at: '1764662400000000', state: 'present' };
const groups = [
  {
    id: 'settings',
    title: 'Settings',
    ...diffRecords({ replicas: 2 }, { replicas: 3 }, { code: true }),
  },
];

export function DiffSample() {
  return (
    <Tile title="Diff">
      <pre className={styles.patch} aria-label="Source changes" data-ov-selectable>
        <code>
          <del>− replicas: 2</del>
          <ins>+ replicas: 3</ins>
        </code>
      </pre>
      <DiffView
        aria-label="Example settings comparison"
        zone="utc"
        state="ready"
        before={before}
        after={after}
        groups={groups}
      />
    </Tile>
  );
}

export function StateSample() {
  const [target, setTarget] = useState('');
  const [retries, setRetries] = useState('8');
  return (
    <Tile title="Selection and focus">
      <ul className={styles.states}>
        <li className={styles.activeSelection}>Active selection</li>
        <li className={styles.inactiveSelection}>Inactive selection</li>
        <li className={styles.focused}>Keyboard focus</li>
      </ul>
      <div className={styles.fields}>
        <Field
          label="Target name"
          layout="stacked"
          message={target.trim() ? undefined : { kind: 'error', text: 'Enter a target name.' }}
        >
          <TextInput value={target} onValueChange={setTarget} />
        </Field>
        <Field
          label="Retry limit"
          layout="stacked"
          message={
            Number(retries) > 5
              ? { kind: 'warning', text: 'More than five retries may delay work.' }
              : undefined
          }
        >
          <TextInput value={retries} onValueChange={setRetries} />
        </Field>
      </div>
    </Tile>
  );
}

// Show all three layers at once for a screenshot, without portals, a modal, or an automatic focus change.
export function OverlaySamples() {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const [result, setResult] = useState<string>();
  const close = (message: string) => {
    setResult(message);
    trigger.current?.focus();
  };

  return (
    <div className={styles.overlays}>
      <Tile title="Menu">
        <menu className={styles.menu} data-ov-area="floating" aria-label="Resource commands">
          <li>
            <button
              type="button"
              tabIndex={0}
              className={styles.menuSelected}
              ref={trigger}
              aria-haspopup="dialog"
              aria-describedby={`${id}-tip`}
              onClick={() => {
                setResult(undefined);
              }}
            >
              <Icon name="external-link" size={12} />
              Open details
            </button>
          </li>
          <li>
            <a href={`#${id}-tip`} tabIndex={0}>
              <Icon name="info" size={12} />
              Usage notes
            </a>
          </li>
          <li>
            <Button icon="archive" size="compact" disabledReason="Read-only resource">
              Archive
            </Button>
          </li>
        </menu>
      </Tile>
      <Tile title="Tooltip">
        <div className={styles.tooltip} data-ov-area="floating" role="tooltip" id={`${id}-tip`}>
          <strong>
            <Icon name="info" size={16} />
            Open details
          </strong>
          <span>Review resource settings before applying changes.</span>
        </div>
      </Tile>
      <Tile title="Dialog">
        {result === undefined ? (
          <dialog open className={styles.dialog} data-ov-area="floating" aria-label="Save changes">
            <strong>Save changes</strong>
            <p>Apply these settings to the resource.</p>
            <div className={styles.actions}>
              <Button
                size="compact"
                onClick={() => {
                  close('Changes discarded.');
                }}
              >
                Cancel
              </Button>
              <Button
                size="compact"
                variant="primary"
                onClick={() => {
                  close('Changes saved.');
                }}
              >
                Save
              </Button>
            </div>
          </dialog>
        ) : (
          <p className={styles.detail} role="status">
            {result}
          </p>
        )}
      </Tile>
    </div>
  );
}
