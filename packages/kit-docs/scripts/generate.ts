import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';
import { FOUNDATION_DIRECTORIES } from '../../kit/scripts/registry.ts';
import { COLOR_ROLE_GROUPS, TOKEN_PREFIX } from '../../kit/tokens/manifest.ts';
import {
  DEFAULT_DENSITY,
  DEFAULT_TEXT_SIZE,
  DEFAULT_THEME_ID,
  DENSITIES,
  TEXT_SIZES,
  THEMES,
  TOKEN_NAMES,
} from '../../kit/src/generated/tokenNames.ts';
import { guidance } from '../content/catalog.ts';
import { iconTags } from '../content/icon-tags.ts';
import { nav } from '../content/nav.ts';
import { synonyms } from '../content/search.ts';
import { appExample } from '../content/setup.ts';
import { spacingNotes, tokenGroupNotes } from '../content/tokens.ts';
import { kitEntries, partEntries, ROOT, type KitEntry } from './entries.ts';
import {
  exampleSources,
  kitInputs,
  type ExampleSource,
  type SourceFile,
} from './exampleSources.ts';
import {
  buildIcons,
  buildScales,
  buildThemes,
  buildTokens,
  readGlyphs,
  tokenUsers,
  tokenValuesOf,
  type TokensFile,
} from './foundations.ts';
import {
  resolveNav,
  type NavFile,
  type NavFilePart,
  type ResolvedNav,
  type ResolvedPart,
} from './nav.ts';
import { navFilePage, type PageCounts } from './pages.ts';
import { buildPartFile, isShown } from './partFile.ts';
import { readProps } from './props.ts';
import { buildApi, buildProps } from './reference.ts';
import {
  searchShards,
  type ExportKind,
  type SearchExport,
  type SearchGuide,
  type SearchToken,
} from './searchIndex.ts';
import { readTokenUsage } from './tokenUsage.ts';

const docs = resolve(fileURLToPath(new URL('..', import.meta.url)));
const kit = resolve(docs, '../kit');
const output = join(docs, 'public');
const git = (...args: string[]) =>
  execFileSync('git', args, { cwd: docs, encoding: 'utf8' }).trim();
// Pin links to the latest commit that changed Kit, not the moving docs branch HEAD.
const revision = git('log', '-1', '--format=%H', '--', '../kit');
if (!revision) throw new Error('Kit revision not found in repository history');
const sourceRoot = `https://github.com/omniviewdev/omniview/blob/${revision}/packages/kit`;
const source = (path: string, line?: number) =>
  `${sourceRoot}/${path}${line === undefined ? '' : `#L${line}`}`;
const readKit = (path: string) => readFileSync(join(kit, path), 'utf8');
const kitPackage: { version: string } = JSON.parse(readKit('package.json'));
const codeFence = (code: string, language = 'ts') => `\`\`\`${language}\n${code.trimEnd()}\n\`\`\``;
const read = (path: string) =>
  ts.createSourceFile(path, readKit(path), ts.ScriptTarget.Latest, true);
const names = (values: readonly string[]) => values.map((value) => `\`${value}\``).join(', ');

/** The paths of the Kit that must be as committed. The package's text is written when the publish has stamped its version, so there its manifest is not one of them. */
function assertCleanKit(...except: readonly string[]) {
  const changed = git(
    'diff',
    '--name-only',
    'HEAD',
    '--',
    '../kit',
    ...except.map((path) => `:(exclude)../kit/${path}`),
  );
  const untracked = git('ls-files', '--others', '--exclude-standard', '--', '../kit');
  if (changed || untracked) {
    const details = [changed, untracked].filter(Boolean).join('\n');
    throw new Error(
      `Commit or restore Kit changes before generating revision-pinned docs.\n${details}`,
    );
  }
}

function publicParts() {
  return [...partEntries(kit).keys()];
}

/** The subpaths that hold parts: each has its own report, and what else it exports belongs to the reference too. */
function partSubpaths(): KitEntry[] {
  const held = new Set([...partEntries(kit).values()].map(({ specifier }) => specifier));
  return kitEntries(kit).filter(({ specifier }) => specifier !== ROOT && held.has(specifier));
}

function barrelExports(path: string) {
  return read(path).statements.flatMap((statement) => {
    if (
      !ts.isExportDeclaration(statement) ||
      !statement.exportClause ||
      !ts.isNamedExports(statement.exportClause)
    ) {
      throw new Error(`Expected named exports in ${path}`);
    }
    return statement.exportClause.elements.map(({ name }) => name.text);
  });
}

