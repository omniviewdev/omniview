// The one row over a log and over a terminal, in a box as wide as the probe asks for (panel-rows-probe.mjs): the product's rows with invented sessions. `window.__rows.draw` draws a case and answers once it is on screen.
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import { ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
// oxlint-disable-next-line no-restricted-imports -- the kit's own feed for tests, which its entries do not have
import { SyntheticFeed } from '../../../packages/kit/src/components/LogView/syntheticFeed';
import { addListener, tellAll } from '../../listen';
import type { Session } from '../core/panel';
import type { TabContext } from '../core/tabs';
import { PanelProvider } from '../panel/context';
import { useSession } from '../panel/hooks';
import type { LogFeedHandle } from '../panel/logs/feed';
import { LogSession } from '../panel/logs/LogSession';
import type { LogReopened } from '../panel/logs/LogStreams';
import { useOtherPage } from '../panel/SessionPlace';
import { GoneSession } from '../panel/SessionRow';
import { TerminalRow } from '../panel/terminal/TerminalRow';
import { BodyFrame, staticPanel } from '../panel/testing';
import { staticTabs } from '../testing';
import { EnvironmentsContext } from '../organization/environment';

type Case = {
  readonly kind: 'log' | 'terminal' | 'gone';
  readonly width: number;
  /** The name of the connection; none: a shell of this computer. */
  readonly name?: string;
  /** The page is of another connection. */
  readonly other?: boolean;
  /** How a terminal stands. */
  readonly state?: 'running' | 'exited' | 'taken' | 'free' | 'failed';
  readonly paired?: boolean;
  /** How many sources a log has. */
  readonly sources?: number;
  /** The log can be read since a time and as it was before. */
  readonly reads?: boolean;
  /** The environment of the connection is not known at first: `__rows.tell` says it. */
  readonly late?: boolean;
  /** Nobody can read whether it is production. */
  readonly unknown?: boolean;
  /** The log is read as it was before. */
  readonly previous?: boolean;
};

const LANES = {
  running: { words: '', note: '' },
  exited: { words: 'Exited with code 7', note: 'Input is off. Its output stays readable here.' },
  taken: {
    words: 'Taken over by another tab',
    note: 'Input is off. The shell keeps running in the tab that took it.',
  },
  free: {
    words: 'The tab that took this terminal has closed',
    note: 'The shell keeps running until its lease ends.',
  },
  failed: { words: 'Failed', note: 'The connection to the terminal was lost.' },
} as const;
const contextOf = (name: string): TabContext => ({
  plugin: { id: 'acme', name: 'Acme' },
  connection: { id: name, name, visual: `connection:acme/${name}` },
});
const PRODUCTION = { word: 'Production', production: true };
const UNKNOWN = { word: 'Not known here', doubt: 'unread' } as const;
const nothing = () => undefined;
const reopened = (): LogReopened => ({ status: 'reopened' });
const MENU = {
  'data-ov-menu': 'rows',
  'data-ov-menu-mode': 'dropdown',
  'data-ov-menu-label': 'Terminal actions',
} as const;

function feedOf({ sources = 1, reads = true }: Case): LogFeedHandle {
  const feed = new SyntheticFeed({ rate: 0 });
  feed.push(
    Array.from({ length: 40 }, (_, index) =>
      feed.line(`request ${String(index)} done`, index % 9 === 0 ? 'warn' : 'info'),
    ),
  );
  const status = {
    ...feed.getSnapshot(),
    sources: Array.from({ length: sources }, (_, index) => ({
      id: `s${String(index)}`,
      label: `checkout-api-6c694bb868-vb54${String(index)}/app`,
      state: 'streaming' as const,
      selected: true,
    })),
    options: reads ? { since: { label: 'Since' }, previous: { label: 'Previous container' } } : {},
  };
  return {
    subscribe: (listener) => feed.subscribe(listener),
    read: (max) => feed.read(max),
    stats: () => feed.stats(),
    getSnapshot: () => status,
    close: nothing,
    pause: nothing,
    resume: nothing,
  };
}

function Shown({ session, feed, given }: { session: Session; feed: LogFeedHandle; given: Case }) {
  const other = useOtherPage(session.context);
  const { kind, state = 'running' } = given;
  if (kind === 'gone') {
    return (
      <GoneSession session={session} icon="square-terminal" title="Gone" hint="Of last time" />
    );
  }

  return kind === 'log' ? (
    <LogSession
      label={session.title}
      title={session.title}
      scope={session.scope}
      context={session.context}
      session={session.id}
      feed={feed}
      previous={given.previous}
      reopen={given.reads === false ? undefined : reopened}
    />
  ) : (
    <TerminalRow
      session={session}
      other={other}
      lane={LANES[state]}
      onTakeBack={state === 'free' ? nothing : undefined}
      onRestart={state === 'exited' || state === 'failed' ? nothing : undefined}
      shows={other === undefined ? undefined : session.context?.connection?.name}
      onShow={nothing}
      menu={MENU}
      selected={false}
      copied={false}
      finding={false}
      platform="mac"
      onFind={nothing}
      onClear={nothing}
      onCopy={nothing}
      onRename={nothing}
      onSplit={nothing}
    />
  );
}

function Body({ id, ...rest }: { id: string; feed: LogFeedHandle; given: Case }) {
  const session = useSession(id);
  return session === undefined ? null : <Shown session={session} {...rest} />;
}

const rootElement = document.getElementById('root');
if (rootElement === null) {
  throw new Error('the page has no root');
}

const root = createRoot(rootElement);
let drawn = 0;
let told = true;
const listeners = new Set<() => void>();

/** The environment comes. */
function tell() {
  told = true;
  tellAll(listeners);
}

/** Draws a case in a page of its own, so that nothing is left of the one before. */
function draw(given: Case) {
  drawn += 1;
  told = given.late !== true;
  const { kind, name, other = false, paired = false, width } = given;
  const context = name === undefined ? undefined : contextOf(name);
  const panel = {
    ...staticPanel({
      open: true,
      tools: [
        { id: 'terminal', label: 'Terminal', icon: 'square-terminal', order: 10 },
        { id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 },
      ],
      sessions: ['terminal', 'logs'].map((tool) => ({
        tool,
        title: name === undefined ? 'zsh' : 'checkout-api-6c694bb868-vb542/app',
        scope: '',
        state: 'running' as const,
        ...(context === undefined ? {} : { context }),
      })),
    }),
  };
  const environments = {
    of: () => (told ? (given.unknown === true ? UNKNOWN : PRODUCTION) : undefined),
    follow: (_: string, __: string, listener: () => void) => addListener(listeners, listener),
  };
  if (paired) {
    panel.store.showBeside('logs', 'terminal');
  }

  const { sessions } = panel.store.getSnapshot();
  const id =
    Object.values(sessions).find(({ tool }) => tool === (kind === 'log' ? 'logs' : 'terminal'))
      ?.id ?? '';
  const page = other ? contextOf('kind-pnl-stage') : context;
  const tabs = staticTabs(
    [
      {
        title: 'Instances',
        icon: 'box',
        path: ['Instances'],
        ...(page === undefined ? {} : { context: page }),
      },
    ],
    0,
  );
  const feed = feedOf(given);
  const at = (size: number) => (
    <ThemeProvider themeId="dark" key={drawn}>
      <EnvironmentsContext value={environments}>
        <PanelProvider panel={panel}>
          <BodyFrame tabs={tabs}>
            <div data-fixture="box" data-kind={kind} style={{ '--_width': `${String(size)}px` }}>
              <div data-fixture="body">
                <Body id={id} feed={feed} given={given} />
              </div>
            </div>
          </BodyFrame>
        </PanelProvider>
      </EnvironmentsContext>
      <TooltipHost />
    </ThemeProvider>
  );
  const show = (size: number) => {
    flushSync(() => {
      root.render(at(size));
    });
  };

  show(width);
  return show;
}

Object.assign(globalThis, { __rows: { draw, tell } });
