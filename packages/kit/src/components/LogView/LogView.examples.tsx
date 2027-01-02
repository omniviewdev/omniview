import {
  createPushLogFeed,
  LogView,
  type LogFeedDimension,
  type LogFeedLine,
  type LogFeedSource,
} from '@omniviewdev/kit';
import { useEffect, useState, type ReactElement, type ReactNode } from 'react';
import { ExampleStage } from '../../shared/ExampleStage';
import styles from './LogView.examples.module.css';
import { SyntheticFeed, type SyntheticFeedOptions } from './syntheticFeed';

// The lines of every example are neutral and made from a seed (syntheticFeed.ts), with a clock that does not move, so an example is the same on every
// visit. The two that stream use the real clock and a modest rate: the parts page mounts every example at once.
const FIXED_CLOCK = () => Date.UTC(2024, 0, 15, 10, 30, 0);

function Stage({ children }: { readonly children: ReactNode }) {
  return <ExampleStage boxClass={styles.stage}>{children}</ExampleStage>;
}

/**
 * The session behind one example: its feed, what streams into it, and what the example does to it. It is the CHILD of the stage, so all of it begins when the stage mounts it (when the
 * example comes near the screen) and not when the page mounts every example: an example then shows the same however long it waited offscreen, and one that nobody scrolled to makes
 * no 20,000-line fixture and starts no stream. The feed is made once and is the same while the example is mounted; `stream` runs it at its rate and `script` does what the example
 * shows to it (it returns what undoes it), and both end when the example unmounts. `make` and `script` are written outside the component so that they are the same functions on every render.
 */
function Session({
  make,
  stream = false,
  script,
  children,
}: {
  readonly make: () => SyntheticFeed;
  readonly stream?: boolean;
  readonly script?: ((feed: SyntheticFeed) => () => void) | undefined;
  readonly children: (feed: SyntheticFeed) => ReactElement;
}) {
  const [feed] = useState(make);
  useEffect(() => {
    if (stream) {
      feed.start();
    }

    const undo = script?.(feed);
    return () => {
      undo?.();
      if (stream) {
        feed.stop();
      }
    };
  }, [feed, stream, script]);
  return children(feed);
}

function made(lines: number, options: SyntheticFeedOptions = {}): SyntheticFeed {
  const feed = new SyntheticFeed({ clock: FIXED_CLOCK, ...options });
  feed.emit(lines);
  return feed;
}

const makeStreaming = () => made(200, { rate: 20, clock: () => Date.now() });

/** A session that is running: 200 lines to start from, then about 20 a second. It follows the end of the log; scroll up and the strip offers the way back. */
export const Streaming = () => (
  <Stage>
    <Session make={makeStreaming} stream>
      {(feed) => <LogView label="worker-0 · app" feed={feed} />}
    </Session>
  </Stage>
);

const makeStarting = () => new SyntheticFeed({ state: 'starting' });

/** A log with no stream behind it yet: the feed is connecting. */
export const Starting = () => (
  <Stage>
    <Session make={makeStarting}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} />}
    </Session>
  </Stage>
);

const makeWaiting = () => new SyntheticFeed({ clock: FIXED_CLOCK });

/** Connected, and no line has come. */
export const WaitingForLines = () => (
  <Stage>
    <Session make={makeWaiting}>{(feed) => <LogView label="worker-0 · app" feed={feed} />}</Session>
  </Stage>
);

const makePaused = () => made(120);
/** The pause comes after the view has read the 120 lines, whenever the view mounted: the 340 that come after it are held. */
const pauseAfterTheFirstRead = (feed: SyntheticFeed) =>
  feed.whenDrained(() => {
    feed.pause();
    feed.emit(340);
  });

/** The feed is paused after 120 lines were read: nothing more is read, the list stands still, and the strip says how many lines are waiting and offers Resume. */
export const Paused = () => (
  <Stage>
    <Session make={makePaused} script={pauseAfterTheFirstRead}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} />}
    </Session>
  </Stage>
);

const makeEnded = () => {
  const ended = made(80);
  ended.setState('ended');
  return ended;
};

/** The stream ended on its own: the log is what it was, and there is no end to follow. */
export const Ended = () => (
  <Stage>
    <Session make={makeEnded}>{(feed) => <LogView label="worker-0 · app" feed={feed} />}</Session>
  </Stage>
);