/** The names a barrel exports as values; types are left out. */
function barrelValues(path: string) {
  return read(path).statements.flatMap((statement) => {
    if (
      !ts.isExportDeclaration(statement) ||
      statement.isTypeOnly ||
      !statement.exportClause ||
      !ts.isNamedExports(statement.exportClause)
    )
      return [];
    return statement.exportClause.elements
      .filter(({ isTypeOnly }) => !isTypeOnly)
      .map(({ name }) => name.text);
  });
}

function readNav(parts: readonly string[]) {
  const { propGroups, tags } = readProps(kit, parts);
  const icons = new Set(
    readGlyphs(readKit('src/components/Icon/glyphs.ts')).map(({ name }) => name),
  );
  const resolved = resolveNav(
    parts.map((part) => ({
      part,
      exports: barrelValues(`src/components/${part}/index.ts`),
      category: tags[part]?.category,
      icon: tags[part]?.icon,
    })),
    nav,
    icons,
  );
  return { propGroups, resolved };
}

/** `3 tag, 1 rule`: how many of the values are each, most common first. */
/** What a record says of where it is imported from: nothing for the root, which is what a record without it means. */
const subpathOf = ({ specifier }: KitEntry) => (specifier === ROOT ? {} : { from: specifier });

function tally(values: readonly string[]) {
  const counts = new Map<string, number>();
  for (const value of values) counts.set(value, (counts.get(value) ?? 0) + 1);
  return [...counts]
    .sort((a, b) => b[1] - a[1])
    .map(([value, count]) => `${count} ${value}`)
    .join(', ');
}

function explainNav() {
  const { resolved } = readNav(publicParts());
  const rows = [
    ['Part', 'Category', 'Source', 'Reason', 'Icon', 'Icon source'],
    ...resolved.parts.map(({ part, category, source, reason, icon, iconSource }) => [
      part,
      category,
      source,
      reason,
      icon,
      iconSource,
    ]),
  ];
  const widths = rows[0].map((_, column) => Math.max(...rows.map((row) => row[column].length)));
  for (const row of rows)
    console.log(
      row
        .map((cell, column) => cell.padEnd(widths[column]))
        .join('  ')
        .trimEnd(),
    );
  console.log(
    `\n${resolved.parts.length} parts: ${tally(resolved.parts.map(({ source }) => source))}; icons: ${tally(resolved.parts.map(({ iconSource }) => iconSource))}`,
  );
  for (const error of resolved.errors) console.error(`error: ${error}`);
  for (const warning of resolved.warnings) console.warn(`warning: ${warning}`);
  if (resolved.errors.length) process.exitCode = 1;
}

function navJson(
  resolved: ResolvedNav,
  summaries: ReadonlyMap<string, { summary: string; examples: number }>,
  counts: PageCounts,
) {
  const entry = ({ part, slug, label, icon, source, hidden }: ResolvedPart): NavFilePart => ({
    part,
    slug,
    label,
    icon,
    ...summaries.get(part)!,
    source,
    ...(hidden ? { hidden } : {}),
  });
  return (
    JSON.stringify(
      {
        revision,
        version: kitPackage.version,
        sections: resolved.sections.map(({ id, label, pages, categories }) => ({
          id,
          label,
          pages: pages.map((page) => navFilePage(page, counts)),
          categories: categories.map(
            ({ id: categoryId, label: categoryLabel, icon, description, parts }) => ({
              id: categoryId,
              label: categoryLabel,
              icon,
              ...(description ? { description } : {}),
              parts: parts.map(entry),
            }),
          ),
        })),
      } satisfies NavFile,
      null,
      2,
    ) + '\n'
  );
}

/** The tokens of the search index, from the groups of the Tokens page: the two read one grouping. */
function searchTokens(tokens: TokensFile): SearchToken[] {
  return tokens.groups.flatMap(({ id, kind, description, tokens: members }) =>
    members.map(({ name, usedBy }): SearchToken => ({
      name,
      kind,
      group: id,
      description,
      users: usedBy,
    })),
  );
}

function apiKind(name: string, declarations: readonly string[]): ExportKind {
  const keyword = declarations
    .map(
      (text) =>
        /^(?:export\s+)?(?:declare\s+)?(?:abstract\s+)?(function|const|let|var|class|enum|namespace|type|interface)\b/.exec(
          text,
        )?.[1],
    )
    .find(Boolean);
  switch (keyword) {
    case 'function':
    case 'const':
    case 'let':
    case 'var':
      return /^use[A-Z]/.test(name) ? 'hook' : keyword === 'function' ? 'function' : 'const';
    case 'class':
      return 'class';
    case 'enum':
      return 'enum';
    case 'type':
    case 'interface':
      return 'type';
    default:
      throw new Error(`Cannot tell what the public export ${name} declares`);
  }
}

