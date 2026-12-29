import {
  Button,
  Chip,
  Markdown,
  Stack,
  useMarkdownHeadings,
  useMarkdownOutline,
  type MarkdownFences,
  type MarkdownRenderers,
} from '@omniviewdev/kit';

/** Rich text from a plain Markdown document. */
export function Document() {
  return (
    <Markdown
      label="Release notes"
      source={
        '## Release notes\n\n- **New:** Quick search\n- **Fixed:** Restore the active view\n\n`Ctrl + K` opens search. See the [guide](https://example.com/guide).'
      }
    />
  );
}

/** A formatted command with a copy action, plus status and comparison content. */
export function Commands() {
  return (
    <Markdown
      label="Getting started"
      source={[
        '## Getting started',
        '',
        '```sh',
        'tool check --format json',
        '```',
        '',
        '| Option | Result |',
        '| --- | --- |',
        '| `--format json` | Structured output |',
        '',
        '- [x] Select a format',
        '- [ ] Run the command',
      ].join('\n')}
    />
  );
}

/** Fenced code in the colours of its language, and alerts as on GitHub. */
export function CodeAndAlerts() {
  return (
    <Markdown
      label="Configuration"
      source={[
        '```yaml',
        'service:',
        '  port: 8080 # inside the network',
        '  secure: true',
        '```',
        '',
        '```go',
        'func main() {',
        '\tfmt.Println("ready", 42)',
        '}',
        '```',
        '',
        '> [!NOTE]',
        '> A restart is not needed.',
        '',
        '> [!TIP]',
        '> Keep the file next to the program.',
        '',
        '> [!IMPORTANT]',
        '> Set `secure` before the first start.',
        '',
        '> [!WARNING]',
        '> A change of the port closes open connections.',
        '',
        '> [!CAUTION]',
        '> `reset` deletes the stored data.',
      ].join('\n')}
    />
  );
}

/** The HTML that documents use for their structure. */
export function StructuralHtml() {
  return (
    <Markdown
      label="Installation"
      source={[
        '<h2 align="center">Installation</h2>',
        '',
        '<details open>',
        '<summary>From a package</summary>',
        '',
        'Press <kbd>Enter</kbd> to accept each **default**.',
        '',
        '</details>',
        '',
        '<table>',
        '<tr><th>System</th><th>Package</th></tr>',
        '<tr><td>macOS</td><td><code>.dmg</code></td></tr>',
        '</table>',
      ].join('\n')}
    />
  );
}

/** A table with more in it than the pane is wide: only a word that is longer than a key is broken. */
export function WideTable() {
  return (
    <Markdown
      label="Settings"
      source={[
        '| Key | Type | Default | Description |',
        '| --- | --- | --- | --- |',
        '| server.metrics.enabled | bool | `false` | Whether the numbers of the server are published |',
        '| server.metrics.applicationSet.serviceMonitor.scrapeTimeout | string | `""` | How long one reading may take |',
        '| server.metrics.port | integer | `8080` | The port they are published on, beside the one for requests |',
        '| server.autoscaling.targetMemory | string | `""` | The memory that one more worker is started at |',
      ].join('\n')}
    />
  );
}

/** A long table is drawn in parts, whose columns meet. */
export function LongTable() {
  return <Markdown label="Reference" source={REFERENCE} />;
}

const REFERENCE = `| Key | Type | Description |\n| --- | --- | --- |\n${Array.from(
  { length: 260 },
  (_, at) =>
    `| \`server.workers.replicas.${at}\` | \`integer\` | How many of them **REQUEST_WORKER_POOL** has |`,
).join('\n')}`;

/** Relative links are read against the address of the document, and a caller chooses which pictures are loaded. */
export function AddressesAndImages() {
  return (
    <Markdown
      label="Overview"
      baseUrl="https://example.com/project/"
      resolveImage={onlyData}
      source={`See [the changes](CHANGES.md).\n\n![A blue square](${SQUARE}) ![Build status](https://example.com/badge.png)`}
    />
  );
}

const SQUARE =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAYAAAAf8/9hAAAAF0lEQVR42mNkYPhfz0AEYBxVSF+FAP5FDvcfRYWgAAAAAElFTkSuQmCC';
const onlyData = ({ src }: { readonly src: string }) => (src.startsWith('data:') ? src : undefined);

/** A text that is still being written: what is not closed yet at its end is drawn as if it were. */
export function Streaming() {
  return (
    <Markdown
      label="Answer"
      streaming
      source={'The service **starts in two st\n\n```sh\ntool start --wait'}
    />
  );
}

/** The outline of a document, for what stands elsewhere on the page. */
export function Outline() {
  const outline = useMarkdownOutline();
  const { headings } = useMarkdownHeadings(outline);
  const last = headings.at(-1);
  return (
    <Stack gap={8}>
      <Button
        size="compact"
        onClick={() => {
          if (last !== undefined) {
            outline.scrollTo(last.id);
          }
        }}
      >
        {last === undefined ? 'No heading' : `Go to ${last.text}`}
      </Button>
      <Markdown
        label="Manual"
        outline={outline}
        source={
          '# Manual\n\nStart with [the usage](#usage).\n\n## Setup\n\nRun the installer.\n\n## Usage\n\nOpen a file.'
        }
      />
    </Stack>
  );
}

/** Fences of one language, and headings, drawn by the caller. */
export function CustomBlocks() {
  return (
    <Markdown
      label="Plan"
      fences={PLAN_FENCES}
      renderers={PLAN_RENDERERS}
      source={'## Plan\n\n```steps\nPrepare\nApply\n```'}
    />
  );
}

const PLAN_FENCES: MarkdownFences = {
  steps: ({ text }) => (
    <ol>
      {text.split('\n').map((step) => (
        <li key={step}>{step}</li>
      ))}
    </ol>
  ),
};
const PLAN_RENDERERS: MarkdownRenderers = {
  heading: ({ text, standard }) => (
    <Stack direction="row" gap={8} align="center">
      {standard}
      <Chip size="small">{`${text.length} letters`}</Chip>
    </Stack>
  ),
};
