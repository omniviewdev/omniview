export type EditorTarget = {
  readonly provider: string;
  readonly connection: string;
  readonly type: string;
  readonly name: string;
  readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }> | null;
};

export type ReviewPolicy = {
  readonly requireReview: boolean;
  readonly policyAvailable: boolean;
  readonly directByDefault: boolean;
};

export type EditorSession = ReviewPolicy & {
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
  readonly previewId: string;
  readonly changes: readonly FieldChange[] | null;
  readonly differences: readonly FieldChange[] | null;
  readonly retained: readonly string[] | null;
};

export type EditorEvent = EditorSession | ReviewPreview |
  ({ readonly event: 'policy'; readonly lease: string } & ReviewPolicy) |
  { readonly event: 'result'; readonly lease: string; readonly code: string } |
  { readonly event: 'visibility'; readonly lease: string } |
  { readonly event: 'schema'; readonly schema?: Readonly<Record<string, unknown>> | undefined } |
  { readonly event: 'focus' } | { readonly event: 'clear' };

export type ShellCommand = 'palette' | 'nextTab' | 'previousTab';
export type EditorAction = { readonly op: 'apply'; readonly draft: string } |
  { readonly op: 'confirm'; readonly previewId: string; readonly draft: string } |
  { readonly op: 'cancelReview'; readonly previewId: string } |
  { readonly op: 'setRequireReview' | 'enrollDirect'; readonly required: boolean } |
  { readonly op: 'draftState'; readonly dirty: boolean } |
  { readonly op: 'command'; readonly command: ShellCommand };

type Packet = { readonly op: 'ready' } | (EditorAction & { readonly lease: string });
type PrivateWindow = Window & {
  readonly webkit?: { readonly messageHandlers?: { readonly ovInlineEditor?: { postMessage(message: string): void } } };
};

export type EditorBridge = {
  readonly send: (message: Packet) => void;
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
      handler.postMessage(JSON.stringify(message)); 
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