const makeFailed = () => {
  const failed = made(60);
  failed.setState('failed', {
    stage: 'source',
    source: 'source/main',
    message: 'connection reset by peer',
  });
  return failed;
};

/** The stream failed after it had run: the lines stay, one notice at the foot of them says what stopped and why. */
export const Failed = () => (
  <Stage>
    <Session make={makeFailed}>{(feed) => <LogView label="worker-0 · app" feed={feed} />}</Session>
  </Stage>
);

const makeFailedBeforeAnyLine = () => {
  const failed = new SyntheticFeed({ state: 'starting' });
  failed.setState('failed', { stage: 'create', message: 'The plugin is not running' });
  return failed;
};

/** The stream failed before a line came: the notice is the body of the log. */
export const FailedBeforeAnyLine = () => (
  <Stage>
    <Session make={makeFailedBeforeAnyLine}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} />}
    </Session>
  </Stage>
);

// One line for each of the six levels, quietest to loudest, as a producer says them; then the lines that say none, whose level the view reads from the text (a word at the start, a JSON field, a bracket). The lines carry their own times,
// so the example is the same on every visit.
const LEVELS_AT = (second: number, millis: number): string =>
  `2024-01-15T10:30:${String(second).padStart(2, '0')}.${String(millis).padStart(3, '0')}Z`;
const LEVEL_LINES: readonly LogFeedLine[] = [
  {
    seq: 1,
    source: '',
    timestamp: LEVELS_AT(0, 120),
    level: 'trace',
    text: 'enter checkout.Reserve cart=91c2 items=3',
  },
  {
    seq: 2,
    source: '',
    timestamp: LEVELS_AT(0, 124),
    level: 'debug',
    text: 'cache lookup key=cart-91c2 hit=false',
  },
  {
    seq: 3,
    source: '',
    timestamp: LEVELS_AT(0, 310),
    level: 'info',
    text: 'reserved 3 items for order 4412',
  },
  {
    seq: 4,
    source: '',
    timestamp: LEVELS_AT(1, 940),
    level: 'warn',
    text: 'payment gateway took 1850ms (budget 1000ms)',
  },
  {
    seq: 5,
    source: '',
    timestamp: LEVELS_AT(2, 60),
    level: 'error',
    text: 'upstream error: code = Unavailable desc = connection reset by peer',
  },
  {
    seq: 6,
    source: '',
    timestamp: LEVELS_AT(2, 75),
    level: 'fatal',
    text: 'cannot open the ledger: disk full, shutting down',
  },
  {
    seq: 7,
    source: '',
    timestamp: LEVELS_AT(3, 10),
    level: undefined,
    text: 'TRACE leave checkout.Reserve in 4ms',
  },
  {
    seq: 8,
    source: '',
    timestamp: LEVELS_AT(3, 12),
    level: undefined,
    text: '{"level":"debug","msg":"retry budget left","left":2}',
  },
  {
    seq: 9,
    source: '',
    timestamp: LEVELS_AT(3, 15),
    level: undefined,
    text: '2024-01-15T10:30:03Z [WARN] retrying payment in 2s',
  },
  {
    seq: 10,
    source: '',
    timestamp: LEVELS_AT(4, 200),
    level: undefined,
    text: 'FATAL: out of memory',
  },
  {
    seq: 11,
    source: '',
    timestamp: LEVELS_AT(4, 201),
    level: undefined,
    text: 'panic: runtime error: index out of range [3] with length 3',
  },
  {
    seq: 12,
    source: '',
    timestamp: LEVELS_AT(4, 450),
    level: undefined,
    text: 'a plain line that says no level',
  },
];

function LevelsSession() {
  const [feed] = useState(() => {
    const pushed = createPushLogFeed();
    pushed.push(LEVEL_LINES);
    return pushed;
  });
  return <LogView label="orders-api · every level" feed={feed} />;
}

/**
 * Every level of the log, quietest to loudest: trace, debug, info, warn, error and fatal each have a glyph, a word and a colour of their own, and fatal stands over an error (a bolder word, a stronger edge and the error tint across the
 * row). The last six lines say no level: the view reads it from the text of the first five (a word at the start, a JSON field, a bracket, `FATAL` and `panic` as fatal), and the sixth has none and counts as info. The level choice keeps
 * the lines at or above it: Debug+ drops trace, Info+ drops debug as well, Warn+ keeps the three that ask for attention and Error+ the error and the fatal.
 */
