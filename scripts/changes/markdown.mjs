// The notes of a release on GitHub, from its document. The order and the wording rules are those of CONTRIBUTING.md, "Release notes".
const REPOSITORY = 'https://github.com/omniviewdev/omniview';

const PLATFORM = { macos: 'macOS', windows: 'Windows', linux: 'Linux' };
const FILES = [
  ['macOS 13 or later (Apple silicon and Intel)', 'darwin_universal.dmg'],
  ['Windows (x64)', 'windows_amd64_setup.exe'],
  ['Linux (x64)', 'linux_amd64'],
];

const keys = (text) =>
  [...text.replaceAll(' ', '').matchAll(/Ctrl|Shift|Alt|[^+]/g)]
    .map(([key]) => `<kbd>${key}</kbd>`)
    .join('');
const inline = (text) => text.replace(/\s*\n+\s*/g, ' ');
const sentence = (text) => (/[.!?]$/.test(text) ? text : `${text}.`);

/** `previous` is the version before it, `picture` answers the address of a picture, or nothing where it cannot be shown: its description is then left out too. */
export function markdown(release, { previous, picture = () => undefined }) {
  const { version, summary, areas, changes } = release;
  const url = `${REPOSITORY}/releases/download/v${version}`;
  const people = changes.filter(({ audience }) => audience !== 'plugin-author');
  const shown = people
    .filter(({ highlight }) => highlight)
    .sort((a, b) => a.highlight - b.highlight);
  const rest = people.filter(({ highlight }) => !highlight);
  const of = (...kinds) => rest.filter(({ kind, breaking }) => kinds.includes(kind) && !breaking);
  const line = ({ area, title, text, platforms }) =>
    `- **${areas[area].label}${platforms ? ` (${platforms.map((id) => PLATFORM[id]).join(', ')})` : ''}:** ${sentence(title)} ${inline(text)}`;
  const byArea = (list) =>
    [...list].sort((a, b) => areas[a.area].label.localeCompare(areas[b.area].label)).map(line);
  const section = (title, lines) => (lines.length > 0 ? [`## ${title}`, lines.join('\n')] : []);

  const breaking = people.filter((change) => change.breaking);
  const removed = people.filter((change) => change.kind === 'removed' && !change.breaking);
  const steps = people.filter((change) => change.action && !change.breaking);
  const authors = changes.filter(({ audience }) => audience === 'plugin-author');

  const upgrade = [
    ...(breaking.length > 0
      ? [
          '### Breaking changes',
          breaking
            .map(({ title, text, action }) => `- **${sentence(title)}** ${inline(text)} ${action}`)
            .join('\n'),
        ]
      : []),
    ...(steps.length > 0
      ? ['### After you update', steps.map(({ action }) => `- ${action}`).join('\n')]
      : []),
    ...(removed.length > 0
      ? [
          '### Removed features',
          [
            '| Removed | Alternative |',
            '|---|---|',
            ...removed.map(({ title, instead }) => `| ${title} | ${instead} |`),
          ].join('\n'),
        ]
      : []),
  ];

  return `${[
    [
      '[Download](#user-content-downloads)',
      ...(upgrade.length > 0 ? ['[Upgrade notes](#user-content-upgrading)'] : []),
      `[Full changelog](${REPOSITORY}/compare/v${previous}...v${version})`,
    ].join(' · '),
    ...(summary ? [summary] : []),
    ...(breaking.length > 0
      ? [
          '> [!IMPORTANT]\n> This release has breaking changes. Read the [upgrade notes](#user-content-upgrading) before you update.',
        ]
      : []),
    ...(shown.length > 0
      ? [
          '## Highlights',
          ...shown.flatMap((change) => {
            const address = change.media && picture(change.media);
            return [
              `### ${change.title}`,
              ...(change.keys
                ? [
                    `Press ${keys(change.keys.mac)} on macOS or ${keys(change.keys.other)} on Windows and Linux.`,
                  ]
                : []),
              change.text,
              ...(address ? [`![${change.alt}](${address})`] : []),
            ];
          }),
        ]
      : []),
    ...section('Security', of('security').map(line)),
    ...section('Features and enhancements', byArea(of('new', 'improved', 'changed', 'deprecated'))),
    ...section('Bug fixes', byArea(of('fixed'))),
    ...(upgrade.length > 0
      ? ['<a name="upgrading"></a>', `## Upgrading from ${previous}`, ...upgrade]
      : []),
    ...section(
      'Known issues',
      of('known').map(({ title, text }) => `- ${sentence(title)} ${inline(text)}`),
    ),
    ...section(
      'Plugin development',
      authors.map(
        ({ breaking: breaks, title, text, action }) =>
          `- ${breaks ? '**Breaking:** ' : ''}${[sentence(title), inline(text), action].filter(Boolean).join(' ')}`,
      ),
    ),
    '<a name="downloads"></a>',
    '## Downloads',
    [
      '| Platform | File |',
      '|---|---|',
      ...FILES.map(
        ([platform, file]) =>
          `| ${platform} | [Omniview_${version}_${file}](${url}/Omniview_${version}_${file}) |`,
      ),
    ].join('\n'),
    'With Homebrew: `brew install --cask omniviewdev/tap/omniview`',
    `Checksums are in [checksums_sha256.txt](${url}/checksums_sha256.txt).`,
  ].join('\n\n')}\n`;
}
