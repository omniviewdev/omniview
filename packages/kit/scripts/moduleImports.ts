import { parseSync } from 'vite';

/** Read Vite's native module records without materializing the entire vendor AST in JS. */
export function moduleImports(file: string, script: string): string[] {
  const parsed = parseSync(file, script);
  if (parsed.errors.length) {
    throw new Error(`${file}: ${parsed.errors.map((error) => error.message).join('\n')}`);
  }

  const imports = parsed.module.staticImports.map((item) => item.moduleRequest.value);
  // An empty `export {} from` has side effects but no entry in the export table.
  // Consult the syntax tree if an empty list (possibly with comments) is possible.
  if (/\bexport\s*(?:\/|\{\s*[}/])/.test(script)) {
    for (const node of parsed.program.body) {
      if (
        (node.type === 'ExportNamedDeclaration' || node.type === 'ExportAllDeclaration') &&
        node.source
      ) {
        imports.push(node.source.value);
      }
    }
  } else {
    for (const item of parsed.module.staticExports) {
      const request = item.entries[0]?.moduleRequest;
      if (request) {
        imports.push(request.value);
      }
    }
  }

  // Dynamic records give spans, not decoded strings. Parse just the argument to
  // distinguish literals (including escapes) from computed paths without evaluation.
  for (const {
    moduleRequest: { start, end },
  } of parsed.module.dynamicImports) {
    const statement = parseSync(file, `(${script.slice(start, end)})`, { preserveParens: false })
      .program.body[0];
    if (statement?.type !== 'ExpressionStatement') {
      continue;
    }

    const source = statement.expression;
    if (source.type === 'Literal' && typeof source.value === 'string') {
      imports.push(source.value);
    }

    if (source.type === 'TemplateLiteral' && !source.expressions.length) {
      const value = source.quasis[0]?.value.cooked;
      if (value != null) {
        imports.push(value);
      }
    }
  }

  return imports;
}
