import path from 'node:path';
import ts from 'typescript';

/*
 * The `member:` items of the contribution. One rule: what the author WROTE is walked beside the declared `ContributionV1`, never the widened type of it. A value is followed through `const` initializers, the returns of the functions of the
 * plugin's own modules, spreads, elements, computed keys and both branches of a condition, down to the object, list or function that is written; the literals written there say which branch of a union it is. A condition that is a literal
 * `true` or `false`, or a define the build replaces, keeps the branch that stays, and no more is computed. What cannot be followed, such as a call into a package or a value made as the plugin runs, adds nothing, and its place is told.
 * The keys are spelled as the runtime's `surface.ts` spells them, and more than one spelling is offered where it has more than one: the snapshot keeps the one it has. Type errors are not read: they are not this build's to fail on.
 */

const declaredModule = '@omniviewdev/runtime/ui/pages/v1';
const exported = 'contributionV1';
/** A contribution is written, so it is shallow; these are what stop a value or a type that refers to itself. */
const maxDepth = 16;
const maxSteps = 64;
/** A value that two places hold is walked for each; this bounds a graph of them. */
const maxVisits = 20_000;

export type Written = {
  readonly keys: ReadonlySet<string>;
  /** Where a value with members of the contract could not be followed, as `file:line:column`. */
  readonly missed: readonly string[];
};

export type Build = {
  /** Whether a file is the plugin's own source. */
  readonly own: (file: string) => boolean;
  /** What the build replaces by `true` or `false`, by the text it replaces. */
  readonly defines: ReadonlyMap<string, boolean>;
};

/** What the parameters of the function being read were given. */
type Env = ReadonlyMap<ts.Symbol, Expression>;
type Expression = { readonly node: ts.Expression; readonly env: Env };
/** What an expression comes to: something that is written, or nothing that is known. */
type Value =
  | { readonly kind: 'object'; readonly props: ReadonlyMap<string, readonly Expression[]>; readonly rest: readonly Expression[] }
  | { readonly kind: 'list'; readonly items: readonly Expression[] }
  | { readonly kind: 'function'; readonly fn: ts.FunctionLikeDeclaration; readonly env: Env }
  | { readonly kind: 'literal'; readonly text: string | undefined }
  | { readonly kind: 'unknown'; readonly node: ts.Node };

const empty: Env = new Map();

export function writtenMembers(root: string, entry: string, build: Build): Written {
  const nothing: Written = { keys: new Set(), missed: [] };
  const config = ts.findConfigFile(root, ts.sys.fileExists);
  const parsed = config === undefined ? undefined : ts.getParsedCommandLineOfConfigFile(config, {}, { ...ts.sys, onUnRecoverableConfigFileDiagnostic: () => undefined });
  const options: ts.CompilerOptions = {
    ...parsed?.options,
    allowJs: true,
    // A project that says nothing of JSX, such as one with no tsconfig of its own, still has files of it to read.
    jsx: parsed?.options.jsx ?? ts.JsxEmit.Preserve,
    module: ts.ModuleKind.ESNext,
    moduleResolution: ts.ModuleResolutionKind.Bundler,
    noEmit: true,
    skipLibCheck: true,
    strictNullChecks: true,
    types: [],
    // What is read is the plugin's source and the contract: the DOM's declarations would be read for nothing.
    lib: ['lib.es5.d.ts'],
  };
  const declarations = ts.resolveModuleName(declaredModule, path.resolve(entry), options, ts.sys).resolvedModule?.resolvedFileName;
  if (declarations === undefined) {
    return nothing;
  }

  const program = ts.createProgram([path.resolve(entry), declarations], options);
  const checker = program.getTypeChecker();
  const exportOf = (file: string, name: string): ts.Symbol | undefined => {
    const source = program.getSourceFile(file);
    const module = source && checker.getSymbolAtLocation(source);
    const found = module && checker.getExportsOfModule(module).find(symbol => symbol.name === name);
    return found && original(checker, found);
  };

  const written = exportOf(path.resolve(entry), exported);
  const contract = exportOf(declarations, 'ContributionV1');
  const declaration = written?.valueDeclaration;
  if (!declaration || contract === undefined || !ts.isVariableDeclaration(declaration) || !declaration.initializer) {
    return nothing;
  }

  const reader = new Reader(checker, build, path.dirname(declarations));
  reader.walk([{ node: declaration.initializer, env: empty }], checker.getDeclaredTypeOfSymbol(contract), ['ContributionV1'], 0);
  return { keys: reader.keys, missed: [...reader.missed] };
}

