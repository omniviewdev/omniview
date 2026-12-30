import { useState } from 'react';
import {
  CodeEditor,
  type CodeEditorMarker,
  type EditorCompletion,
  type EditorCompletionItem,
  type EditorLanguageDefinition,
  type EditorToken,
} from '@omniviewdev/kit';
import { ExampleStage } from '../../shared/ExampleStage';
import styles from './Editor.examples.module.css';

const source = 'name: order-processor\nreplicas: two\n';
const schema = {
  type: 'object',
  properties: {
    name: { type: 'string', description: 'Name of the service.' },
    replicas: { type: 'integer', minimum: 1, description: 'Number of copies to run.' },
    state: { enum: ['active', 'paused'], description: 'Run or pause the service.' },
  },
};

/** An editable YAML document with local validation, hover and completion. The replicas field starts with a type error. */
export const EditableYaml = () => {
  const [value, setValue] = useState(source);
  return (
    <ExampleStage boxClass={styles.example}>
      <CodeEditor
        uri="service.yaml"
        accessibleLabel="Edit service configuration"
        language="yaml"
        value={value}
        onChange={setValue}
        schema={schema}
      />
    </ExampleStage>
  );
};

/** Read-only JSON still supports Find and Symbols, but not Replace. */
export const ReadOnlyJson = () => (
  <ExampleStage boxClass={styles.example}>
    <CodeEditor
      uri="service.json"
      accessibleLabel="Read service configuration"
      language="json"
      value={'{\n  "name": "order-processor",\n  "replicas": 2\n}'}
      readOnly
    />
  </ExampleStage>
);

/**
 * Plain text that a caller checks when the person asks to run it (Command or Control and Enter calls `onRun`): a problem it found is a marker at a place in the text, drawn there and listed in the problem navigator. Typing clears it, because it described the text as it was.
 * Columns are one-based and count UTF-16 code units.
 */
export const RunnableText = () => {
  const [value, setValue] = useState('MATCH (n) RETURN ¤');
  const [markers, setMarkers] = useState<readonly CodeEditorMarker[]>([]);
  return (
    <ExampleStage boxClass={styles.example}>
      <CodeEditor
        uri="statement.txt"
        accessibleLabel="Write a statement"
        language="text"
        value={value}
        onChange={(next) => {
          setValue(next);
          setMarkers([]);
        }}
        markers={markers}
        onRun={() => {
          const at = value.indexOf('¤');
          setMarkers(
            at < 0
              ? []
              : [
                  {
                    startLineNumber: 1,
                    startColumn: at + 1,
                    severity: 'error',
                    message: 'This character is not part of the language.',
                  },
                ],
          );
        }}
      />
    </ExampleStage>
  );
};

const longStatement =
  "MATCH (a:`widgets`)-[r:`owns`]-(b:`sprockets`) WHERE a.name STARTS WITH 'checkout' AND b.labels.`app` IS NOT NULL RETURN a.name AS resource, type(r) AS relationship, b.kind AS kind, b.name AS other LIMIT 50";

/** Plain text whose long lines wrap to the width of the editor instead of scrolling sideways: `wrap` is where the editor starts, and the Wrap command of its toolbar still switches it. A line and a column stay those of the text, so a marker sits under the same character wrapped or not. */
export const WrappedText = () => {
  const [value, setValue] = useState(longStatement);
  return (
    <ExampleStage boxClass={styles.example}>
      <CodeEditor
        uri="long-statement.txt"
        accessibleLabel="Write a statement"
        language="text"
        value={value}
        onChange={setValue}
        wrap
      />
    </ExampleStage>
  );
};

const FIND_WORDS: ReadonlySet<string> = new Set(['find', 'where', 'and', 'limit']);
const FIND_NAMES: Readonly<Record<string, number>> = { gadgets: 1204, sprockets: 87, widgets: 312 };

/** A language the caller defines (`find widgets where name = 'w1' limit 10`): how a line is read, and how each token is coloured. The kit knows no language, so the definition is the caller's, and it is registered once, by its `id`: give the same one each time. */
const FIND: EditorLanguageDefinition = {
  id: 'example-find',
  // A tokenizer names the tokens of one line. A state is what a line leaves to the next (an open comment, a clause): here nothing, since no token runs over the end of a line.
  tokenizer: {
    start: undefined,
    tokenize(line) {
      const tokens: EditorToken[] = [];
      for (const found of line.matchAll(/'[^']*'?|\d+|[A-Za-z_]+/gu)) {
        const word = found[0];
        const token = word.startsWith("'")
          ? 'string'
          : /^\d/u.test(word)
            ? 'number'
            : FIND_WORDS.has(word.toLowerCase())
              ? 'keyword'
              : Object.hasOwn(FIND_NAMES, word)
                ? 'name'
                : undefined;
        if (token !== undefined) {
          tokens.push({ start: found.index, end: found.index + word.length, token });
        }
      }

      return { tokens, end: undefined };
    },
  },
  // Each token is drawn in the colour the theme that is on holds for its role, so the language follows every theme.
  tokens: { keyword: 'keyword', string: 'string', number: 'number', name: 'annotation' },
};

/** What is offered at the caret, from what the caller has in memory: the editor lists it, matches the typing and puts `insert` in place of the word being typed, which is `start` to `end` of the text. */
const completeFind: EditorCompletion = ({ text, offset }) => {
  const typed = /[A-Za-z_]*$/u.exec(text.slice(0, offset))?.[0] ?? '';
  return Object.entries(FIND_NAMES).map(([name, count]): EditorCompletionItem => ({
    label: name,
    kind: 'class',
    description: String(count),
    insert: name,
    start: offset - typed.length,
    end: offset,
  }));
};

/** A language of the caller's own: its keywords, strings, numbers and names are coloured by the theme, and a word being typed is completed from the names the caller offers (type `find w`, or press Control and Space). */
export const OwnLanguage = () => {
  const [value, setValue] = useState("find widgets where name = 'w1' limit 10");
  return (
    <ExampleStage boxClass={styles.example}>
      <CodeEditor
        uri="find.txt"
        accessibleLabel="Write a find"
        language={FIND}
        completion={completeFind}
        value={value}
        onChange={setValue}
      />
    </ExampleStage>
  );
};
