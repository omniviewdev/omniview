// The notes of a release on GitHub, from its document. The order and the wording rules are those of CONTRIBUTING.md, "Release notes".
import { compareVersions } from './notes.mjs';

// The plugin has versions of its own, so the link names none.
const KUBERNETES = 'https://github.com/omniviewdev/omniview-plugin-kubernetes/releases';

const PLATFORM = { macos: 'macOS', windows: 'Windows', linux: 'Linux' };
const FILES = [
  ['macOS 13 or later (Apple silicon and Intel)', 'darwin_universal.dmg'],
  ['Windows (x64)', 'windows_amd64_setup.exe'],
  ['Linux (x64)', 'linux_amd64'],
];

// "⌘⇧F", "Ctrl+Shift+F", "Ctrl F5" and "⌘ +": a sign or a word is one key.
const keys = (text) =>
  [...text.matchAll(/[⌘⇧⌥⌃]|[^\s+⌘⇧⌥⌃]+|(?<=[\s+⌘⇧⌥⌃])\+$/g)]
    .map(([key]) => `<kbd>${key.replaceAll('&', '&amp;').replaceAll('<', '&lt;')}</kbd>`)
    .join('');
const inline = (text) => text.replace(/\s*\n+\s*/g, ' ');
const sentence = (text) => (/[.!?]$/.test(text) ? text : `${text}.`);
const cell = (text) => inline(text).replaceAll('|', '\\|');
const words = (...parts) => parts.filter(Boolean).join(' ');

/** No news to somebody who comes from the release before: a fix of something that is new here, and what came and went. As ui-next/shell/whats-new/core/range.ts decides it. */
function news({ version, changes }) {
  const here = new Set(changes.map(({ id }) => id));
  const gone = new Set(changes.map(({ removes }) => removes).filter((id) => here.has(id)));
  return changes.filter(({ id, kind, breaking, since, fixes, removes }) => {
    if (gone.has(id)) return false;
    if (breaking || kind === 'security') return true;
    if (here.has(removes) || here.has(fixes)) return false;
    // A fault that only a patch of the release before had is one that people have. One that came with this release is none.
    return !(kind === 'fixed' && since && compareVersions(since, version) >= 0);
  });
}