/** Every public export, with the part whose page shows it. */
function searchExports(
  api: ReadonlyMap<string, string[]>,
  owners: ReadonlyMap<string, { part?: string; owner: string; from?: string }>,
): SearchExport[] {
  return [...api].map(([name, declarations]) => {
    const owner = owners.get(name);
    if (!owner)
      throw new Error(
        `Public export ${name} is in no part's barrel, nor in a foundation directory of the kit`,
      );
    return { name, kind: apiKind(name, declarations), ...owner };
  });
}

const githubSlug = (heading: string) =>
  heading
    .toLowerCase()
    .replace(/[^\w\s-]/g, '')
    .trim()
    .replace(/\s+/g, '-');

/** The sections of a generated Markdown guide: a heading and the prose under it, without code or link targets. */
function guideSections(markdown: string, file: string) {
  const sections: { href: string; heading: string; text: string }[] = [];
  let fence = false;
  for (const line of markdown.replaceAll('\r\n', '\n').split('\n')) {
    if (line.startsWith('```')) fence = !fence;
    const heading = fence ? undefined : /^#{1,3}\s+(.+)$/.exec(line)?.[1];
    if (heading) sections.push({ href: `${file}#${githubSlug(heading)}`, heading, text: '' });
    else if (!fence && sections.length && line.trim()) {
      const section = sections[sections.length - 1];
      section.text = `${section.text} ${line
        .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
        .replace(/`/g, '')
        .replace(/^[-*]\s+/, '')}`.trim();
    }
  }
  return sections;
}

function apiDeclarations(report: string) {
  const match = /^```ts\n([\s\S]*?)^```\s*$/m.exec(report.replaceAll('\r\n', '\n'));
  if (!match?.[1]) throw new Error('Kit API report is missing its TypeScript block');
  const ast = ts.createSourceFile('kit-api.ts', match[1], ts.ScriptTarget.Latest);
  const entries = new Map<string, string[]>();
  const locals = new Map<string, string>();
  for (const statement of ast.statements) {
    if (ts.isExportDeclaration(statement)) {
      if (
        !statement.exportClause ||
        !ts.isNamedExports(statement.exportClause) ||
        statement.moduleSpecifier
      ) {
        throw new Error(`Unsupported API re-export: ${statement.getText(ast)}`);
      }
      for (const { name, propertyName } of statement.exportClause.elements) {
        const local = locals.get((propertyName ?? name).text);
        if (!local) throw new Error(`Missing local declaration for public export ${name.text}`);
        entries.set(name.text, [local, statement.getText(ast)]);
      }
      continue;
    }
    const exported =
      ts.canHaveModifiers(statement) &&
      ts.getModifiers(statement)?.some((mod) => mod.kind === ts.SyntaxKind.ExportKeyword);
    const identifiers = ts.isVariableStatement(statement)
      ? statement.declarationList.declarations.map(({ name }) => name)
      : ts.isFunctionDeclaration(statement) ||
          ts.isInterfaceDeclaration(statement) ||
          ts.isTypeAliasDeclaration(statement) ||
          ts.isClassDeclaration(statement) ||
          ts.isEnumDeclaration(statement) ||
          ts.isModuleDeclaration(statement)
        ? [statement.name]
        : [undefined];
    for (const identifier of identifiers) {
      if (!identifier || !ts.isIdentifier(identifier)) {
        if (exported)
          throw new Error(`Unsupported API report declaration: ${statement.getText(ast)}`);
        continue;
      }
      const declaration = statement.getText(ast);
      if (exported) {
        entries.set(identifier.text, [...(entries.get(identifier.text) ?? []), declaration]);
      } else {
        locals.set(identifier.text, declaration);
      }
    }
  }
  return entries;
}

function stylingGuide() {
  const path = 'src/styles/layers.css';
  const layers = /^@layer (.+);$/m.exec(readKit(path))?.[1];
  if (!layers) throw new Error(`No layer order found in ${path}`);
  return `# Styling Kit\n\nLoad the stylesheet once from the host entry. Mount one ThemeProvider per document. In an Omniview plugin, use the host's stylesheet and provider rather than mounting your own.\n\n${codeFence(appExample, 'tsx')}\n\n## Theme, density and text size\n\nThemeProvider controls the document through data attributes, not inline overrides. The theme defaults to \`${DEFAULT_THEME_ID}\`. An unknown theme ID falls back to that default; \`useTheme().isFallback\` reports the fallback.\n\n- Themes: ${names(THEMES.map(({ id }) => id))}.\n- Densities: ${names(DENSITIES)} (default: \`${DEFAULT_DENSITY}\`).\n- Text sizes: ${names(TEXT_SIZES)} (default: \`${DEFAULT_TEXT_SIZE}\`).\n\n## Compose without restyling Kit internals\n\nUse public component props for visual variants. Use [tokens](tokens.md) for your own layout and semantic colors. Do not write Kit tokens onto the document root or target Kit's private CSS Module classes. In TypeScript, \`tokenVar\` accepts only names in the public \`TokenName\` type.\n\nKit declares this [layer order](${source(path)}), from lowest to highest precedence: ${names(layers.split(', '))}. Host-wrapped plugin styles belong in \`ov.plugin\`, below Kit's own parts.\n\n${codeFence(
    `@layer ov.plugin {
  .pane {
    padding: var(--ov-spacing-12);
    background: var(--ov-bg-island);
    color: var(--ov-fg);
  }
}`,
    'css',
  )}\n\n[Theme provider source](${source('src/theme/ThemeProvider.tsx')}) · [Full public API](api.md)\n`;
}

function tokenArtifacts(foundations: TokensFile) {
  const colorGroups = Object.entries(COLOR_ROLE_GROUPS).map(([name, roles]) => ({
    name,
    kind: 'color',
    tokens: roles.map((role) => `${TOKEN_PREFIX}${role}`),
  }));
  const colorTokens = new Set(colorGroups.flatMap(({ tokens }) => tokens));
  const other = {
    name: 'scales-and-other-roles',
    kind: 'other',
    tokens: TOKEN_NAMES.filter((token) => !colorTokens.has(token)),
  };
  const bullets = (tokens: readonly string[]) => tokens.map((token) => `- \`${token}\``).join('\n');
  const colors = colorGroups
    .map(({ name, tokens }) => `### ${name}\n\n${bullets(tokens)}`)
    .join('\n\n');
  return {
    markdown: `# Kit token index\n\nUse these custom properties with \`var(...)\` in CSS. Their values can depend on theme, density or text size. See the [styling guide](styling.md) for setup or download the [machine-readable token index](tokens.json), which also has the value of every token: a colour role in each theme, a row token at each density, the rest as one value.\n\n## Scales and other roles\n\n${bullets(other.tokens)}\n\n## Color roles\n\n${colors}\n\n[Token manifest](${source('tokens/manifest.ts')}) · [Generated token list](${source('src/generated/tokenNames.ts')})\n`,
    // The values are what the Tokens page shows: a colour role as the literal of each theme (`by: 'theme'`), a row token by density, the rest as one value.
    json:
      JSON.stringify(
        {
          revision,
          tokens: TOKEN_NAMES,
          groups: [other, ...colorGroups],
          themes: foundations.themes,
          densities: foundations.densities,
          values: tokenValuesOf(foundations),
        },
        null,
        2,
      ) + '\n',
  };
}

