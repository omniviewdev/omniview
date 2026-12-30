import path from 'node:path';
import ts from 'typescript';

/*
 * The `member:` items of the contribution. One rule, both ways: a member is reported only when it is certain that it is written, and whatever is not certain is told, never dropped in silence.
 * What the author WROTE is walked beside the declared `ContributionV1`, never the widened type of it. A value is followed through `const` initializers, the returns of the functions of the plugin's own modules, spreads, elements,
 * computed keys, both branches of a condition, `useMemo`, `.map`, `.flatMap`, `.filter` and `Object`'s `entries`, `fromEntries`, `assign` and `freeze`, down to the object, list or function that is written; the literals written there say
 * which branch of a union it is, and an object whose branch is not known is none of them. A condition that is a literal `true` or `false`, or a define the build replaces, keeps the branch that stays, and no more is computed.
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
  /** Each place where a value of the contract could not be followed: its path in the contribution, and its file and line. */
  readonly missed: ReadonlyArray<{
    readonly at: string;
    readonly file: string;
    readonly line: number;
  }>;
};

export type Build = {
  /** Whether a file is the plugin's own source. */
  readonly own: (file: string) => boolean;
  /** What the build replaces by `true` or `false`, by the text it replaces. */
  readonly defines: ReadonlyMap<string, boolean>;
};

/** What the parameters of the function being read were given. */
type Env = ReadonlyMap<ts.Symbol, readonly Expression[]>;
/** Something to resolve: an expression or a method as written, or what has been resolved already. */
type Expression =
  | { readonly node: ts.Expression | ts.MethodDeclaration; readonly env: Env }
  | { readonly value: Value };
/** What an expression comes to: something that is written, or nothing that is known. */
type Value =
  | {
      readonly kind: 'object';
      readonly node: ts.Node;
      readonly props: ReadonlyMap<string, readonly Expression[]>;
      readonly rest: readonly Expression[];
    }
  | { readonly kind: 'list'; readonly items: readonly Expression[] }
  | { readonly kind: 'function'; readonly fn: ts.FunctionLikeDeclaration; readonly env: Env }
  | { readonly kind: 'literal'; readonly text: string | undefined }
  | { readonly kind: 'unknown'; readonly node: ts.Node };
type Where = { readonly paths: readonly string[]; readonly at: string; readonly depth: number };

const empty: Env = new Map();

export function writtenMembers(root: string, entry: string, build: Build): Written {
  const config = ts.findConfigFile(root, ts.sys.fileExists);
  const parsed =
    config === undefined
      ? undefined
      : ts.getParsedCommandLineOfConfigFile(
          config,
          {},
          { ...ts.sys, onUnRecoverableConfigFileDiagnostic: () => undefined },
        );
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
    lib: ['lib.es5.d.ts', 'lib.es2015.promise.d.ts'],
  };
  const nothing: Written = { keys: new Set(), missed: [] };
  const declarations = ts.resolveModuleName(declaredModule, path.resolve(entry), options, ts.sys)
    .resolvedModule?.resolvedFileName;
  if (declarations === undefined) {
    return nothing;
  }

  const program = ts.createProgram([path.resolve(entry), declarations], options);
  const checker = program.getTypeChecker();
  const exportOf = (file: string, name: string): ts.Symbol | undefined => {
    const source = program.getSourceFile(file);
    const module = source && checker.getSymbolAtLocation(source);
    const found =
      module && checker.getExportsOfModule(module).find((symbol) => symbol.name === name);
    return found && original(checker, found);
  };

  const written = exportOf(path.resolve(entry), exported);
  const contract = exportOf(declarations, 'ContributionV1');
  const declaration = written?.valueDeclaration;
  if (!written || !declaration || contract === undefined) {
    return nothing;
  }

  const reader = new Reader(
    checker,
    build,
    path.dirname(declarations),
    changedIn(
      checker,
      program
        .getSourceFiles()
        .filter((source) => !source.isDeclarationFile && build.own(source.fileName)),
    ),
  );
  // The name is read as any other is, so that what is wrong with its declaration is told.
  const name =
    ts.isVariableDeclaration(declaration) && ts.isIdentifier(declaration.name)
      ? declaration.name
      : undefined;
  if (name) {
    reader.walk([{ node: name, env: empty }], checker.getDeclaredTypeOfSymbol(contract), {
      paths: ['ContributionV1'],
      at: '',
      depth: 0,
    });
  } else {
    reader.miss(declaration, '');
  }

  return { keys: reader.keys, missed: [...reader.missed.values()] };
}

