/** The words of a relation that the caller has none for: its token with spaces for underscores. A plugin's own relation is `<plugin>.<name>`, of which the name is said: the plugin is what declared it, and no part of how two resources are related. */
export function relationWords(type: string): string {
  const name = type.slice(type.indexOf('.') + 1);
  return (name === '' ? type : name).replaceAll('_', ' ');
}
