import { Markdown } from '@omniviewdev/kit';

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
