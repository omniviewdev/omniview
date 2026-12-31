import { readFile } from 'node:fs/promises';
import { inflateRawSync } from 'node:zlib';

// What only the code of the window's new frame holds (ui-next/shell/frame). An app holds its frontend uncompressed.
const MARKER = 'homePlace';
const MAC_APP = 'Omniview.app/Contents/MacOS/Omniview';
const MAC_ARCHITECTURES = new Map([
  [0x01000007, 'x86_64'],
  [0x0100000c, 'arm64'],
]);

/** The bytes of one file of a zip, by the zip's central directory. */
function fileInZip(zip, name) {
  const end = zip.lastIndexOf('PK\x05\x06', undefined, 'latin1');
  if (end < 0) throw new Error('the macOS update is not a zip');
  let at = zip.readUInt32LE(end + 16);
  for (let left = zip.readUInt16LE(end + 10); left > 0; left--) {
    const nameLength = zip.readUInt16LE(at + 28);
    if (zip.toString('utf8', at + 46, at + 46 + nameLength) === name) {
      const local = zip.readUInt32LE(at + 42);
      const start = local + 30 + zip.readUInt16LE(local + 26) + zip.readUInt16LE(local + 28);
      const data = zip.subarray(start, start + zip.readUInt32LE(at + 20));
      return zip.readUInt16LE(at + 10) === 0 ? data : inflateRawSync(data);
    }
    at += 46 + nameLength + zip.readUInt16LE(at + 30) + zip.readUInt16LE(at + 32);
  }
  throw new Error(`the macOS update has no ${name}`);
}

/** The app of each architecture in a universal macOS binary. */
function macApps(binary) {
  if (binary.readUInt32BE(0) !== 0xcafebabe) throw new Error('the macOS app is not universal');
  const apps = new Map();
  for (let i = 0; i < binary.readUInt32BE(4); i++) {
    const at = 8 + i * 20;
    const offset = binary.readUInt32BE(at + 8);
    apps.set(
      binary.readUInt32BE(at),
      binary.subarray(offset, offset + binary.readUInt32BE(at + 12)),
    );
  }
  return [...MAC_ARCHITECTURES].map(([type, name]) => {
    const app = apps.get(type);
    if (!app) throw new Error(`the macOS app has no ${name} part`);
    return [`macOS ${name}`, app];
  });
}

/** Refuses a release in which an app is missing or has the old frame. `pathOf` gives the path of an artifact by its suffix. */
export async function requireNewFrame(pathOf) {
  const [linux, windows, mac] = await Promise.all(
    ['linux_amd64', 'windows_amd64.exe', 'darwin_universal.zip'].map((suffix) =>
      readFile(pathOf(suffix)),
    ),
  );
  for (const [name, app] of [
    ['Linux', linux],
    ['Windows', windows],
    ...macApps(fileInZip(mac, MAC_APP)),
  ]) {
    if (!app.includes(MARKER))
      throw new Error(
        `the ${name} app has the old frame: is OMNIVIEW_NEW_FRAME still set in desktop-build.yml?`,
      );
  }
}
