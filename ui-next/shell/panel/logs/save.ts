// Where a file goes when the Logs tool exports one (LOGS-MS 4.5, D12). A file is written a part at a time, so that a log of 100,000 lines is never one string in one task (export.ts): the route says where the file goes (and asks the person,
// where the window has a dialog for it), the sink it answers takes each part, is told when the file is whole, and is told to let go when the write failed.
//
// The window the host runs in decides the route (plugins/host/PluginHost.tsx). The browser (server mode) saves a file as a download: the parts become one Blob (each part is encoded into it as it comes, so the strings are not kept), an object
// address is followed by an anchor that carries the file's name, and the address is let go a while later. The native window's web view handles no download by itself (Wails 3.1.0 sets no download delegate on macOS), so its route asks the host's
// save dialog (`window.SaveService.SaveFileDialog`) for a path and writes the file with the host's one write (`window.SaveService.WriteFileContent`), which takes the whole text of a file in one call and replaces the file: the parts are joined, and that is why the
// route refuses, before it shows the dialog, a file over a bound (`NATIVE_SAVE_MAX_CHARS`). A write that takes a file a part at a time (open, append, close) behind the save dialog is still missing from the host;
// until the host has it, this is the native route.

/** The file being written: each part in order, then the end, or the word that the write failed. */
export type FileSink = {
  /** Takes the next part of the file. */
  readonly write: (part: string) => void | Promise<void>;
  /** The file is whole: hand it over. Answers the name it was saved under (the person may have named it other than it was offered), or nothing when the person turned it down at this step and nothing was saved. */
  readonly finish: () => Promise<string | undefined>;
  /** The write failed, or was given up: let go of what was taken. */
  readonly abort: () => void;
};

/**
 * Makes the sink of a file with this name and this type. `size` says about how many characters the file will have: a route that must know before it begins (a dialog that comes first, a write that takes the file whole) asks it, and it reads
 * every row, so a route that has no use for it does not. The person closing the dialog is no failure: the route answers no sink, and nothing is said of it. A route that cannot save the file rejects, with the reason as one sentence for the note.
 */
export type SaveRoute = (
  name: string,
  type: string,
  size: () => number,
) => Promise<FileSink | undefined>;

/** How long the object address of a download lives after the click, in ms: a browser may start the download after the click that asked for it. */
const REVOKE_AFTER_MS = 30_000;

/** The browser's download. The browser says no name but the one the anchor carries, which is the name the file was saved under as far as the page knows. */
export const browserSave: SaveRoute = async (name, type) => {
  const parts: Blob[] = [];
  return {
    write: (part) => {
      parts.push(new Blob([part]));
    },
    finish: async () => {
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
      return Promise.resolve(name);
    },
    abort: () => {
      parts.length = 0;
    },
  };
};

/** What the native route asks the host's save dialog for: the words over it, the name it offers, and the kinds of file it lists. */
export type SaveDialog = {
  readonly title: string;
  readonly defaultFilename: string;
  readonly filters: ReadonlyArray<{ readonly displayName: string; readonly pattern: string }>;
};

/** The two calls the host has for a native save: its dialog and its write. */
export type NativeSaveHost = {
  /** Shows the save dialog. Answers the path the person chose, or the empty text when they closed it. */
  readonly dialog: (options: SaveDialog) => Promise<string>;
  /** Writes the whole text of a file to a path, replacing what is there. */
  readonly write: (path: string, text: string) => Promise<void>;
};

/**
 * The most characters of one file that the native route saves: 32 Mi (33,554,432). The host's write takes the text inside the JSON body of one call, which its server refuses above 64 MiB (`maxAssembledBytes` of Wails 3.1.0's
 * `transport_http.go`), and the text is escaped there (a line feed is two bytes, a letter of a script that is not Latin two or three); the call also holds the text five times over at its peak (the joined string, the JSON, its UTF-8 bytes, what
 * the server assembles, and the bytes it writes). 32 Mi characters is about 33 MB of the ASCII text of a log, half the server's limit, and the whole of the default buffer (100,000 lines) at 320 characters a line; a text of three-byte letters
 * would pass it and be refused by the server, which says so in the note. A file over it is refused before the dialog, with the numbers, where the person can still do something about it (a level filter, a source turned off).
 */
export const NATIVE_SAVE_MAX_CHARS = 32 * 1024 * 1024;

const SAVE_TITLE = 'Save the log';

/** The kind of file a name is, as the dialog lists it: one filter, for the extension the name ends in (none for a name that has none). */
function filtersOf(name: string): SaveDialog['filters'] {
  const dot = name.lastIndexOf('.');
  if (dot < 0 || dot === name.length - 1) {
    return [];
  }

  const extension = name.slice(dot + 1);
  return [
    { displayName: `${extension.toUpperCase()} files (*.${extension})`, pattern: `*.${extension}` },
  ];
}

/** The name a path ends in, whichever separator the host's platform uses. */
const baseName = (path: string): string =>
  path.slice(Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\')) + 1);

/** The native window's route: the host's save dialog, then the host's one write of the joined parts (see the header). `limit` is the most characters it takes. */
export function nativeSave(host: NativeSaveHost, limit = NATIVE_SAVE_MAX_CHARS): SaveRoute {
  return async (name, _type, size) => {
    const chars = size();
    if (chars > limit) {
      throw new Error(
        `it has about ${chars.toLocaleString('en-US')} characters, and this window can save at most ${limit.toLocaleString('en-US')} in one write`,
      );
    }

    const path = await host.dialog({
      title: SAVE_TITLE,
      defaultFilename: name,
      filters: filtersOf(name),
    });
    if (path === '') {
      return undefined;
    }

    const parts: string[] = [];
    return {
      write: (part) => {
        parts.push(part);
      },
      finish: async () => {
        const text = parts.join('');
        parts.length = 0;
        await host.write(path, text);
        return baseName(path);
      },
      abort: () => {
        parts.length = 0;
      },
    };
  };
}
