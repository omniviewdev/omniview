/**
 * Emits declarations for the curated entries into `<dist>/ui-v2/`, without the legacy barrel (tsconfig.ui-v2.json).
 * Managed builds can stage `<dist>` elsewhere, in the same directory the Vite build writes to. Declaration errors fail the build.
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import ts from 'typescript';

const root = path.resolve(import.meta.dirname, '..');
const outDir = path.join(
  path.resolve(root, process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || 'dist'),
  'ui-v2',
);

const configPath = path.join(root, 'tsconfig.ui-v2.json');
const read = ts.readConfigFile(configPath, ts.sys.readFile);
if (read.error !== undefined) {
  throw new Error(ts.flattenDiagnosticMessageText(read.error.messageText, '\n'));
}

const parsed = ts.parseJsonConfigFileContent(
  read.config,
  ts.sys,
  root,
  { outDir, rootDir: path.join(root, 'src') },
  configPath,
);
const program = ts.createProgram({ rootNames: parsed.fileNames, options: parsed.options });
const emitted = program.emit();
const diagnostics = [
  ...parsed.errors,
  ...ts.getPreEmitDiagnostics(program),
  ...emitted.diagnostics,
];
if (diagnostics.length > 0 || emitted.emitSkipped) {
  throw new Error(
    ts.formatDiagnostics(diagnostics, {
      getCanonicalFileName: (name) => name,
      getCurrentDirectory: () => root,
      getNewLine: () => '\n',
    }),
  );
}

// The window is never sent how a connection signs in or what it was called before (`controller.shown` in
// backend/pkg/plugin/resource), so the public types do not have them. The bindings are generated from the SDK's Go types,
// which do.
function leaveOut(file: string, declaration: RegExp): void {
  const target = path.join(outDir, 'bindings/github.com/omniviewdev/plugin-sdk/pkg', file);
  const source = readFileSync(target, 'utf8');
  const kept = source.replace(declaration, '');
  if (kept === source) {
    throw new Error(
      `${file} no longer declares what the public types leave out: ${declaration.source}`,
    );
  }
  writeFileSync(target, kept);
}

leaveOut(
  'types/models.d.ts',
  /(?: {4}\/\*\*\n(?: {5}\*.*\n)*? {5}\*\/\n)? {4}"signIn"\?: link\$0\.SignIns;\n/,
);
leaveOut(
  'link/models.d.ts',
  /\/\*\*\n(?: \*.*\n)*? \*\/\nexport declare class SignIn \{\n(?: {4}.*\n)*?\}\n/,
);
leaveOut('link/models.d.ts', /\/\*\*\n(?: \*.*\n)*? \*\/\nexport type SignIns = SignIn\[\];\n/);
leaveOut(
  'types/models.d.ts',
  /(?: {4}\/\*\*\n(?: {5}\*.*\n)*? {5}\*\/\n)? {4}"formerIds"\?: FormerIDs;\n/,
);
leaveOut('types/models.d.ts', /\/\*\*\n(?: \*.*\n)*? \*\/\nexport type FormerIDs = string\[\];\n/);

console.log(
  `ui/v2 declarations: ${String(program.getSourceFiles().filter((file) => !file.isDeclarationFile).length)} files into ${path.relative(root, outDir)}/`,
);
