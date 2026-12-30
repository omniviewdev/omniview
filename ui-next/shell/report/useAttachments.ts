import { useCallback, useRef, useState } from 'react';
import type { ImageCodec, Picture } from './images/codec';
import { MAX_IMAGES } from './images/inspect';

function messageOf(error: unknown): string {
  return error instanceof Error && error.message !== ''
    ? error.message
    : 'This image could not be used.';
}

/** The screenshots of a report: up to three finished pictures, added one at a time from the picker or an explicit paste. Nothing is read until the person acts. */
export function useAttachments(codec: ImageCodec) {
  const [pictures, setPictures] = useState<readonly Picture[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const queue = useRef<Promise<void>>(Promise.resolve());
  const count = useRef(0);

  /** Adds files in order, each decoded only after the one before is done. Files past the limit of three are refused with a word. */
  const add = useCallback(
    (files: readonly Blob[]): void => {
      setError(undefined);
      queue.current = queue.current.then(async () => {
        setBusy(true);
        try {
          for (const file of files) {
            if (count.current >= MAX_IMAGES) {
              setError('A report holds up to 3 images. Remove one first.');
              break;
            }

            try {
              const picture = await codec.ingest(file);
              count.current += 1;
              setPictures((now) => [...now, picture]);
            } catch (cause: unknown) {
              setError(messageOf(cause));
            }
          }
        } finally {
          setBusy(false);
        }
      });
    },
    [codec],
  );

  /** Replaces the picture with a file's, or with an edited one. */
  const replace = useCallback((id: number, next: Picture): void => {
    setPictures((now) => now.map((picture) => (picture.id === id ? next : picture)));
  }, []);

  const replaceWithFile = useCallback(
    (id: number, file: Blob): void => {
      setError(undefined);
      queue.current = queue.current.then(async () => {
        setBusy(true);
        try {
          replace(id, await codec.ingest(file));
        } catch (cause: unknown) {
          setError(messageOf(cause));
        } finally {
          setBusy(false);
        }
      });
    },
    [codec, replace],
  );

  const remove = useCallback((id: number): void => {
    setError(undefined);
    setPictures((now) => {
      const next = now.filter((picture) => picture.id !== id);
      count.current = next.length;
      return next;
    });
  }, []);

  const shrink = useCallback(
    async (picture: Picture): Promise<void> => {
      setBusy(true);
      try {
        replace(picture.id, await codec.shrink(picture));
      } catch (cause: unknown) {
        setError(messageOf(cause));
      } finally {
        setBusy(false);
      }
    },
    [codec, replace],
  );

  return {
    pictures,
    busy,
    error,
    add,
    replace,
    replaceWithFile,
    remove,
    shrink,
    dismissError: () => {
      setError(undefined);
    },
  };
}