function typecheck(bundles: ReadonlyMap<string, SourceFile[]>) {
  const files = new Map<string, string>();
  const directories = new Set<string>();
  for (const [name, bundle] of bundles) {
    const directory = join(docs, 'content', '.copyable', name);
    for (let path = directory; path !== docs; path = dirname(path)) directories.add(path);
    for (const file of bundle) files.set(join(directory, file.name), file.code);
  }
  const options: ts.CompilerOptions = {
    target: ts.ScriptTarget.ES2023,
    module: ts.ModuleKind.ESNext,
    moduleResolution: ts.ModuleResolutionKind.Bundler,
    jsx: ts.JsxEmit.ReactJSX,
    strict: true,
    exactOptionalPropertyTypes: true,
    noUnusedLocals: true,
    allowImportingTsExtensions: true,
    verbatimModuleSyntax: true,
    noUncheckedSideEffectImports: true,
    skipLibCheck: true,
    noEmit: true,
    types: ['vite/client'],
  };
  const host = ts.createCompilerHost(options);
  const { directoryExists, fileExists, readFile, getSourceFile } = host;
  host.getCurrentDirectory = () => docs;
  host.directoryExists = (path) => directories.has(path) || directoryExists?.(path) === true;
  host.fileExists = (path) => files.has(path) || fileExists(path);
  host.readFile = (path) => files.get(path) ?? readFile(path);
  host.getSourceFile = (path, target, onError, fresh) => {
    const code = files.get(path);
    return code === undefined
      ? getSourceFile(path, target, onError, fresh)
      : ts.createSourceFile(path, code, target);
  };
  const roots = [...files.keys()].filter((path) => !path.endsWith('.css'));
  const diagnostics = ts.getPreEmitDiagnostics(ts.createProgram(roots, options, host));
  if (diagnostics.length) {
    throw new Error(
      `Copyable examples failed typecheck (build @omniviewdev/kit first):\n${ts.formatDiagnosticsWithColorAndContext(diagnostics, host)}`,
    );
  }
}