const original = (checker: ts.TypeChecker, symbol: ts.Symbol): ts.Symbol => symbol.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(symbol) : symbol;

const isList = (checker: ts.TypeChecker, type: ts.Type): type is ts.TypeReference => checker.isArrayType(type) || checker.isTupleType(type);

const branchesOf = (checker: ts.TypeChecker, declared: ts.Type): ts.Type[] => {
  const type = checker.getNonNullableType(declared);
  return type.isUnion() ? type.types : [type];
};

const isObject = (type: ts.Type): boolean => (type.flags & (ts.TypeFlags.Object | ts.TypeFlags.Intersection)) !== 0;

function literalOf(type: ts.Type): string | undefined {
  if (type.isStringLiteral()) {
    return type.value;
  }

  return type.flags & ts.TypeFlags.BooleanLiteral ? (type as ts.Type & { intrinsicName: string }).intrinsicName : undefined;
}

/** The literal members of a branch of a union, which tell it apart. */
function tagsOf(checker: ts.TypeChecker, branch: ts.Type): Array<readonly [field: string, value: string]> {
  return checker.getPropertiesOfType(branch).flatMap(property => {
    const value = literalOf(checker.getTypeOfSymbol(property));
    return value === undefined ? [] : [[property.name, value] as const];
  });
}

/** The names under which the snapshot lists the members of a type that has a name of its own. */
function namesOf(type: ts.Type): string[] {
  const own = type.symbol && type.symbol.flags & (ts.SymbolFlags.Interface | ts.SymbolFlags.Class) ? type.symbol.name : undefined;
  return [type.aliasSymbol?.name, own].filter(name => name !== undefined);
}

class Reader {
  readonly keys = new Set<string>();
  readonly missed = new Set<string>();
  private visits = 0;
  /** The expressions being resolved, which ends a value that holds itself. */
  private readonly open = new Set<ts.Node>();

  constructor(private readonly checker: ts.TypeChecker, private readonly build: Build, private readonly contractFolder: string) {}

  /** Records what is written of the values that stand where the contract declares a type. */
  walk(expressions: readonly Expression[], declared: ts.Type, paths: readonly string[], depth: number): void {
    if (depth > maxDepth || ++this.visits > maxVisits) {
      return;
    }

    const branches = branchesOf(this.checker, declared);
    for (const expression of expressions) {
      for (const value of this.resolve(expression, 0)) {
        if (value.kind === 'object') {
          this.object(value, branches, declared, paths, depth);
        } else if (value.kind === 'list') {
          for (const branch of branches.filter(type => isList(this.checker, type))) {
            const element = this.checker.getTypeArguments(branch)[0];
            if (element) {
              this.walk(value.items, element, paths, depth + 1);
            }
          }
        } else if (value.kind === 'function') {
          for (const signature of branches.flatMap(branch => branch.getCallSignatures())) {
            const result = signature.getReturnType();
            // What a component draws, or a callback gives nothing of, has no member of the contract to report.
            if (this.hasMembers(result, 0)) {
              this.walk(this.returns(value.fn, value.env), result, paths.map(at => `${at}.()`), depth + 1);
            }
          }
        } else if (value.kind === 'unknown' && this.hasMembers(declared, 0)) {
          const source = value.node.getSourceFile();
          const at = source.getLineAndCharacterOfPosition(value.node.getStart());
          this.missed.add(`${source.fileName}:${String(at.line + 1)}:${String(at.character + 1)}`);
        }
      }
    }
  }

  private object(value: Extract<Value, { kind: 'object' }>, branches: readonly ts.Type[], declared: ts.Type, paths: readonly string[], depth: number): void {
    const objects = branches.filter(type => isObject(type) && !isList(this.checker, type));
    const fitting = objects.filter(branch => tagsOf(this.checker, branch).every(([field, tag]) => {
      const given = value.props.get(field);
      return !given || given.some(expression => this.resolve(expression, 0).some(found => found.kind === 'literal' && found.text === tag));
    }));
    for (const branch of fitting) {
      const tags = objects.length > 1 ? tagsOf(this.checker, branch).map(([field, literal]) => `[${field}=${literal}]`) : [];
      const bases = [...new Set([...paths, ...namesOf(branch), ...namesOf(this.checker.getNonNullableType(declared))])];
      const index = this.checker.getIndexTypeOfType(branch, ts.IndexKind.String);
      for (const [name, given] of value.props) {
        const wanted = this.checker.getPropertyOfType(branch, name);
        if (!wanted) {
          // A record of the contract: its keys are the author's own names, and its values are walked where it stands.
          if (index) {
            this.walk(given, index, paths, depth + 1);
          }

          continue;
        }

        for (const base of bases) {
          for (const tag of ['', ...tags]) {
            this.keys.add(`member:${base}${tag}.${name}`);
          }
        }

        this.walk(given, this.checker.getTypeOfSymbol(wanted), bases.map(base => `${base}.${name}`), depth + 1);
      }

      if (index) {
        this.walk(value.rest, index, paths, depth + 1);
      }
    }
  }