const original = (checker: ts.TypeChecker, symbol: ts.Symbol): ts.Symbol =>
  symbol.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(symbol) : symbol;

const isList = (checker: ts.TypeChecker, type: ts.Type): type is ts.TypeReference =>
  checker.isArrayType(type) || checker.isTupleType(type);

/** The branches of a type, with what a promise gives in the place of the promise. */
function branchesOf(checker: ts.TypeChecker, declared: ts.Type): ts.Type[] {
  const type = checker.getNonNullableType(declared);
  return (type.isUnion() ? type.types : [type]).flatMap((branch) => {
    const [given] =
      branch.symbol?.name === 'Promise' ? checker.getTypeArguments(branch as ts.TypeReference) : [];
    return given ? branchesOf(checker, given) : [branch];
  });
}

const isObject = (type: ts.Type): boolean =>
  (type.flags & (ts.TypeFlags.Object | ts.TypeFlags.Intersection)) !== 0;

function literalOf(type: ts.Type): string | undefined {
  if (type.isStringLiteral()) {
    return type.value;
  }

  return type.flags & ts.TypeFlags.BooleanLiteral
    ? (type as ts.Type & { intrinsicName: string }).intrinsicName
    : undefined;
}

/** The literal members of a branch of a union, which tell it apart. */
function tagsOf(
  checker: ts.TypeChecker,
  branch: ts.Type,
): Array<readonly [field: string, value: string, optional: boolean]> {
  return checker.getPropertiesOfType(branch).flatMap((property) => {
    const value = literalOf(checker.getNonNullableType(checker.getTypeOfSymbol(property)));
    return value === undefined
      ? []
      : [[property.name, value, (property.flags & ts.SymbolFlags.Optional) !== 0] as const];
  });
}

/** The names under which the snapshot lists the members of a type that has a name of its own. */
function namesOf(type: ts.Type): string[] {
  const own =
    type.symbol && type.symbol.flags & (ts.SymbolFlags.Interface | ts.SymbolFlags.Class)
      ? type.symbol.name
      : undefined;
  return [type.aliasSymbol?.name, own].filter((name) => name !== undefined);
}

/** The variables that the plugin's own modules change after they are written: an assignment into one, `delete`, or a call that adds to it. */
function changedIn(
  checker: ts.TypeChecker,
  sources: readonly ts.SourceFile[],
): ReadonlySet<ts.Symbol> {
  const changed = new Set<ts.Symbol>();
  const rootOf = (node: ts.Expression): ts.Identifier | undefined => {
    if (ts.isIdentifier(node)) {
      return node;
    }

    return ts.isPropertyAccessExpression(node) ||
      ts.isElementAccessExpression(node) ||
      ts.isNonNullExpression(node) ||
      ts.isParenthesizedExpression(node) ||
      ts.isAsExpression(node)
      ? rootOf(node.expression)
      : undefined;
  };

  const change = (target: ts.Expression | undefined) => {
    const name = target && rootOf(target);
    const symbol = name && checker.getSymbolAtLocation(name);
    if (symbol) {
      changed.add(original(checker, symbol));
    }
  };

  const visit = (node: ts.Node): void => {
    if (
      ts.isBinaryExpression(node) &&
      node.operatorToken.kind >= ts.SyntaxKind.FirstAssignment &&
      node.operatorToken.kind <= ts.SyntaxKind.LastAssignment &&
      !ts.isIdentifier(node.left)
    ) {
      change(node.left);
    } else if (ts.isDeleteExpression(node)) {
      change(node.expression);
    } else if (ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression)) {
      const on = node.expression.expression.getText();
      if (
        (on === 'Object' &&
          ['assign', 'defineProperty', 'defineProperties'].includes(node.expression.name.text)) ||
        (on === 'Reflect' &&
          ['set', 'defineProperty', 'deleteProperty'].includes(node.expression.name.text))
      ) {
        change(node.arguments[0]);
      } else if (
        ['push', 'unshift', 'splice', 'pop', 'shift'].includes(node.expression.name.text)
      ) {
        change(node.expression.expression);
      }
    }

    ts.forEachChild(node, visit);
  };

  for (const source of sources) {
    visit(source);
  }

  return changed;
}