export const AllLevels = () => (
  <Stage>
    <LevelsSession />
  </Stage>
);

const makeSearch = () => made(400);

/** A search with matches: the count is inside the field, the matches are marked, the current line has the accent. Enter and Shift+Enter step through them. */
export const Search = () => (
  <Stage>
    <Session make={makeSearch}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} defaultQuery="ms" />}
    </Session>
  </Stage>
);

const makeDropped = () => made(12);
/** The gap is reported after the view has read the 12 lines, whenever the view mounted: the marker stands between them and the five that follow. */
const dropAfterTheFirstRead = (feed: SyntheticFeed) =>
  feed.whenDrained(() => {
    feed.drop(1250);
    feed.emit(5);
  });

/** The feed dropped lines (the reader was too slow, or the view was hidden): a marker stands where they would have been. */
export const DroppedLines = () => (
  <Stage>
    <Session make={makeDropped} script={dropAfterTheFirstRead}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} />}
    </Session>
  </Stage>
);

const makeLongLines = () => {
  const long = new SyntheticFeed({ clock: FIXED_CLOCK, seed: 7 });
  long.push([
    long.line(`${'key=value '.repeat(60)}end of a very long line`, 'info'),
    long.line('a short line', 'info'),
    long.line(`${'payload '.repeat(80)}`, 'warn'),
  ]);
  long.emit(60);
  return long;
};

/** Lines wider than the list scroll sideways; the rows stay one line high. */
export const LongLines = () => (
  <Stage>
    <Session make={makeLongLines}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} />}
    </Session>
  </Stage>
);

const makeWrapped = () => {
  const wrapped = new SyntheticFeed({ clock: FIXED_CLOCK, seed: 7 });
  wrapped.emit(40);
  wrapped.push([
    wrapped.line(`${'key=value '.repeat(60)}end of a very long line`, 'info'),
    wrapped.line('a short line', 'info'),
    wrapped.line(`${'payload '.repeat(80)}`, 'warn'),
    wrapped.line(`${'retrying after a timeout; '.repeat(20)}giving up`, 'error'),
  ]);
  wrapped.emit(3);
  return wrapped;
};

/** `wrap`: a line wider than the list breaks onto as many rows as its characters make, instead of scrolling sideways, and a line that fits is the row it was. Resize the window and the rows follow, with the line you were reading kept in place. */
export const WrappedLines = () => (
  <Stage>
    <Session make={makeWrapped}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} wrap />}
    </Session>
  </Stage>
);

const makeExcerpt = () => {
  const feed = new SyntheticFeed({ clock: FIXED_CLOCK, seed: 7 });
  feed.emit(30);
  feed.push([feed.line('cannot reach the database: no such host', 'error')]);
  feed.setState('ended');
  return feed;
};

/** `excerpt`: the last lines of a log as a part of another page, without the controls of the whole view. It is as high as its lines, here up to 10 rows, and starts at the last one. */
export const Excerpt = () => (
  <Stage>
    <Session make={makeExcerpt}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} excerpt={10} wrap />}
    </Session>
  </Stage>
);

/** `oneRow`: everything the view says besides its lines in one row, and the numbers in an element of the host's. */
export const OneRow = () => {
  const [status, setStatus] = useState<Element | null>(null);
  return (
    <Stage>
      <Session make={makeExcerpt}>
        {(feed) => (
          <LogView label="worker-0 · app" feed={feed} oneRow={{ start: 'worker-0', status }} />
        )}
      </Session>
      <div ref={setStatus} />
    </Stage>
  );
};

// A payload of some 12,000 characters: more than 50 rows at the width of any stage, so the line is cut. It is made, not drawn at random, so that the example is the same on every visit.
const PAYLOAD = JSON.stringify(
  Array.from({ length: 600 }, (_, index) => ({ id: index, ok: index % 7 !== 0 })),
);

const makeCapped = () => {
  const capped = new SyntheticFeed({ clock: FIXED_CLOCK, seed: 11 });
  capped.emit(24);
  capped.push([capped.line(`payload ${PAYLOAD}`, 'info')]);
  capped.emit(4);
  return capped;
};

/** A line of more than 50 rows shows its first 50 and "Show more": the control is a Tab stop, expands that one line, and "Show less" cuts it again. The expansion is kept while the line is in the buffer. */
export const WrappedCappedLine = () => (
  <Stage>
    <Session make={makeCapped}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} wrap />}
    </Session>
  </Stage>
);

