import { ProblemList, type ProblemListItem } from '@omniviewdev/kit';
import styles from './ProblemList.examples.module.css';

// The problems a build of a small project reports: what a compiler and a bundler say, with the place each names. The data is neutral.
const BUILD: readonly ProblemListItem[] = [
  {
    id: 'a',
    severity: 'error',
    message: 'undefined: renderPage',
    location: 'src/main.go:42:9',
    source: 'compiler',
  },
  {
    id: 'b',
    severity: 'error',
    message: 'cannot use retries (variable of type string) as int value in argument to wait',
    location: 'src/watch/loop.go:118:21',
    source: 'compiler',
  },
  {
    id: 'c',
    severity: 'warning',
    message: '"retries" is declared and not used',
    location: 'src/watch/loop.go:97:2',
    source: 'compiler',
  },
  {
    id: 'd',
    severity: 'error',
    message: 'Failed to resolve import "./Panel" from "src/App.tsx". Does the file exist?',
    location: 'src/App.tsx:3:20',
    source: 'bundler',
  },
];

/** The problems of one build: the glyph of the severity, what is wrong, and under it where it is and who found it. The path is in the code face; the words are plain text and can be selected. */
export const Default = () => (
  <div className={styles.stage}>
    <ProblemList label="Problems of orders-api" problems={BUILD} />
  </div>
);

/** One of each severity. The glyph differs and the word is said to assistive technology; none of them is a control, so the list has no tab stop. */
export const Severities = () => (
  <div className={styles.stage}>
    <ProblemList
      label="Problems of orders-api"
      problems={[
        {
          id: 'error',
          severity: 'error',
          message: 'The build did not finish: 2 packages failed.',
          source: 'compiler',
        },
        {
          id: 'warning',
          severity: 'warning',
          message: 'A dependency is out of date and a newer one is available.',
          location: 'package.json',
          source: 'bundler',
        },
        {
          id: 'info',
          severity: 'info',
          message: 'The cache was rebuilt, so this run took longer.',
          source: 'compiler',
        },
      ]}
    />
  </div>
);

/** A problem that names no place and no tool is its words and its glyph. */
export const MessageOnly = () => (
  <div className={styles.stage}>
    <ProblemList
      label="Problems of orders-api"
      problems={[
        {
          id: 'a',
          severity: 'error',
          message: 'The toolchain was not found. Install it, or say where it is.',
        },
        { id: 'b', severity: 'warning', message: 'The source folder has no manifest.' },
      ]}
    />
  </div>
);

/** A message is never cut: it wraps at the width of the list, however long it is. */
export const LongMessage = () => (
  <div className={styles.stage}>
    <ProblemList
      label="Problems of orders-api"
      problems={[
        {
          id: 'a',
          severity: 'error',
          message:
            'cannot use handlers (variable of type map[string]func(context.Context, *Request) (*Response, error)) as map[string]Handler value in struct literal: map[string]func(context.Context, *Request) (*Response, error) does not implement map[string]Handler',
          location: 'src/server/routes.go:204:17',
          source: 'compiler',
        },
      ]}
    />
  </div>
);

/** A path that does not fit gives way at its start: the file and the place stay, so two problems of one folder are still told apart. */
export const Narrow = () => (
  <div className={styles.narrow}>
    <ProblemList label="Problems of orders-api" problems={BUILD.slice(0, 3)} />
  </div>
);

const MANY: readonly ProblemListItem[] = Array.from({ length: 400 }, (_, index) => ({
  id: `p${String(index)}`,
  severity: index % 7 === 0 ? 'warning' : 'error',
  message: `undefined: symbol${String(index)}`,
  location: `src/generated/part${String(Math.floor(index / 10))}.go:${String(index + 1)}:3`,
  source: 'compiler',
}));

/** A list of hundreds, as a project that changed under its own tools gives: past 50 the browser skips the rows that are far off screen, so the list costs the rows in view. */
export const Many = () => (
  <div className={styles.stage}>
    <ProblemList label="Problems of orders-api" problems={MANY} />
  </div>
);
