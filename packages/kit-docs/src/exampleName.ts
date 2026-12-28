/** An example's name as a person reads it: `TwoLines` is "Two Lines". */
export const displayName = (name: string) =>
  name
    .replace(/([A-Z])([A-Z][a-z])/g, '$1 $2')
    .replace(/([a-z\d])([A-Z])/g, '$1 $2')
    .replace(/([a-zA-Z])(\d)/g, '$1 $2');

/** The slug of an example: the end of its Storybook story id and its anchor on the component page (`#example-two-lines`). */
export const exampleSlug = (name: string) => displayName(name).toLowerCase().replaceAll(' ', '-');
