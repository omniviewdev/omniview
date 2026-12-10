export type EditorTarget = {
  readonly provider: string;
  readonly connection: string;
  readonly type: string;
  readonly apiVersion?: string | undefined;
  readonly name: string;
  readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>;
};

export type ManifestReviewRule = 'inherit' | 'require' | 'direct';

export type ReviewPolicy = {
  readonly requireReview: boolean;
  readonly policyAvailable: boolean;
  readonly directByDefault: boolean;
  readonly rule: ManifestReviewRule;
  readonly policyStamp: string;
};

export type EditorSession = ReviewPolicy & {
  readonly snapshotId: string;
  readonly schemaKey: string;
  readonly event: 'session';
  readonly text: string;
  readonly target: EditorTarget;
  readonly editable: boolean;
  readonly theme?: string | undefined;
};

export type FieldChange = { readonly path: string; readonly before: string; readonly after: string };

export type ReviewPreview = {
  readonly event: 'preview';
  readonly lease: string;
  readonly requestId: number;
  readonly previewId: string;
  readonly beforeText: string;
  readonly effectiveText: string;
  readonly changes: readonly FieldChange[] | null;
  readonly differences: readonly FieldChange[] | null;
  readonly retained: readonly string[] | null;
};

export type EditorEvent = EditorSession | ReviewPreview |
  ({ readonly event: 'policy'; readonly lease: string; readonly requestId?: number | undefined } & ReviewPolicy) |
  { readonly event: 'result'; readonly lease: string; readonly requestId: number; readonly code: string } |
  { readonly event: 'visibility'; readonly lease: string; readonly selected: boolean } |
  { readonly event: 'schema'; readonly snapshotId: string; readonly schemaKey: string; readonly schema?: Readonly<Record<string, unknown>> | undefined } |
  { readonly event: 'focus'; readonly lease: string } | { readonly event: 'clear' };

export type ShellCommand = 'palette' | 'nextTab' | 'previousTab';
export type ApplyIntent = { readonly action: 'review' | 'direct'; readonly policyStamp: string };
export type PolicyIntent =
  { readonly op: 'setRule'; readonly rule: ManifestReviewRule; readonly policyStamp: string } |
  { readonly op: 'setDefault'; readonly direct: boolean; readonly policyStamp: string };
export type EditorMutation = ({ readonly op: 'apply'; readonly draft: string } & ApplyIntent) |
  { readonly op: 'confirm'; readonly previewId: string; readonly draft: string } | PolicyIntent;
export type EditorAction = (EditorMutation & { readonly requestId: number }) |
  { readonly op: 'cancelReview'; readonly previewId: string } |
  { readonly op: 'selectResource' } |
  { readonly op: 'draftState'; readonly dirty: boolean; readonly snapshotId: string } |
  { readonly op: 'command'; readonly command: ShellCommand };

type Packet = { readonly op: 'ready' } | (EditorAction & { readonly lease: string });
type PrivateWindow = Window & {
  readonly webkit?: { readonly messageHandlers?: { readonly ovInlineEditor?: { postMessage(message: string): void } } };
};

// Native rejects larger UTF-8 messages before parsing the envelope.
const MAX_PACKET_BYTES = 2 * 1024 * 1024;

export type EditorBridge = {
  readonly send: (message: Packet) => boolean;
  readonly listen: (handler: (event: EditorEvent) => void) => () => void;
};

/** Only the private native WebView installs this handler and emits these events. */
export function editorBridge(window: PrivateWindow): EditorBridge | undefined {
  const handler = window.webkit?.messageHandlers?.ovInlineEditor;
  if (handler === undefined) {
    return undefined;
  }

  return {
    send(message) {
      const packet = JSON.stringify(message);
      // UTF-8 takes at most three bytes per UTF-16 code unit.
      if (packet.length > MAX_PACKET_BYTES ||
          (packet.length > MAX_PACKET_BYTES / 3 && new TextEncoder().encode(packet).byteLength > MAX_PACKET_BYTES)) {
        return false;
      }

      handler.postMessage(packet);
      return true;
    },
    listen(handler) {
      const listen = (event: Event) => {
        handler((event as CustomEvent<EditorEvent>).detail); 
      };

      window.addEventListener('ov-inline-editor', listen);
      return () => {
        window.removeEventListener('ov-inline-editor', listen); 
      };
    },
  };
}