/** `previous` is the version before it, and `known` whether that one has known issues. `picture` answers the address of a picture, or nothing where it cannot be shown: its description is then left out too. `downloads` are Omniview's own: a plugin comes from the marketplace. */
export function markdown(
  release,
  { previous, known = false, repository, downloads, picture = () => undefined },
) {
  const { version, summary, why, maintenance, areas } = release;
  const url = `${repository}/releases/download/v${version}`;
  const earlier = `${repository}/releases/tag/v${previous}`;
  // A change file holds no link, and this document is one that a plugin author is sent to.
  const linked = (text) =>
    downloads
      ? text.replaceAll(
          'MIGRATING.md',
          `[MIGRATING.md](${repository}/blob/v${version}/docs/contract/MIGRATING.md)`,
        )
      : text;
  const told = news(release);
  const people = told.filter(({ audience }) => audience !== 'plugin-author');
  const shown = people
    .filter(({ highlight }) => highlight)
    .sort((a, b) => a.highlight - b.highlight);
  const rest = people.filter(({ highlight }) => !highlight);
  const of = (...kinds) => rest.filter(({ kind, breaking }) => kinds.includes(kind) && !breaking);
  const where = ({ platforms }) =>
    platforms ? ` (${platforms.map((id) => PLATFORM[id]).join(', ')})` : '';
  const other = ({ instead }) =>
    instead && instead !== 'None' ? sentence(`Alternative: ${inline(instead)}`) : undefined;
  const named = ({ title, severity }) => (severity ? `${title} (${severity} severity)` : title);
  // A shortcut of the systems that have the feature.
  const pressed = ({ keys: { mac, other: rest }, platforms = Object.keys(PLATFORM) }) => {
    const others = ['windows', 'linux'].filter((id) => platforms.includes(id));
    return sentence(
      `Press ${[
        ...(platforms.includes('macos') ? [`${keys(mac)} on macOS`] : []),
        ...(others.length > 0
          ? [`${keys(rest)} on ${others.map((id) => PLATFORM[id]).join(' and ')}`]
          : []),
      ].join(' or ')}`,
    );
  };
  const amount = (value, unit) =>
    `${value.toLocaleString('en-US')}${unit === '' || unit === '%' ? unit : ` ${unit}`}`;
  const measured = ({ label, before, after, unit }) =>
    `${label}: ${amount(before, unit)} before, **${amount(after, unit)}** now.`;
  const line = (change) =>
    words(
      `- **${areas[change.area].label}${where(change)}:**`,
      sentence(named(change)),
      inline(change.text),
      other(change),
    );
  const byArea = (list) =>
    [...list]
      .sort((a, b) => areas[a.area].label.localeCompare(areas[b.area].label, 'en'))
      .map(line);
  const section = (title, lines) => (lines.length > 0 ? [`## ${title}`, lines.join('\n')] : []);

  const breaking = people.filter((change) => change.breaking);
  const removed = people.filter((change) => change.kind === 'removed' && !change.breaking);
  const steps = people.filter((change) => change.action && !change.breaking);
  const authors = told.filter(({ audience }) => audience === 'plugin-author');
  const stepsAt = (title, list) =>
    list.length > 0
      ? [
          `### ${title}`,
          list
            .map((change) => `- **${change.title}${where(change)}:** ${inline(change.action)}`)
            .join('\n'),
        ]
      : [];

  const upgrade = [
    ...(breaking.length > 0
      ? [
          '### Breaking changes',
          breaking
            .map((change) =>
              words(
                `- **${sentence(`${named(change)}${where(change)}`)}**`,
                inline(change.text),
                other(change),
                inline(change.action),
              ),
            )
            .join('\n'),
        ]
      : []),
    ...stepsAt(
      'Before you update',
      steps.filter(({ when }) => when === 'before'),
    ),
    ...stepsAt(
      'After you update',
      steps.filter(({ when }) => when !== 'before'),
    ),
    ...(removed.length > 0
      ? [
          '### Removed features',
          [
            '| Removed | Alternative |',
            '|---|---|',
            ...removed.map((change) => {
              const name = `${change.title}${where(change)}`;
              return `| ${cell(change.text ? `**${sentence(name)}** ${change.text}` : name)} | ${cell(change.instead)} |`;
            }),
          ].join('\n'),
        ]
      : []),
  ];

  const heading = previous === undefined ? 'Upgrading' : `Upgrading from ${previous}`;
  const links = [
    ...(downloads ? ['[Download](#user-content-downloads)'] : []),
    ...(downloads && upgrade.length > 0 ? ['[Upgrade notes](#user-content-upgrading)'] : []),
    // The first release has nothing to be compared with.
    ...(previous === undefined || !downloads
      ? []
      : [`[Omniview ${previous} release notes](${earlier})`]),
    ...(previous === undefined
      ? []
      : [`[Full changelog](${repository}/compare/v${previous}...v${version})`]),
  ];
  return `${[
    ...(links.length > 0 ? [links.join(' · ')] : []),
    ...(summary ? [summary] : []),
    ...(why ? [why] : []),
    ...(breaking.length > 0
      ? [
          downloads
            ? '> [!IMPORTANT]\n> This release has breaking changes. Read the [upgrade notes](#user-content-upgrading) before you update.'
            : // A plugin's notes are read in Omniview and on the marketplace, which know neither.
              `> **This release has breaking changes.** Read "${heading}" before you update.`,
        ]
      : []),
    ...(shown.length > 0
      ? [
          '## Highlights',
          ...shown.flatMap((change) => {
            const address = change.media && picture(change.media);
            return [
              `### ${named(change)}${where(change)}`,
              ...(change.keys ? [pressed(change)] : []),
              change.text,
              ...(other(change) && !change.breaking && change.kind !== 'removed'
                ? [other(change)]
                : []),
              ...(change.metric ? [measured(change.metric)] : []),
              ...(address ? [`![${change.alt}](${address})`] : []),
            ];
          }),
        ]
      : []),
    ...section('Security', of('security').map(line)),
    ...section('Features and enhancements', byArea(of('new', 'improved', 'changed', 'deprecated'))),
    ...section('Bug fixes', byArea(of('fixed'))),
    ...(upgrade.length > 0
      ? [...(downloads ? ['<a name="upgrading"></a>'] : []), `## ${heading}`, ...upgrade]
      : []),
    ...section('Known issues', [
      ...of('known').map((change) =>
        words(`- ${sentence(`${change.title}${where(change)}`)}`, inline(change.text)),
      ),
      ...(known
        ? [
            `- The ${downloads ? `[known issues of ${previous}](${earlier})` : `known issues of ${previous}`} still apply.`,
          ]
        : []),
    ]),
    ...section(
      'Plugin development',
      authors.map((change) =>
        linked(
          words(
            change.breaking ? '- **Breaking:**' : '-',
            sentence(`${named(change)}${where(change)}`),
            inline(change.text),
            other(change),
            change.action && inline(change.action),
          ),
        ),
      ),
    ),
    ...section(
      'Updated libraries',
      (maintenance?.dependencies ?? []).map(
        ({ name, from, to }) => `- \`${name}\`: ${from} → ${to}`,
      ),
    ),
    ...(downloads
      ? [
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
          `Checksums are in [checksums_sha256.txt](${url}/checksums_sha256.txt). For the changes in the Kubernetes plugin, see its [release notes](${KUBERNETES}).`,
        ]
      : []),
  ].join('\n\n')}\n`;
}