const makeWide = () => {
  const wide = new SyntheticFeed({ clock: FIXED_CLOCK, seed: 13 });
  wide.emit(24);
  wide.push([
    wide.line('デプロイが完了しました。'.repeat(14), 'info'),
    wide.line('id\tvalue\tnote\t'.repeat(30), 'info'),
    wide.line(`${'e\u0301'.repeat(120)} 🙂`.repeat(3), 'warn'),
  ]);
  wide.emit(4);
  return wide;
};

/** Characters that are not one cell wide (wide, a tab, a combining mark) are the lines the list asks the browser for the height of, once, when the line first mounts; every other line's height is computed from its length. */
export const WrappedWideCharacters = () => (
  <Stage>
    <Session make={makeWide}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} wrap />}
    </Session>
  </Stage>
);

const makeSources = () =>
  made(200, {
    sources: [
      { id: 'orders-7d8c6f49b-f8q4m/app', label: 'app' },
      { id: 'orders-7d8c6f49b-f8q4m/sidecar', label: 'sidecar' },
      // No label: the id is the name, and it is cut from its start so that the end, which tells it from the others, stays.
      { id: 'orders-7d8c6f49b-f8q4m/init-migrations' },
    ],
  });

/** A session that follows several sources (an application's processes): a Source column says which one wrote each line, in a chip whose swatch has the hue of the source's own place in the series (the sources carry no labels to group them by). The view shows the lines in the order of their clocks. */
export const Sources = () => (
  <Stage>
    <Session make={makeSources}>
      {(feed) => <LogView label="orders · all containers" feed={feed} />}
    </Session>
  </Stage>
);

const GROUPS = [
  'orders-7d8c6f49b-f8q4m',
  'orders-7d8c6f49b-x2k9z',
  'orders-7d8c6f49b-t5w8c',
] as const;
const PARTS = ['app', 'sidecar'] as const;
/** A service that runs in three places, two processes in each: the label is the full name, and the labels hold the values the column says, in the key order part, group, which the feed's own declaration puts right. */
const SERVICE: readonly LogFeedSource[] = GROUPS.flatMap((group) =>
  PARTS.map((part) => ({
    id: `${group}/${part}`,
    label: `${group}/${part}`,
    labels: { part, group },
  })),
);
const SERVICE_DIMENSIONS: readonly LogFeedDimension[] = [
  { key: 'group', label: 'Group' },
  { key: 'part', label: 'Part' },
];

const makeOrdered = () => made(300, { sources: SERVICE, dimensions: SERVICE_DIMENSIONS });

/**
 * Several sources. The Source column says the values of the dimensions that vary, the group and the part, with one hue for each group (the first dimension the feed declares): the three groups start alike, and the column leaves out what they share, so it says the
 * word that tells them apart; the whole label is the tip of the name, and a copy says it too.
 */
export const SourcesInOrder = () => (
  <Stage>
    <Session make={makeOrdered}>
      {(feed) => <LogView label="orders · all containers" feed={feed} />}
    </Session>
  </Stage>
);

const makeOpening = () => {
  const feed = new SyntheticFeed({ clock: FIXED_CLOCK, sources: SERVICE });
  feed.setOpening({ ready: 0, of: 6 });
  return feed;
};
/** One source after another says that it has caught up, and with the last of them the lines come. */
const catchUp = (feed: SyntheticFeed) => {
  const timers = SERVICE.map((_, index) =>
    setTimeout(
      () => {
        const ready = index + 1;
        feed.setOpening(ready < SERVICE.length ? { ready, of: SERVICE.length } : undefined);
        if (ready === SERVICE.length) {
          feed.emit(120);
        }
      },
      500 * (index + 1),
    ),
  );
  return () => {
    timers.forEach(clearTimeout);
  };
};

/** A log that opens with many sources: its first lines wait for the sources to catch up with what they already held, and the list says how far that is ("Loading the latest lines of 1 of 6 sources…"). */
export const OpeningHold = () => (
  <Stage>
    <Session make={makeOpening} script={catchUp}>
      {(feed) => <LogView label="orders · all containers" feed={feed} />}
    </Session>
  </Stage>
);

const RUNNING: readonly LogFeedSource[] = [
  { id: 'orders/app', label: 'app' },
  { id: 'orders/sidecar', label: 'sidecar' },
];
const JOINING: LogFeedSource = { id: 'orders/migrations', label: 'migrations' };
const REPLAY = [
  'connected to the database',
  'applying 12 migrations',
  'migration 12 applied',
  'finished',
];

