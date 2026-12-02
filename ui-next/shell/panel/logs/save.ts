// Where a file goes when the Logs tool exports one (LOGS-MS 4.5, D12). A file is written a part at a time, so that a log of 100,000 lines is never one string in one task (export.ts): the sink takes each part, is told when the file is
// whole, and is told to let go when the write failed. The route is what makes a sink for a file of a name and a type.
//
// The window the host runs in decides the route. The browser (server mode) saves a file as a download: the parts become one Blob (each part is encoded into it as it comes, so the strings are not kept), an object address is followed by an
// anchor that carries the file's name, and the address is let go a while later. The native window has no route of its own yet: the host binds a save dialog (`AppService.SaveFileDialog`) and a write (`WriteFileContent`) that takes the whole
// text of a file in one call and replaces the file, so neither can take a file a part at a time, and the web view of the native window handles no download by itself (Wails 3.1.0 sets no download delegate on macOS). A streaming write in the host
// belongs to the backend catalog of docs/ui-next/status/LOGS-MS.md; until it is there this route is the only one.

/** The file being written: each part in order, then the end, or the word that the write failed. */
export type FileSink = {
  /** Takes the next part of the file. */
  readonly write: (part: string) => void | Promise<void>;
  /** The file is whole: hand it over. */
  readonly finish: () => void | Promise<void>;
  /** The write failed: let go of what was taken. */
  readonly abort: () => void;
};

/** Makes the sink of a file with this name and this type. */
export type SaveRoute = (name: string, type: string) => FileSink;

/** How long the object address of a download lives after the click, in ms: a browser may start the download after the click that asked for it. */
const REVOKE_AFTER_MS = 30_000;

/** The browser's download. */
export const browserSave: SaveRoute = (name, type) => {
  const parts: Blob[] = [];
  return {
    write: (part) => {
      parts.push(new Blob([part]));
    },
    finish: () => {
      if (typeof URL.createObjectURL !== 'function') {
        throw new Error('this browser cannot save a file');
      }

      const address = URL.createObjectURL(new Blob(parts, { type }));
      parts.length = 0;
      const link = document.createElement('a');
      link.href = address;
      link.download = name;
      link.hidden = true;
      document.body.append(link);
      link.click();
      link.remove();
      setTimeout(() => {
        URL.revokeObjectURL(address);
      }, REVOKE_AFTER_MS);
    },
    abort: () => {
      parts.length = 0;
    },
  };
};
