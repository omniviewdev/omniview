/**
 * What stands for a connection wherever it is named: the key the window's visual store holds its look under (its letters, glyph or picture, and its colour, all said by the host) and the name a person knows it by. The runtime's
 * `connectionIdentity` makes it, and nothing else does. A part that takes one draws it as an `Avatar`.
 */
export type IdentityRef = { readonly visual: string; readonly name: string };
