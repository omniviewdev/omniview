import { Button, FileButton, Notice, Sheet, Text } from '@omniviewdev/kit';
import { useState, type ClipboardEvent } from 'react';
import type { ImageCodec, Picture } from '../images/codec';
import { MAX_IMAGES, SOFT_OUTPUT_BYTES } from '../images/inspect';
import { formatBytes } from '../model';
import type { useAttachments } from '../useAttachments';
import { ImageEditor } from './ImageEditor';
import styles from './Report.module.css';

export type AttachmentsProps = {
  readonly attachments: ReturnType<typeof useAttachments>;
  readonly codec: ImageCodec;
  readonly locked: boolean;
};

const ACCEPT = ['image/png', 'image/jpeg'] as const;

function imageFiles(items: DataTransferItemList | undefined): readonly File[] {
  const files: File[] = [];
  for (const item of items ?? []) {
    if (item.kind === 'file' && item.type.startsWith('image/')) {
      const file = item.getAsFile();
      if (file !== null) {
        files.push(file);
      }
    }
  }

  return files;
}

/**
 * The screenshots a person adds: a picker and an explicit paste, up to three, each as its finished pixels with size, Replace, Edit, Zoom and Remove. Nothing is captured or read from the clipboard until the person acts.
 */
export function Attachments({ attachments, codec, locked }: AttachmentsProps) {
  const { pictures, busy, error } = attachments;
  const [editing, setEditing] = useState<Picture>();
  const [zoom, setZoom] = useState<Picture>();
  const [actual, setActual] = useState(false);
  const full = pictures.length >= MAX_IMAGES;
  const why = locked
    ? 'The report is being sent.'
    : full
      ? 'A report holds up to 3 images.'
      : undefined;

  const paste = (event: ClipboardEvent<HTMLElement>): void => {
    const files = imageFiles(event.clipboardData.items);
    if (files.length > 0 && why === undefined) {
      event.preventDefault();
      attachments.add(files);
    }
  };

  const readClipboard = async (): Promise<void> => {
    try {
      const files: Blob[] = [];
      for (const entry of await navigator.clipboard.read()) {
        const type = entry.types.find((candidate) => candidate.startsWith('image/'));
        if (type !== undefined) {
          files.push(await entry.getType(type));
        }
      }

      if (files.length === 0) {
        attachments.add([]);
      } else {
        attachments.add(files);
      }
    } catch {
      // A refusal of the clipboard is told by the hint under the buttons: press the paste keys with the focus here.
    }
  };

  return (
    <section
      className={styles.section}
      aria-label="Screenshots"
      data-report-part="attachments"
      onPaste={paste}
    >
      <h2 className={styles.heading}>Screenshots</h2>
      <Text tone="muted">
        Up to 3 PNG or JPEG images. Pixels can hold secrets: cover them in the editor. Each image is
        saved again without its file name, location or camera data.
      </Text>
      {error === undefined ? null : (
        <Notice
          tone="error"
          live="alert"
          dismiss={{ label: 'Dismiss', onDismiss: attachments.dismissError }}
        >
          {error}
        </Notice>
      )}
      {pictures.length === 0 ? null : (
        <ul className={styles.pictures} aria-label="Images in this report">
          {pictures.map((picture, index) => {
            const heavy = picture.bytes > SOFT_OUTPUT_BYTES;
            return (
              <li key={picture.id} className={styles.picture} data-report-part="picture">
                <button
                  type="button"
                  tabIndex={0}
                  className={styles.thumb}
                  data-ov-area="group"
                  aria-label={`Zoom image ${index + 1}`}
                  onClick={() => {
                    setActual(false);
                    setZoom(picture);
                  }}
                >
                  <img
                    src={picture.dataUrl}
                    alt={`Image ${index + 1}, ${picture.width} by ${picture.height} pixels`}
                    className={styles.thumbImage}
                  />
                </button>
                <div className={styles.pictureBody}>
                  <Text>{`Image ${index + 1}: ${picture.width} × ${picture.height}, ${picture.mediaType === 'image/png' ? 'PNG' : 'JPEG'}, ${formatBytes(picture.bytes)}`}</Text>
                  {heavy ? (
                    <Notice tone="warning" live="status">
                      This image is over 2 MiB. Make it smaller or remove it before sending.
                    </Notice>
                  ) : null}
                  <div className={styles.actions}>
                    <Button
                      variant="secondary"
                      size="compact"
                      description={`Edit image ${index + 1}`}
                      disabledReason={locked ? why : undefined}
                      onClick={() => {
                        setEditing(picture);
                      }}
                    >
                      Edit
                    </Button>
                    {heavy ? (
                      <Button
                        variant="secondary"
                        size="compact"
                        description={`Make image ${index + 1} smaller`}
                        busy={busy}
                        disabledReason={locked ? why : undefined}
                        onClick={() => {
                          void attachments.shrink(picture);
                        }}
                      >
                        Make smaller
                      </Button>
                    ) : null}
                    <FileButton
                      accept={ACCEPT}
                      disabledReason={locked ? why : undefined}
                      onFiles={(files) => {
                        attachments.replaceWithFile(picture.id, files[0]);
                      }}
                    >
                      Replace…
                    </FileButton>
                    <Button
                      variant="ghost"
                      size="compact"
                      description={`Remove image ${index + 1}`}
                      disabledReason={locked ? why : undefined}
                      onClick={() => {
                        attachments.remove(picture.id);
                      }}
                    >
                      Remove
                    </Button>
                  </div>
                </div>
              </li>
            );
          })}
        </ul>
      )}
      <div className={styles.actions}>
        <FileButton
          accept={ACCEPT}
          multiple
          busy={busy}
          disabledReason={why}
          onFiles={attachments.add}
        >
          Add image…
        </FileButton>
        <Button
          variant="secondary"
          busy={busy}
          disabledReason={why}
          onClick={() => {
            void readClipboard();
          }}
        >
          Paste image
        </Button>
      </div>
      <Text variant="caption" tone="muted">
        Or press Cmd+V (Ctrl+V) with the focus in this section.
      </Text>

      {editing === undefined ? null : (
        <ImageEditor
          picture={editing}
          codec={codec}
          onClose={() => {
            setEditing(undefined);
          }}
          onDone={(next) => {
            attachments.replace(editing.id, next);
            setEditing(undefined);
          }}
        />
      )}
      {zoom === undefined ? null : (
        <Sheet
          title="Image"
          meta={`${zoom.width} × ${zoom.height}, ${formatBytes(zoom.bytes)}. This is exactly what is sent.`}
          size="wide"
          onClose={() => {
            setZoom(undefined);
          }}
          footer={
            <Button
              variant="secondary"
              onClick={() => {
                setActual((now) => !now);
              }}
            >
              {actual ? 'Fit to window' : 'Actual size'}
            </Button>
          }
        >
          <div className={styles.zoom} data-actual={actual ? 'true' : 'false'}>
            <img
              src={zoom.dataUrl}
              alt={`Image, ${zoom.width} by ${zoom.height} pixels`}
              className={styles.zoomImage}
            />
          </div>
        </Sheet>
      )}
    </section>
  );
}