class Reader {
  readonly keys = new Set<string>();
  readonly missed = new Map<string, Written['missed'][number]>();
  private visits = 0;
  /** The expressions being resolved, each with what its parameters were given, which ends a value that holds itself. */
  private readonly open = new Map<ts.Node, Set<Env>>();

  constructor(
    private readonly checker: ts.TypeChecker,
    private readonly build: Build,
    private readonly contractFolder: string,
    private readonly changed: ReadonlySet<ts.Symbol>,
  ) {}

  miss(node: ts.Node, at: string): void {
    const source = node.getSourceFile();
    const line = source.getLineAndCharacterOfPosition(node.getStart()).line + 1;
    this.missed.set(`${at}\n${source.fileName}\n${String(line)}`, {
      at,
      file: source.fileName,
      line,
    });
  }

  /** Records what is written of the values that stand where the contract declares a type. */
  walk(expressions: readonly Expression[], declared: ts.Type, where: Where): void {
    const branches = branchesOf(this.checker, declared);
    const wanted = this.hasMembers(declared, 0);
    for (const expression of expressions) {
      for (const value of this.resolve(expression, 0)) {
        if (where.depth > maxDepth || ++this.visits > maxVisits) {
          // What is written past the bounds is not read; it is told where it can be.
          if (value.kind === 'unknown' || value.kind === 'object') {
            this.miss(value.node, where.at);
          }

          return;
        }

        if (value.kind === 'object') {
          this.object(value, branches, declared, where);
        } else if (value.kind === 'list') {
          for (const branch of branches.filter((type) => isList(this.checker, type))) {
            const element = this.checker.getTypeArguments(branch)[0];
            if (element) {
              this.walk(value.items, element, {
                paths: where.paths,
                at: `${where.at}[]`,
                depth: where.depth + 1,
              });
            }
          }
        } else if (value.kind === 'function') {
          const signatures = branches.flatMap((branch) => branch.getCallSignatures());
          if (signatures.length === 0 && wanted) {
            this.miss(value.fn, where.at);
          }

          for (const signature of signatures) {
            const result = signature.getReturnType();
            // What a component draws, or a callback gives nothing of, has no member of the contract to report.
            if (this.hasMembers(result, 0)) {
              this.walk(this.returns(value.fn, value.env), result, {
                paths: where.paths.map((base) => `${base}.()`),
                at: where.at,
                depth: where.depth + 1,
              });
            }
          }
        } else if (value.kind === 'unknown' && wanted) {
          this.miss(value.node, where.at);
        }
      }
    }
  }

  private object(
    value: Extract<Value, { kind: 'object' }>,
    branches: readonly ts.Type[],
    declared: ts.Type,
    where: Where,
  ): void {
    const objects = branches.filter(
      (type) =>
        isObject(type) && !isList(this.checker, type) && type.getCallSignatures().length === 0,
    );
    const fitting =
      objects.length > 1
        ? objects.filter((branch) =>
            tagsOf(this.checker, branch).every(([field, tag, optional]) =>
              this.fits(value, field, tag, optional),
            ),
          )
        : objects;
    if (
      fitting.length === 0 &&
      objects.length > 0 &&
      (value.props.size > 0 || value.rest.length > 0)
    ) {
      this.miss(value.node, where.at);
    }

    for (const branch of fitting) {
      const tags =
        objects.length > 1
          ? tagsOf(this.checker, branch).map(([field, literal]) => `[${field}=${literal}]`)
          : [];
      const bases = [
        ...new Set([
          ...where.paths,
          ...namesOf(branch),
          ...namesOf(this.checker.getNonNullableType(declared)),
        ]),
      ];
      const index = this.checker.getIndexTypeOfType(branch, ts.IndexKind.String);
      const record: Where = {
        paths: where.paths,
        at: where.at === '' ? '*' : `${where.at}.*`,
        depth: where.depth + 1,
      };
      for (const [name, given] of value.props) {
        const wanted = this.checker.getPropertyOfType(branch, name);
        if (!wanted) {
          // A record of the contract: its keys are the author's own names, and its values are walked where it stands.
          if (index) {
            this.walk(given, index, record);
          }

          continue;
        }

        for (const base of bases) {
          for (const tag of ['', ...tags]) {
            this.keys.add(`member:${base}${tag}.${name}`);
          }
        }

        this.walk(given, this.checker.getTypeOfSymbol(wanted), {
          paths: bases.map((base) => `${base}.${name}`),
          at: where.at === '' ? name : `${where.at}.${name}`,
          depth: where.depth + 1,
        });
      }

      if (index) {
        this.walk(value.rest, index, record);
      } else {
        // What has no name here: an unknown spread, or a key that is made as the plugin runs.
        for (const expression of value.rest) {
          for (const held of this.resolve(expression, 0)) {
            if (held.kind === 'unknown' || held.kind === 'object') {
              this.miss(held.node, where.at);
            }
          }

          if ('node' in expression) {
            this.miss(expression.node, where.at);
          }
        }
      }
    }
  }

