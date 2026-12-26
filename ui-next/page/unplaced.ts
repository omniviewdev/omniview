/** A page's item without its place in the page's list (`ownItems` keys it `page:<its place>:<id>`, so that it equals no key of the host's): the newer row's list may have it elsewhere, and a row button names it so. */
export const unplaced = (id: string) => id.replace(/^page:\d+:/, 'page:');
