import { mkdir, readFile, writeFile } from 'node:fs/promises';
import path from 'node:path';

/**
 * Writes `content` to `file`, unless the file already holds exactly that. A managed workspace watches the package's sources and builds again for each file that is
 * written, so a generator that rewrote what it had already written would start the very build that runs it, for ever.
 */
export async function writeIfChanged(file: string, content: string): Promise<void> {
  if ((await readFile(file, 'utf8').catch(() => undefined)) === content) {
    return;
  }

  await mkdir(path.dirname(file), { recursive: true });
  await writeFile(file, content);
}