  /** Whether a type, or what it holds, has a member that the contract declares. */
  private hasMembers(declared: ts.Type, depth: number): boolean {
    return depth < 4 && branchesOf(this.checker, declared).some(type => {
      if (isList(this.checker, type)) {
        const element = this.checker.getTypeArguments(type)[0];
        return element !== undefined && this.hasMembers(element, depth + 1);
      }

      if (!isObject(type)) {
        return false;
      }

      const index = this.checker.getIndexTypeOfType(type, ts.IndexKind.String);
      return this.checker.getPropertiesOfType(type).some(property => property.declarations?.some(held => held.getSourceFile().fileName.startsWith(this.contractFolder)))
        || (index !== undefined && this.hasMembers(index, depth + 1));
    });
  }

  private resolve({ node, env }: Expression, steps: number): Value[] {
    if (steps > maxSteps || this.open.has(node)) {
      return [];
    }

    this.open.add(node);
    try {
      return this.read(node, env, steps);
    } finally {
      this.open.delete(node);
    }
  }

  private read(node: ts.Expression, env: Env, steps: number): Value[] {
    const next = (inner: ts.Expression, scope: Env = env) => this.resolve({ node: inner, env: scope }, steps + 1);
    if (ts.isParenthesizedExpression(node) || ts.isAsExpression(node) || ts.isSatisfiesExpression(node) || ts.isNonNullExpression(node) || ts.isTypeAssertionExpression(node) || ts.isAwaitExpression(node)) {
      return next(node.expression);
    }

    if (ts.isObjectLiteralExpression(node)) {
      return this.literalObject(node, env, steps);
    }

    if (ts.isArrayLiteralExpression(node)) {
      const items = node.elements.flatMap(element => {
        if (!ts.isSpreadElement(element)) {
          return ts.isOmittedExpression(element) ? [] : [{ node: element, env }];
        }

        return next(element.expression).flatMap(found => found.kind === 'list' ? found.items : []);
      });
      return [{ kind: 'list', items }];
    }

    if (ts.isArrowFunction(node) || ts.isFunctionExpression(node)) {
      return [{ kind: 'function', fn: node, env }];
    }

    if (ts.isStringLiteralLike(node)) {
      return [{ kind: 'literal', text: node.text }];
    }

    if (node.kind === ts.SyntaxKind.TrueKeyword || node.kind === ts.SyntaxKind.FalseKeyword) {
      return [{ kind: 'literal', text: node.getText() }];
    }

    if (ts.isNumericLiteral(node) || node.kind === ts.SyntaxKind.NullKeyword || ts.isTemplateExpression(node) || ts.isPrefixUnaryExpression(node) || ts.isJsxElement(node) || ts.isJsxSelfClosingElement(node) || ts.isJsxFragment(node)) {
      return [{ kind: 'literal', text: undefined }];
    }

    if (ts.isConditionalExpression(node)) {
      const holds = this.constant(node.condition);
      return [...holds === false ? [] : next(node.whenTrue), ...holds === true ? [] : next(node.whenFalse)];
    }

    if (ts.isBinaryExpression(node)) {
      const operator = node.operatorToken.kind;
      const holds = this.constant(node.left);
      if (operator === ts.SyntaxKind.AmpersandAmpersandToken) {
        return holds === false ? [] : next(node.right);
      }

      if (operator === ts.SyntaxKind.BarBarToken || operator === ts.SyntaxKind.QuestionQuestionToken) {
        return [...next(node.left), ...holds === true ? [] : next(node.right)];
      }

      return operator === ts.SyntaxKind.CommaToken ? next(node.right) : [{ kind: 'literal', text: undefined }];
    }

    if (ts.isIdentifier(node)) {
      // The name of a shorthand property is also the property: what it stands for is asked of the property.
      const symbol = node.parent && ts.isShorthandPropertyAssignment(node.parent) && node.parent.name === node
        ? this.checker.getShorthandAssignmentValueSymbol(node.parent)
        : this.checker.getSymbolAtLocation(node);
      return node.text === 'undefined' ? [] : this.named(node, symbol, env, steps);
    }

    if (ts.isPropertyAccessExpression(node) || ts.isElementAccessExpression(node)) {
      return this.member(node, env, steps);
    }

    if (ts.isCallExpression(node)) {
      return this.call(node, env, steps);
    }

    return [{ kind: 'unknown', node }];
  }