  /** Whether it is certain that an object is of the branch that has this literal. */
  private fits(
    value: Extract<Value, { kind: 'object' }>,
    field: string,
    tag: string,
    optional: boolean,
  ): boolean {
    const given = value.props.get(field);
    if (!given) {
      return optional && value.rest.length === 0;
    }

    const found = given.flatMap((expression) => this.resolve(expression, 0));
    return (
      found.length > 0 &&
      found.every((held) => held.kind === 'literal' && held.text !== undefined) &&
      found.some((held) => held.kind === 'literal' && held.text === tag)
    );
  }

  /** Whether a type, or what it holds or gives, has a member that the contract declares. */
  private hasMembers(declared: ts.Type, depth: number): boolean {
    return (
      depth < 4 &&
      branchesOf(this.checker, declared).some((type) => {
        if (isList(this.checker, type)) {
          const element = this.checker.getTypeArguments(type)[0];
          return element !== undefined && this.hasMembers(element, depth + 1);
        }

        if (!isObject(type)) {
          return false;
        }

        const index = this.checker.getIndexTypeOfType(type, ts.IndexKind.String);
        return (
          this.checker
            .getPropertiesOfType(type)
            .some((property) =>
              property.declarations?.some((held) =>
                held.getSourceFile().fileName.startsWith(this.contractFolder),
              ),
            ) ||
          (index !== undefined && this.hasMembers(index, depth + 1)) ||
          type
            .getCallSignatures()
            .some((signature) => this.hasMembers(signature.getReturnType(), depth + 1))
        );
      })
    );
  }

  private resolve(expression: Expression, steps: number): Value[] {
    if ('value' in expression) {
      return [expression.value];
    }

    const { node, env } = expression;
    const open = this.open.get(node) ?? new Set<Env>();
    if (steps > maxSteps || open.has(env)) {
      return [{ kind: 'unknown', node }];
    }

    this.open.set(node, open.add(env));
    try {
      return ts.isMethodDeclaration(node)
        ? [{ kind: 'function', fn: node, env }]
        : this.read(node, env, steps);
    } finally {
      open.delete(env);
    }
  }

