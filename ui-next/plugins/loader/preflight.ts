// What a bundle needs, read from its text before any of it runs. A `System.register` module states its dependencies in its first line
// (`System.register(["react", "./chunk.js"], …)`), so the host can refuse a bundle built for another host on proof (strategy R11: the gate reads
// facts from the artifact and refuses on a mismatch it can prove, never on a version it does not know). A refused bundle runs nothing: the old
// bundles inject their stylesheet when their script is evaluated, ahead of linking, and an unlayered sheet in the new shell beats every layer the kit declares.

const REGISTRATION = /System\.register\(\s*(?:(['"])(?:(?!\1).)*\1\s*,\s*)?\[([^\]]*)\]/;
const QUOTED = /(['"])((?:(?!\1).)*)\1/g;

/**
 * Names that a bundle of this version can no longer take from a shared module, with what a plugin reads instead. The host serves no such name: SystemJS gives a missing name to the importing module as `undefined`, so a
 * page that read one would load and then fail with "is not a function" at its first render. A bundle that reads one is refused before it runs, and the page says why.
 */
const REMOVED_NAMES: Readonly<Record<string, ReadonlyArray<{ readonly name: string; readonly instead: string }>>> = {
  '@omniviewdev/runtime/ui/v2': [{ name: 'useResources', instead: 'Read the data through `useBinding` with a `resources` or `object` binding.' }],
};

/**
 * The removed names that `source` reads from a shared module it depends on, as `name from module`, each with what replaced it. A bundle reads a name through the setter of its dependency (`m.useResources`) or through
 * a star import (`rt.useResources`), and a property access is what survives minification, so that is what is looked for; a bundle that only has a variable of its own with that name is not refused.
 */
export function removedNamesRead(source: string, dependencies: readonly string[]): ReadonlyArray<{ readonly read: string; readonly instead: string }> {
  return dependencies.flatMap(module => (REMOVED_NAMES[module] ?? [])
    .filter(({ name }) => new RegExp(String.raw`\.${name}\b`).test(source))
    .map(({ name, instead }) => ({ read: `${name} from ${module}`, instead })));
}

/** The dependency list of the first registration in `source`, or undefined when the text registers nothing. */
export function readDependencies(source: string): readonly string[] | undefined {
  const match = REGISTRATION.exec(source);
  if (match === null) {
    return undefined;
  }

  return [...(match[2] ?? '').matchAll(QUOTED)].map((quoted) => quoted[2] ?? '');
}