  private constant(node: ts.Expression): boolean | undefined {
    if (ts.isParenthesizedExpression(node)) {
      return this.constant(node.expression);
    }

    if (ts.isPrefixUnaryExpression(node) && node.operator === ts.SyntaxKind.ExclamationToken) {
      const inner = this.constant(node.operand);
      return inner === undefined ? undefined : !inner;
    }

    if (node.kind === ts.SyntaxKind.TrueKeyword || node.kind === ts.SyntaxKind.FalseKeyword) {
      return node.kind === ts.SyntaxKind.TrueKeyword;
    }

    return this.build.defines.get(node.getText());
  }

  private literalObject(node: ts.ObjectLiteralExpression, env: Env, steps: number): Value[] {
    const props = new Map<string, Expression[]>();
    const rest: Expression[] = [];
    const put = (name: string, given: readonly Expression[]) => props.set(name, [...given]);
    for (const property of node.properties) {
      if (ts.isSpreadAssignment(property)) {
        const found = this.resolve({ node: property.expression, env }, steps + 1);
        // Each branch of what is spread may be what is there, so what two give of one name is both.
        const spread = new Map<string, Expression[]>();
        for (const value of found) {
          if (value.kind === 'object') {
            for (const [name, given] of value.props) {
              spread.set(name, [...spread.get(name) ?? [], ...given]);
            }

            rest.push(...value.rest);
          } else if (value.kind === 'unknown') {
            rest.push({ node: property.expression, env });
          }
        }

        const sure = found.length === 1;
        for (const [name, given] of spread) {
          props.set(name, sure ? given : [...props.get(name) ?? [], ...given]);
        }

        continue;
      }

      const name = this.nameOf(property.name, env, steps);
      const given = ts.isPropertyAssignment(property) ? property.initializer : ts.isShorthandPropertyAssignment(property) ? property.name : undefined;

      if (ts.isMethodDeclaration(property) || ts.isGetAccessorDeclaration(property)) {
        // A method is a function that is written here; a getter stands for what it returns.
        if (name !== undefined) {
          put(name, ts.isGetAccessorDeclaration(property) ? this.returns(property, env) : [{ node: ts.factory.createIdentifier(name), env }]);
        }

        continue;
      }

      if (!given) {
        continue;
      }

      if (name === undefined) {
        rest.push({ node: given, env });
      } else {
        put(name, [{ node: given, env }]);
      }
    }

    return [{ kind: 'object', props, rest }];
  }

  private nameOf(name: ts.PropertyName | undefined, env: Env, steps: number): string | undefined {
    if (!name) {
      return undefined;
    }

    if (!ts.isComputedPropertyName(name)) {
      return ts.isPrivateIdentifier(name) ? undefined : name.text;
    }

    const [found] = this.resolve({ node: name.expression, env }, steps + 1);
    return found?.kind === 'literal' ? found.text : undefined;
  }

  /** What a name stands for: a parameter's argument, a `const`'s initializer or a function of the plugin's own. */
  private named(at: ts.Node, found: ts.Symbol | undefined, env: Env, steps: number): Value[] {
    const unknown: Value[] = [{ kind: 'unknown', node: at }];
    if (!found) {
      return unknown;
    }

    const symbol = original(this.checker, found);
    const held = env.get(symbol);
    if (held) {
      return this.resolve(held, steps + 1);
    }

    const declaration = symbol.valueDeclaration;
    if (!declaration || !this.build.own(declaration.getSourceFile().fileName) || declaration.getSourceFile().isDeclarationFile) {
      return unknown;
    }

    if (ts.isFunctionDeclaration(declaration)) {
      return [{ kind: 'function', fn: declaration, env: empty }];
    }

    if (ts.isVariableDeclaration(declaration) && declaration.initializer && ts.getCombinedNodeFlags(declaration) & ts.NodeFlags.Const) {
      return this.resolve({ node: declaration.initializer, env: empty }, steps + 1);
    }

    return unknown;
  }