const makeJoining = () => made(60, { sources: RUNNING });
/** Half a second after the view has the first 60 lines on screen, a third source joins with what it already held. */
const joinLate = (feed: SyntheticFeed) => {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const cancel = feed.whenDrained(() => {
    timer = setTimeout(() => {
      feed.setSources([...RUNNING, JOINING]);
      feed.push([
        {
          ...feed.line('migrations joined: its latest 4 lines follow', undefined, JOINING.id),
          marker: true,
        },
        ...REPLAY.map((text) => feed.line(text, 'info', JOINING.id)),
      ]);
    }, 500);
  });
  return () => {
    cancel();
    clearTimeout(timer);
  };
};

/** A source that joins after the log began: what it already held is one block after a marker row, which says which source joined and how many lines follow. */
export const SourceJoinsLate = () => (
  <Stage>
    <Session make={makeJoining} script={joinLate}>
      {(feed) => <LogView label="orders · all containers" feed={feed} />}
    </Session>
  </Stage>
);

/** Lines of the formats that the host reads, each with its level and the places that it found in it. */
const READ: ReadonlyArray<readonly [level: LogFeedLine['level'], text: string, spans: string]> = [
  [
    'info',
    '{"ts":"2024-01-15T10:30:00.120Z","level":"info","msg":"request handled","path":"/api/v1/orders","status":200,"took_ms":12.5,"cached":true}',
    'ABHAEBABHAaGABHAHBABHAGIABHAFBABHRBHAGBABHAQCABHAIBABHADDABHAJBABHAEDABHAIBABHAEEABH',
  ],
  [
    'error',
    '{"ts":"2024-01-15T10:30:00.480Z","level":"error","msg":"no room left","err":"write /var/data/orders.db: no space left on device","retry":null}',
    'ABHAEBABHAaGABHAHBABHAHIABHAFBABHOBHAFBABHA0BCABHAHBABHAEEABH',
  ],
  [
    'warn',
    'time=2024-01-15T10:30:01Z level=warn msg="queue is long" depth=412 max=256 wait=1.2s size=3MiB',
    'AEBABHAUGBFBABHAEIBDBABHQFBABHADDBDBABHADDBEBABHAEDBEBABHAED',
  ],
  [
    'info',
    'I0115 10:30:01.204118       1 controller.go:231] "Reconciled" object="shop/orders" duration="18.4ms" replicas=3',
    'ABIAUGHBDBRCABHOGBABHANCBIBABHAICBIBABHABD',
  ],
  [
    'error',
    'E0115 10:30:01.910553       1 reflector.go:147] failed to list: Get "https://10.0.0.1:443/api": dial tcp 10.0.0.1:443: connect: connection refused',
    'ABIAUGHBDBQCABHVaCLMF',
  ],
  [
    'error',
    '10.0.3.17 - - [15/Jan/2024:10:30:02 +0000] "GET /orders/8841?expand=items HTTP/1.1" 500 1843 "-" "curl/8.4.0"',
    'AJFFcGCDEBZCBICCDDBEDBDCBMC',
  ],
  ['info', 'INFO  compiled orders in 812 ms, 2 problems', 'AEULGREGWCKgB'],
  [
    'debug',
    'trace_id=4bf92f3577b34da6a3ce929d0e0e4736 DEBUG cache lookup key=alpha-8841 hit=false',
    'AIBABHAgBFBFIODBABHAKCBDBABHAFE',
  ],
  [undefined, 'served 42 requests, nothing of note', 'HCD'],
];

const makeRead = () => {
  const feed = new SyntheticFeed({ clock: FIXED_CLOCK });
  feed.push(READ.map(([level, text, spans]) => ({ ...feed.line(text, level), spans })));
  return feed;
};

/** What the host reads in a line is colored as in the code editor: JSON, `key=value` pairs, the log of a controller and of a web server. A writer's own colors win, and a plain sentence stays plain but for its numbers. */
export const Highlighted = () => (
  <Stage>
    <Session make={makeRead}>
      {(feed) => <LogView label="worker-0 · app" feed={feed} wrap />}
    </Session>
  </Stage>
);

const makeHidden = () => made(80, { sources: SERVICE, dimensions: SERVICE_DIMENSIONS });