/** Writes the text for agents into the Kit package, where `llms.txt` and everything it links to is packed with it. */
function writePackage(files: ReadonlyMap<string, string>, index: string) {
  const text = join(kit, 'llms');
  rmSync(text, { recursive: true, force: true });
  for (const [path, content] of files) {
    const target = join(text, path);
    mkdirSync(dirname(target), { recursive: true });
    writeFileSync(target, content);
  }
  writeFileSync(join(kit, 'llms.txt'), index);
  console.log(
    `Wrote llms.txt and ${files.size} files under llms/ into the Kit package at ${revision.slice(0, 12)}.`,
  );
}

function generate(mode: 'site' | 'check' | 'package') {
  const check = mode === 'check';
  assertCleanKit(...(mode === 'package' ? ['package.json'] : []));
  const report = readKit('api/kit.api.md');
  const api = apiDeclarations(report);
  const homes = partEntries(kit);
  const subpaths = partSubpaths().map((entry) => ({
    ...entry,
    file: `api-${entry.specifier.slice(ROOT.length + 1)}.md`,
    text: readKit(entry.report),
  }));
  for (const { text } of subpaths) {
    for (const [name, declarations] of apiDeclarations(text)) api.set(name, declarations);
  }
  const files = new Map<string, string>();
  const snippets = new Map<string, SourceFile[]>([
    ['styling', [{ name: 'App.tsx', code: appExample }]],
  ]);
  const parts = publicParts();
  const { propGroups, resolved } = readNav(parts);
  for (const error of resolved.errors) console.error(`error: ${error}`);
  if (resolved.errors.length)
    throw new Error('Kit navigation has errors; run node scripts/generate.ts --explain-nav.');
  for (const warning of resolved.warnings) console.warn(`warning: ${warning}`);
  if (check && resolved.warnings.length)
    throw new Error('Kit navigation has warnings; run node scripts/generate.ts --explain-nav.');
  const placement = new Map(resolved.parts.map((entry) => [entry.part, entry]));
  const categoryLabels = new Map(
    resolved.sections.flatMap(({ categories }) =>
      categories.map(({ name, label }) => [name, label] as const),
    ),
  );
  const tokenUsage = readTokenUsage(kit, parts);
  const revisionPath = `revisions/${revision}`;
  const tokensFile = buildTokens({
    revision,
    manifest: readKit('tokens/manifest.ts'),
    users: tokenUsers(tokenUsage),
    fallbackDescriptions: tokenGroupNotes,
  });
  const scalesFile = buildScales({
    revision,
    textCss: readKit('src/components/Text/Text.module.css'),
    spacingNotes,
  });
  const iconsFile = buildIcons({
    revision,
    glyphs: readKit('src/components/Icon/glyphs.ts'),
    tags: iconTags,
  });
  const themesFile = buildThemes(revision);
  const foundations = join(docs, 'content', 'foundations.tsx');
  const examples = exampleSources(
    [
      ...kitInputs(kit),
      { group: 'Stack', path: foundations, exportName: 'StackDefault', name: 'Default' },
      { group: 'Text', path: foundations, exportName: 'TextDefault', name: 'Default' },
    ],
    kit,
  );
  const groupParents: Record<string, string> = {
    ChooserPanel: 'ColumnChooser',
    DataTableParity: 'DataTable',
    LogViewParity: 'LogView',
  };
  const examplesByPart = new Map(parts.map((part) => [part, [] as ExampleSource[]]));
  const examplePath = ({ group, name }: ExampleSource) => `examples/${group}/${name}.json`;
  for (const example of examples) {
    const owner = groupParents[example.group] ?? example.group;
    const list = examplesByPart.get(owner);
    if (!list) throw new Error(`Example group ${example.group} has no public component`);
    const path = examplePath(example);
    if (files.has(path)) throw new Error(`Duplicate example ${example.group}.${example.name}`);
    list.push(example);
    snippets.set(`${example.group}.${example.name}`, example.files);
    files.set(path, JSON.stringify({ files: example.files }, null, 2) + '\n');
  }
  for (const [group, part] of Object.entries(groupParents)) {
    if (!examplesByPart.get(part)?.some((example) => example.group === group)) {
      throw new Error(`Missing examples of a second group for ${part}`);
    }
  }
  for (const part of Object.keys(guidance)) {
    if (!examplesByPart.has(part)) throw new Error(`Guidance has no public component: ${part}`);
  }
  const curated: Record<string, string> = {
    Button: 'Primary',
    Chip: 'WithCount',
    IconButton: 'Secondary',
    MissingValue: 'WithReason',
    TextInput: 'Idle',
    Toggle: 'Idle',
  };
  const page = (part: string) => `components/${part.toLowerCase()}.md`;
  const pinned = `Kit source revision: [\`${revision}\`](https://github.com/omniviewdev/omniview/tree/${revision}/packages/kit).`;
  // The catalogue agents read, pinned to the revision. The page does not: it loads `parts/<Part>.json` for the part it shows.
  const catalogue = () =>
    JSON.stringify(
      {
        revision,
        parts: Object.fromEntries(
          [...examplesByPart].map(([part, list]) => [
            part,
            {
              propGroups: propGroups[part],
              tokenUsage: tokenUsage[part],
              examples: list.map((example) => ({
                group: example.group,
                name: example.name,
                caption: example.caption,
                layout: example.layout ?? placement.get(part)!.layout,
                source: examplePath(example),
              })),
            },
          ]),
        ),
      },
      null,
      2,
    ) + '\n';

  for (const part of parts) {
    // A part hidden everywhere has no page, and needs no example to show on one.
    if (placement.get(part)!.hidden === 'all') continue;
    const barrel = `src/components/${part}/index.ts`;
    const exports = barrelExports(barrel);
    const declarations = exports.flatMap((name) => {
      const entry = api.get(name);
      if (!entry) throw new Error(`Public export ${name} is missing from the Kit API report`);
      return entry;
    });
    const guide = guidance[part];
    if (!guide) throw new Error(`Missing guidance for public component ${part}`);
    const list = examplesByPart.get(part) ?? [];
    const regular = list.filter(({ group }) => group === part);
    const preferred =
      curated[part] ??
      (regular.some(({ name }) => name === 'Default') ? 'Default' : regular[0]?.name);
    const primary = regular.find(({ name }) => name === preferred);
    if (!primary)
      throw new Error(`Missing copyable example for ${part}${preferred ? `.${preferred}` : ''}`);
    const location = (example: ExampleSource) => {
      const bundle = `../${examplePath(example)}`;
      if (example.path === foundations) return `[${example.name}](${bundle})`;
      const url = source(relative(kit, example.path), example.line);
      return `[${example.name}](${url}) · [Copyable files](${bundle})`;
    };
    const lines = [
      `# ${part}`,
      pinned,
      `Category: ${categoryLabels.get(placement.get(part)!.category)}.`,
      guide.summary,
      `## Usage\n\n${guide.guidance.map((line) => `- ${line}`).join('\n')}`,
    ];
    for (const group of propGroups[part]) {
      lines.push(`## ${group.name} props`);
      if (!group.props.length) lines.push('No named public props.');
      for (const prop of group.props) {
        const presence = prop.required ? 'required' : 'not required in every case';
        lines.push(
          `- **${prop.name}** (${presence})${prop.description ? ` — ${prop.description}` : ''}\n\n${codeFence(prop.type)}${prop.defaultValue !== undefined ? `\n\nExplicit default:\n\n${codeFence(prop.defaultValue)}` : ''}`,
        );
      }
    }
    if (tokenUsage[part].length) {
      lines.push(
        `## Token usage\n\n${tokenUsage[part]
          .map(
            ({ name, selector, kind, property, path }) =>
              `- \`${name}\` — ${kind}, \`${selector}\` → \`${property}\` ([source](${source(path)}))`,
          )
          .join('\n')}`,
      );
    }
    lines.push(
      `## Copyable example: ${primary.name}\n\nUse the [styling setup](../styling.md).${primary.files.length > 1 ? ' Save these files in the same directory.' : ''}\n\n${primary.files.map(({ name, code }) => `\`${name}\`\n\n${codeFence(code, name.split('.').at(-1))}`).join('\n\n')}\n\n[Download example bundle](../${examplePath(primary)})`,
    );
    const home = homes.get(part)!.specifier;
    const full = subpaths.find(({ specifier }) => specifier === home)?.file ?? 'api.md';
    lines.push(
      `## Public API\n\nImport ${names(exports)} from \`${home}\`. This declaration excerpt is for reference; see the [full API report](../${full}) for referenced types.\n\n${codeFence(declarations.join('\n\n'))}\n\n[Public exports source](${source(barrel)})`,
    );
    lines.push(
      `## Examples\n\n${list.map((example) => `- ${location(example)}${example.group !== part ? ' (parity)' : ''}${example.caption ? ` — ${example.caption}` : ''}`).join('\n')}`,
    );
    files.set(page(part), `${lines.join('\n\n')}\n`);
  }

  const components = resolved.sections
    .flatMap(({ categories }) => categories)
    .flatMap(({ label, parts: members }) => {
      const listed = members.filter(({ hidden }) => hidden !== 'all');
      return listed.length ? [{ label, parts: listed }] : [];
    });
  const index = (prefix: string) =>
    `# Omniview Kit\n\n> Public components, styling and typed examples for @omniviewdev/kit.\n\n${pinned}\n\n## Reference\n\n- [Styling guide](${prefix}styling.md): stylesheet, theme provider and cascade.\n- [Token index](${prefix}tokens.md): CSS custom property names.\n- [Machine-readable tokens](${prefix}tokens.json): token names, groups and values by theme and density.\n- [Public API report](${prefix}api.md): exact exported declarations.\n${subpaths.map(({ specifier, file }) => `- [API report of ${specifier}](${prefix}${file}): what is imported from \`${specifier}\`.\n`).join('')}- [Machine-readable example catalog](${prefix}catalog.json): component groups and copyable source bundles.\n\n${components.map(({ label, parts: members }) => `## ${label}\n\n${members.map(({ part }) => `- [${part}](${prefix}${page(part)})`).join('\n')}`).join('\n\n')}\n`;
  const tokenFiles = tokenArtifacts(tokensFile);
  files.set('styling.md', stylingGuide());
  files.set('tokens.md', tokenFiles.markdown);
  files.set('tokens.json', tokenFiles.json);
  files.set('api.md', report);
  for (const { file, text } of subpaths) files.set(file, text);
  files.set('catalog.json', catalogue());
  // The package ships the pages an agent reads and nothing of the site: its index, its data and the type check of its examples stay with the site.
  if (mode === 'package') {
    writePackage(files, index('llms/'));
    return;
  }

  typecheck(snippets);
  const listed = parts.filter((part) => placement.get(part)!.hidden !== 'all');
  const apiExports = searchExports(
    api,
    new Map<string, { part?: string; owner: string; from?: string }>([
      ...parts.flatMap((part) =>
        barrelExports(`src/components/${part}/index.ts`).map(
          (name) =>
            [
              name,
              { part, owner: placement.get(part)!.label, ...subpathOf(homes.get(part)!) },
            ] as const,
        ),
      ),
      ...Object.keys(FOUNDATION_DIRECTORIES).flatMap((directory) => {
        const owner =
          directory === 'theme'
            ? 'Theming'
            : `${directory.charAt(0).toUpperCase()}${directory.slice(1)}`;
        return barrelExports(`src/${directory}/index.ts`).map((name) => [name, { owner }] as const);
      }),
      // What a subpath exports that no part holds (`groupBy`): the row says where to import it from.
      ...subpaths.flatMap(({ specifier, source: entry }) =>
        read(entry).statements.flatMap((statement) =>
          ts.isExportDeclaration(statement) &&
          statement.exportClause &&
          ts.isNamedExports(statement.exportClause)
            ? statement.exportClause.elements.map(
                ({ name }) => [name.text, { owner: specifier, from: specifier }] as const,
              )
            : [],
        ),
      ),
    ]),
  );
  const propsFile = buildProps(
    revision,
    listed.map((part) => ({ part, propGroups: propGroups[part] })),
  );
  const apiFile = buildApi(revision, apiExports, api);
  const shards = searchShards({
    parts: listed.map((part) => ({
      part,
      ...subpathOf(homes.get(part)!),
      label: placement.get(part)!.label,
      category: categoryLabels.get(placement.get(part)!.category)!,
      summary: guidance[part].summary,
      exports: barrelValues(`src/components/${part}/index.ts`),
      examples: examplesByPart
        .get(part)!
        .filter((example) => isShown(example, part))
        .map(({ name, caption }) => ({ name, caption })),
      usage: guidance[part].guidance,
      props: propGroups[part].flatMap(({ name, props }) =>
        props
          .filter((prop) => !prop.name.startsWith('['))
          .map((prop) => ({
            name: prop.name,
            variant: name.split(' — ')[1] ?? '',
            type: prop.type,
            description: prop.description,
          })),
      ),
    })),
    exports: apiExports,
    tokens: searchTokens(tokensFile),
    icons: iconsFile.icons.map(({ name }) => name),
    themes: THEMES,
    guides: [
      {
        title: 'Styling & setup',
        sections: guideSections(stylingGuide(), `${revisionPath}/styling.md`),
      },
      {
        title: 'For agents',
        sections: [
          {
            href: 'llms.txt',
            heading: 'llms.txt',
            text: 'Pinned Markdown for every component, the API report and token data, for agents and tools that do not run JavaScript.',
          },
        ],
      },
    ] satisfies SearchGuide[],
    synonyms,
    iconTags,
  });
  files.set('llms.txt', index(''));
  const outputs = [...files].map(([path, text]): [string, string] => [
    `${revisionPath}/${path}`,
    text,
  ]);
  outputs.push(['llms.txt', index(`${revisionPath}/`)]);
  outputs.push(
    [`search/${revision}/core.json`, shards.core],
    [`search/${revision}/api.json`, shards.api],
  );
  const counts: PageCounts = {
    components: listed.length,
    categories: resolved.sections
      .flatMap(({ categories }) => categories)
      .filter(({ parts: members }) => members.some(({ hidden }) => hidden !== 'all')).length,
    tokens: TOKEN_NAMES.length,
    tokenGroups: tokensFile.groups.length,
    colorRoles: tokensFile.groups
      .filter(({ kind }) => kind === 'color')
      .reduce((sum, { tokens: members }) => sum + members.length, 0),
    themes: THEMES.length,
    icons: iconsFile.icons.length,
    props: propsFile.rows.length,
    propNames: new Set(propsFile.rows.map(({ name }) => name)).size,
    exports: apiFile.exports.length,
  };
  outputs.push([
    'nav.json',
    navJson(
      resolved,
      new Map(
        parts.map((part) => [
          part,
          {
            summary: guidance[part].summary,
            examples: examplesByPart.get(part)!.filter((example) => isShown(example, part)).length,
          },
        ]),
      ),
      counts,
    ),
  ]);
  // The data of the pages that are not a component's: each page loads its own, compact, since nobody reads them but the pages.
  outputs.push(
    ['foundations/tokens.json', JSON.stringify(tokensFile)],
    ['foundations/scales.json', JSON.stringify(scalesFile)],
    ['foundations/icons.json', JSON.stringify(iconsFile)],
    ['foundations/themes.json', JSON.stringify(themesFile)],
    ['reference/props.json', JSON.stringify(propsFile)],
    ['reference/api.json', JSON.stringify(apiFile)],
  );
  // One file per part, which its page loads when it opens: compact, because nobody reads it but the page.
  for (const part of parts) {
    const { layout, hidden } = placement.get(part)!;
    if (hidden === 'all') continue;
    const file = buildPartFile({
      part,
      from: homes.get(part)!.specifier,
      preferred: curated[part],
      examples: examplesByPart.get(part)!,
      layout,
      bundle: (example) => `${revisionPath}/${examplePath(example)}`,
      exports: barrelValues(`src/components/${part}/index.ts`),
      usage: guidance[part].guidance,
      propGroups: propGroups[part],
      tokenUsage: tokenUsage[part],
    });
    outputs.push([`parts/${part}.json`, JSON.stringify(file)]);
  }
  // What an earlier run wrote and this one does not is stale: a part that is gone, an example that was renamed.
  const wanted = new Set(outputs.map(([path]) => path));
  const stale: string[] = [];
  for (const [directory, extension] of [
    [`${revisionPath}/components`, '.md'],
    [`${revisionPath}/examples`, '.json'],
    ['parts', '.json'],
    ['foundations', '.json'],
    ['reference', '.json'],
  ] as const) {
    const path = join(output, directory);
    if (!existsSync(path)) continue;
    for (const entry of readdirSync(path, { recursive: true, withFileTypes: true })) {
      if (!entry.isFile() || !entry.name.endsWith(extension)) continue;
      const artifact = relative(output, join(entry.parentPath, entry.name));
      if (!wanted.has(artifact)) stale.push(artifact);
    }
  }
  // The catalogue of every part in one file, which the page read before it had `parts/`: nothing loads it now, and a build would still deploy it.
  if (existsSync(join(output, 'catalog.json'))) stale.push('catalog.json');
  for (const [path, text] of outputs) {
    const target = join(output, path);
    if (existsSync(target) && readFileSync(target, 'utf8') === text) continue;
    if (check) {
      stale.push(path);
    } else {
      mkdirSync(dirname(target), { recursive: true });
      writeFileSync(target, text);
    }
  }
  if (check && stale.length)
    throw new Error(`Generated docs differ. Run node scripts/generate.ts.\n${stale.join('\n')}`);
  for (const path of stale) rmSync(join(output, path));
  console.log(
    `${check ? 'Checked' : 'Generated'} ${outputs.length} Kit docs at ${revision.slice(0, 12)}; typechecked ${examples.length} example bundles and styling setup.`,
  );
}

const args = process.argv.slice(2);
if (
  args.length > 1 ||
  (args.length === 1 &&
    args[0] !== '--check' &&
    args[0] !== '--package' &&
    args[0] !== '--explain-nav')
) {
  throw new Error('Usage: node scripts/generate.ts [--check | --package | --explain-nav]');
}
if (args[0] === '--explain-nav') explainNav();
else generate(args[0] === '--check' ? 'check' : args[0] === '--package' ? 'package' : 'site');