  private member(node: ts.PropertyAccessExpression | ts.ElementAccessExpression, env: Env, steps: number): Value[] {
    let name: string | undefined;
    if (ts.isPropertyAccessExpression(node)) {
      name = node.name.text;
      // A name of a namespace of the plugin's own, or an enum's.
      const direct = this.checker.getSymbolAtLocation(node.name);
      if (ts.isIdentifier(node.expression) && (this.checker.getSymbolAtLocation(node.expression)?.flags ?? 0) & ts.SymbolFlags.Alias) {
        const target = original(this.checker, this.checker.getSymbolAtLocation(node.expression)!);
        if (target.flags & ts.SymbolFlags.Module) {
          return this.named(node, direct, env, steps);
        }
      }
    } else {
      const [found] = this.resolve({ node: node.argumentExpression, env }, steps + 1);
      name = found?.kind === 'literal' ? found.text : ts.isNumericLiteral(node.argumentExpression) ? node.argumentExpression.text : undefined;
    }

    return this.resolve({ node: node.expression, env }, steps + 1).flatMap((from): Value[] => {
      if (from.kind === 'object') {
        const given = name === undefined ? [...from.props.values()].flat() : from.props.get(name) ?? [];
        return given.flatMap(expression => this.resolve(expression, steps + 1));
      }

      if (from.kind === 'list') {
        const picked = name === undefined ? from.items : from.items.slice(Number(name), Number(name) + 1);
        return picked.flatMap(expression => this.resolve(expression, steps + 1));
      }

      return [{ kind: 'unknown', node }];
    });
  }

  private call(node: ts.CallExpression, env: Env, steps: number): Value[] {
    const unknown: Value[] = [{ kind: 'unknown', node }];
    const argument = (at: number) => {
      const given = node.arguments[at];
      return given ? this.resolve({ node: given, env }, steps + 1) : [];
    };

    const callee = node.expression;
    if (ts.isPropertyAccessExpression(callee)) {
      const method = callee.name.text;
      const on = callee.expression.getText();
      if (on === 'Object' && method === 'freeze') {
        return argument(0);
      }

      if (on === 'Object' && method === 'assign') {
        const all = node.arguments.map((_, at) => argument(at)).flat().filter(value => value.kind === 'object');
        return [{ kind: 'object', props: new Map(all.flatMap(value => [...value.props])), rest: all.flatMap(value => value.rest) }];
      }

      // Records that are generated: `Object.fromEntries(names.map(name => [name, value]))`.
      if (on === 'Object' && method === 'fromEntries') {
        const rest = argument(0).flatMap(list => list.kind === 'list' ? list.items.flatMap(item => this.resolve(item, steps + 1).flatMap(pair => pair.kind === 'list' ? pair.items.slice(1, 2) : [])) : []);
        return rest.length > 0 ? [{ kind: 'object', props: new Map(), rest }] : unknown;
      }

      if (method === 'map' || method === 'flatMap') {
        const fns = argument(0).filter(value => value.kind === 'function');
        const items = fns.flatMap(value => this.returns(value.fn, value.env));
        if (items.length === 0) {
          return unknown;
        }

        return method === 'map'
          ? [{ kind: 'list', items }]
          : [{ kind: 'list', items: items.flatMap(item => this.resolve(item, steps + 1).flatMap(found => found.kind === 'list' ? found.items : [item])) }];
      }
    }

    const values = this.resolve({ node: callee, env }, steps + 1).flatMap((found): Value[] => {
      if (found.kind !== 'function') {
        return unknown;
      }

      const given = new Map(found.env);
      found.fn.parameters.forEach((parameter, at) => {
        const symbol = this.checker.getSymbolAtLocation(parameter.name);
        const value = node.arguments[at] ?? parameter.initializer;
        if (symbol && value) {
          given.set(symbol, { node: value, env });
        }
      });
      return this.returns(found.fn, given).flatMap(expression => this.resolve(expression, steps + 1));
    });
    return values.length > 0 ? values : unknown;
  }

  /** What a function that is written returns. */
  private returns(fn: ts.FunctionLikeDeclaration, env: Env): Expression[] {
    if (!fn.body) {
      return [];
    }

    if (!ts.isBlock(fn.body)) {
      return [{ node: fn.body, env }];
    }

    const found: Expression[] = [];
    const visit = (node: ts.Node): void => {
      if (ts.isReturnStatement(node)) {
        if (node.expression) {
          found.push({ node: node.expression, env });
        }
      } else if (!ts.isFunctionLike(node)) {
        ts.forEachChild(node, visit);
      }
    };

    ts.forEachChild(fn.body, visit);
    return found;
  }
}