  private read(node: ts.Expression, env: Env, steps: number): Value[] {
    const next = (inner: ts.Expression) => this.resolve({ node: inner, env }, steps + 1);
    if (
      ts.isParenthesizedExpression(node) ||
      ts.isAsExpression(node) ||
      ts.isSatisfiesExpression(node) ||
      ts.isNonNullExpression(node) ||
      ts.isTypeAssertionExpression(node) ||
      ts.isAwaitExpression(node)
    ) {
      return next(node.expression);
    }

    if (ts.isObjectLiteralExpression(node)) {
      return this.literalObject(node, env, steps);
    }

    if (ts.isArrayLiteralExpression(node)) {
      const items = node.elements.flatMap((element): Expression[] => {
        if (!ts.isSpreadElement(element)) {
          return ts.isOmittedExpression(element) ? [] : [{ node: element, env }];
        }

        return next(element.expression).flatMap((found) =>
          found.kind === 'list' ? found.items : [{ value: { kind: 'unknown', node: element } }],
        );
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

    if (
      ts.isNumericLiteral(node) ||
      node.kind === ts.SyntaxKind.NullKeyword ||
      ts.isTemplateExpression(node) ||
      ts.isPrefixUnaryExpression(node) ||
      ts.isJsxElement(node) ||
      ts.isJsxSelfClosingElement(node) ||
      ts.isJsxFragment(node)
    ) {
      return [{ kind: 'literal', text: undefined }];
    }

    if (ts.isConditionalExpression(node)) {
      const holds = this.constant(node.condition);
      return [
        ...(holds === false ? [] : next(node.whenTrue)),
        ...(holds === true ? [] : next(node.whenFalse)),
      ];
    }

    if (ts.isBinaryExpression(node)) {
      const operator = node.operatorToken.kind;
      const holds = this.constant(node.left);
      if (operator === ts.SyntaxKind.AmpersandAmpersandToken) {
        return holds === false ? [] : next(node.right);
      }

      if (
        operator === ts.SyntaxKind.BarBarToken ||
        operator === ts.SyntaxKind.QuestionQuestionToken
      ) {
        return [...next(node.left), ...(holds === true ? [] : next(node.right))];
      }

      return operator === ts.SyntaxKind.CommaToken
        ? next(node.right)
        : [{ kind: 'literal', text: undefined }];
    }

    if (ts.isIdentifier(node)) {
      // The name of a shorthand property is also the property: what it stands for is asked of the property.
      const symbol =
        node.parent && ts.isShorthandPropertyAssignment(node.parent) && node.parent.name === node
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
    for (const property of node.properties) {
      if (ts.isSpreadAssignment(property)) {
        const found = this.resolve({ node: property.expression, env }, steps + 1);
        // Each branch of what is spread may be what is there, so what two give of one name is both.
        const spread = new Map<string, Expression[]>();
        for (const value of found) {
          if (value.kind === 'object') {
            for (const [name, given] of value.props) {
              spread.set(name, [...(spread.get(name) ?? []), ...given]);
            }

            rest.push(...value.rest);
          } else if (value.kind === 'unknown') {
            // It may write over any name before it, so none of their values is certain any more.
            for (const [name, given] of props) {
              props.set(name, [...given, { value }]);
            }

            rest.push({ value });
          }
        }

        for (const [name, given] of spread) {
          props.set(name, found.length === 1 ? given : [...(props.get(name) ?? []), ...given]);
        }

        continue;
      }

      const name = this.nameOf(property.name, env, steps);
      let given: Expression[];
      if (ts.isPropertyAssignment(property)) {
        given = [{ node: property.initializer, env }];
      } else if (ts.isShorthandPropertyAssignment(property)) {
        given = [{ node: property.name, env }];
      } else if (ts.isMethodDeclaration(property)) {
        given = [{ node: property, env }];
      } else if (ts.isGetAccessorDeclaration(property)) {
        // A getter stands for what it returns.
        given = this.returns(property, env);
      } else {
        continue;
      }

      if (name === undefined) {
        rest.push(...given);
      } else {
        props.set(name, given);
      }
    }

    return [{ kind: 'object', node, props, rest }];
  }

  private nameOf(name: ts.PropertyName | undefined, env: Env, steps: number): string | undefined {
    if (!name) {
      return undefined;
    }

    if (!ts.isComputedPropertyName(name)) {
      return ts.isPrivateIdentifier(name) ? undefined : name.text;
    }

    const found = this.resolve({ node: name.expression, env }, steps + 1);
    return found.length === 1 && found[0]?.kind === 'literal' ? found[0].text : undefined;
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
      return held.flatMap((expression) => this.resolve(expression, steps + 1));
    }

    const declaration = symbol.valueDeclaration;
    if (
      !declaration ||
      !this.build.own(declaration.getSourceFile().fileName) ||
      declaration.getSourceFile().isDeclarationFile
    ) {
      return unknown;
    }

    if (ts.isFunctionDeclaration(declaration)) {
      return [{ kind: 'function', fn: declaration, env: empty }];
    }

    if (
      ts.isVariableDeclaration(declaration) &&
      declaration.initializer &&
      ts.getCombinedNodeFlags(declaration) & ts.NodeFlags.Const
    ) {
      const values = this.resolve({ node: declaration.initializer, env: empty }, steps + 1);
      // What is written there is written; what it was changed to since is not known.
      return this.changed.has(symbol) ? [...values, ...unknown] : values;
    }

    return unknown;
  }

  private member(
    node: ts.PropertyAccessExpression | ts.ElementAccessExpression,
    env: Env,
    steps: number,
  ): Value[] {
    const unknown: Value = { kind: 'unknown', node };
    let name: string | undefined;
    if (ts.isPropertyAccessExpression(node)) {
      name = node.name.text;
      // A name of a namespace of the plugin's own.
      const held = ts.isIdentifier(node.expression)
        ? this.checker.getSymbolAtLocation(node.expression)
        : undefined;
      if (
        held &&
        held.flags & ts.SymbolFlags.Alias &&
        original(this.checker, held).flags & ts.SymbolFlags.Module
      ) {
        return this.named(node, this.checker.getSymbolAtLocation(node.name), env, steps);
      }
    } else {
      name = ts.isNumericLiteral(node.argumentExpression)
        ? node.argumentExpression.text
        : this.nameOf(ts.factory.createComputedPropertyName(node.argumentExpression), env, steps);
    }

    if (name === undefined) {
      return [unknown];
    }

    return this.resolve({ node: node.expression, env }, steps + 1).flatMap((from): Value[] => {
      let given: readonly Expression[] | undefined;
      if (from.kind === 'object') {
        given = from.props.get(name);
      } else if (from.kind === 'list') {
        const item = from.items[Number(name)];
        given = item && [item];
      }

      return given ? given.flatMap((expression) => this.resolve(expression, steps + 1)) : [unknown];
    });
  }

  private call(node: ts.CallExpression, env: Env, steps: number): Value[] {
    const unknown: Value[] = [{ kind: 'unknown', node }];
    const argument = (at: number) => {
      const given = node.arguments[at];
      return given ? this.resolve({ node: given, env }, steps + 1) : [];
    };

    const callee = node.expression;
    if (ts.isIdentifier(callee) && callee.text === 'useMemo') {
      const made = argument(0).flatMap((found) =>
        found.kind === 'function'
          ? this.returns(found.fn, found.env).flatMap((expression) =>
              this.resolve(expression, steps + 1),
            )
          : unknown,
      );
      return made.length > 0 ? made : unknown;
    }

    if (ts.isPropertyAccessExpression(callee)) {
      const method = callee.name.text;
      const on = callee.expression.getText();
      if (on === 'Object') {
        return this.ofObject(method, node, argument, steps) ?? unknown;
      }

      if (method === 'map' || method === 'flatMap' || method === 'filter') {
        const lists = this.resolve({ node: callee.expression, env }, steps + 1);
        const items = lists.flatMap((list) => (list.kind === 'list' ? list.items : []));
        const known = lists.length > 0 && lists.every((list) => list.kind === 'list');
        if (method === 'filter') {
          return known ? [{ kind: 'list', items }] : unknown;
        }

        const made = argument(0).flatMap((found) =>
          found.kind === 'function'
            ? this.returns(found.fn, this.given(found, [known ? items : undefined]))
            : [],
        );
        if (made.length === 0) {
          return unknown;
        }

        return [
          {
            kind: 'list',
            items:
              method === 'map'
                ? made
                : made.flatMap((item) =>
                    this.resolve(item, steps + 1).flatMap((held): Expression[] =>
                      held.kind === 'list' ? [...held.items] : [{ value: held }],
                    ),
                  ),
          },
        ];
      }
    }

    const values = this.resolve({ node: callee, env }, steps + 1).flatMap((found): Value[] => {
      if (found.kind !== 'function') {
        return unknown;
      }

      const given = this.given(
        found,
        found.fn.parameters.map((parameter, at) => {
          const value = node.arguments[at] ?? parameter.initializer;
          return value && [{ node: value, env }];
        }),
      );
      return this.returns(found.fn, given).flatMap((expression) =>
        this.resolve(expression, steps + 1),
      );
    });
    return values.length > 0 ? values : unknown;
  }

  private ofObject(
    method: string,
    node: ts.CallExpression,
    argument: (at: number) => Value[],
    steps: number,
  ): Value[] | undefined {
    if (method === 'freeze') {
      return argument(0);
    }

    if (method === 'assign') {
      const all = node.arguments.map((_, at) => argument(at)).flat();
      const objects = all.filter((value) => value.kind === 'object');
      const unknown = all.filter((value) => value.kind !== 'object').map((value) => ({ value }));
      return [
        {
          kind: 'object',
          node,
          props: new Map(objects.flatMap((value) => [...value.props])),
          rest: [...objects.flatMap((value) => value.rest), ...unknown],
        },
      ];
    }

    if (method === 'entries') {
      const objects = argument(0);
      if (
        objects.length === 0 ||
        !objects.every((value) => value.kind === 'object' && value.rest.length === 0)
      ) {
        return undefined;
      }

      const items = objects.flatMap((value) =>
        value.kind === 'object'
          ? [...value.props].flatMap(([key, held]) =>
              held.map((expression): Expression => ({
                value: {
                  kind: 'list',
                  items: [{ value: { kind: 'literal', text: key } }, expression],
                },
              })),
            )
          : [],
      );
      return [{ kind: 'list', items }];
    }

    // Records that are generated: `Object.fromEntries(names.map(name => [name, value]))`.
    if (method === 'fromEntries') {
      const rest = argument(0).flatMap((list) =>
        list.kind === 'list'
          ? list.items.flatMap((item) =>
              this.resolve(item, steps + 1).flatMap((pair): Expression[] =>
                pair.kind === 'list' ? pair.items.slice(1, 2) : [{ value: pair }],
              ),
            )
          : [{ value: list }],
      );
      return rest.length > 0 ? [{ kind: 'object', node, props: new Map(), rest }] : undefined;
    }

    return undefined;
  }

  /** What the parameters of a function that is written are given; a parameter that is a pair of names takes a list apart. */
  private given(
    found: Extract<Value, { kind: 'function' }>,
    values: ReadonlyArray<readonly Expression[] | undefined>,
  ): Env {
    const env = new Map(found.env);
    const bind = (name: ts.BindingName, held: readonly Expression[]) => {
      if (ts.isIdentifier(name)) {
        const symbol = this.checker.getSymbolAtLocation(name);
        if (symbol) {
          env.set(symbol, held);
        }

        return;
      }

      if (ts.isArrayBindingPattern(name)) {
        const lists = held
          .flatMap((expression) => this.resolve(expression, 0))
          .filter((value) => value.kind === 'list');
        name.elements.forEach((element, at) => {
          if (ts.isBindingElement(element)) {
            bind(
              element.name,
              lists.flatMap((list) => list.items.slice(at, at + 1)),
            );
          }
        });
      }
    };

    found.fn.parameters.forEach((parameter, at) => {
      const held = values[at];
      if (held) {
        bind(parameter.name, held);
      }
    });
    return env;
  }

  /** What a function that is written returns: a branch that the build decides against, and what follows a certain return, are not written. */
  private returns(fn: ts.FunctionLikeDeclaration, env: Env): Expression[] {
    if (!fn.body) {
      return [];
    }

    if (!ts.isBlock(fn.body)) {
      return [{ node: fn.body, env }];
    }

    const found: Expression[] = [];
    /** Whether the statement certainly returns. */
    const visit = (node: ts.Node): boolean => {
      if (ts.isReturnStatement(node)) {
        if (node.expression) {
          found.push({ node: node.expression, env });
        }

        return true;
      }

      if (ts.isBlock(node)) {
        return node.statements.some((statement) => visit(statement));
      }

      if (ts.isIfStatement(node)) {
        const holds = this.constant(node.expression);
        const then = holds === false ? false : visit(node.thenStatement);
        const other = holds === true || !node.elseStatement ? false : visit(node.elseStatement);
        return holds === undefined ? then && other : holds ? then : other;
      }

      if (!ts.isFunctionLike(node)) {
        ts.forEachChild(node, (child) => {
          visit(child);
        });
      }

      return false;
    };

    visit(fn.body);
    return found;
  }
}