function HiddenSession({ feed }: { readonly feed: SyntheticFeed }) {
  const [hidden, setHidden] = useState<ReadonlySet<string>>(
    () => new Set(SERVICE.map((source) => source.id)),
  );
  return (
    <LogView
      label="orders · all containers"
      feed={feed}
      hiddenSources={hidden}
      onSourcesChange={() => {
        setHidden(new Set());
      }}
    />
  );
}

/**
 * The host hides every source: the lines stay in the view, and the list says that none is from the shown sources and offers Choose sources. The view has no chooser of its own: the host answers the button, and here it
 * shows every source again.
 */
export const HiddenSources = () => (
  <Stage>
    <Session make={makeHidden}>{(feed) => <HiddenSession feed={feed} />}</Session>
  </Stage>
);

// Twenty minutes of a service, a line every five seconds, and a minute of errors in it.
const makeOverTime = () => {
  let now = FIXED_CLOCK();
  const feed = new SyntheticFeed({
    countsBy: 15_000,
    sources: SERVICE,
    dimensions: SERVICE_DIMENSIONS,
    clock: () => now,
  });
  for (let index = 0; index < 240; index += 1) {
    now += 5000;
    const failing = index > 150 && index < 162;
    const source = SERVICE[index % SERVICE.length]?.id;
    feed.push([
      failing
        ? feed.line(
            `upstream refused the request status=503 attempt=${String(index - 150)} took=1.2s`,
            'error',
            source,
          )
        : feed.line(
            `request handled method=GET path=/orders/${String(8000 + index)} status=200`,
            index % 23 === 0 ? 'warn' : 'info',
            source,
          ),
    ]);
  }

  return feed;
};

/** A feed that can count its lines has a strip over them: when they were written, with the warnings and the errors on top. A click, a drag or the arrow keys go to a time. A click on a line, or Enter, opens what the line says. */
export const LinesOverTime = () => (
  <Stage>
    <Session make={makeOverTime}>
      {(feed) => <LogView label="orders · all containers" feed={feed} />}
    </Session>
  </Stage>
);

const makeMany = () => made(20_000);

/** 20,000 lines: the list mounts the rows in view and a few more, whatever the log holds. */
export const ManyLines = () => (
  <Stage>
    <Session make={makeMany}>{(feed) => <LogView label="worker-0 · app" feed={feed} />}</Session>
  </Stage>
);

// The output of a build, as the process that ran it wrote it: each line has its own number and time, and what the producer lost on the way is said with `drop`.
const BUILD_OUTPUT: readonly LogFeedLine[] = [
  {
    seq: 1,
    source: '',
    timestamp: '2024-01-15T10:30:00.120Z',
    level: 'info',
    text: 'building orders-api',
  },
  {
    seq: 2,
    source: '',
    timestamp: '2024-01-15T10:30:00.480Z',
    level: 'info',
    text: 'compiling 14 packages',
  },
  {
    seq: 3,
    source: '',
    timestamp: '2024-01-15T10:30:01.310Z',
    level: 'warn',
    text: 'src/watch/loop.go:97:2: "retries" is declared and not used',
  },
  {
    seq: 4,
    source: '',
    timestamp: '2024-01-15T10:30:01.620Z',
    level: 'error',
    text: 'src/main.go:42:9: undefined: renderPage',
  },
  {
    seq: 5,
    source: '',
    timestamp: '2024-01-15T10:30:01.640Z',
    level: 'error',
    text: 'build failed: 1 error',
  },
];

function BuildSession() {
  const [feed] = useState(() => createPushLogFeed({ state: 'starting' }));
  useEffect(() => {
    // The producer pushes what it has as it has it: a line every 600 ms, then says it ended. Everything stops when the example does.
    let next = 0;
    const timer = setInterval(() => {
      const line = BUILD_OUTPUT[next];
      if (line === undefined) {
        clearInterval(timer);
        feed.setState('ended');
        return;
      }

      feed.setState('streaming');
      feed.push([line]);
      next += 1;
    }, 600);
    return () => {
      clearInterval(timer);
    };
  }, [feed]);
  return <LogView label="orders-api build output" feed={feed} />;
}

/** The output of a process that already exists, handed to the view with `createPushLogFeed`: the producer pushes its lines as it has them, with their own numbers and times, and says when the stream ended. The lines stay readable after it. */
export const PushedOutput = () => (
  <Stage>
    <BuildSession />
  </Stage>
);
