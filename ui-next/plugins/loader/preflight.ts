// What a bundle needs, read from its text before any of it runs. A `System.register` module states its dependencies in its first line
// (`System.register(["react", "./chunk.js"], …)`), so the host can refuse a bundle built for another host on proof (strategy R11: the gate reads
// facts from the artifact and refuses on a mismatch it can prove, never on a version it does not know). A refused bundle runs nothing: the old
// bundles inject their stylesheet when their script is evaluated, ahead of linking, and an unlayered sheet in the new shell beats every layer the kit declares.

const REGISTRATION = /System\.register\(\s*(?:(['"])(?:(?!\1).)*\1\s*,\s*)?\[([^\]]*)\]/;
const QUOTED = /(['"])((?:(?!\1).)*)\1/g;

/** The dependency list of the first registration in `source`, or undefined when the text registers nothing. */
export function readDependencies(source: string): readonly string[] | undefined {
  const match = REGISTRATION.exec(source);
  if (match === null) {
    return undefined;
  }

  return [...(match[2] ?? '').matchAll(QUOTED)].map((quoted) => quoted[2] ?? '');
}
