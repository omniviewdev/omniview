import { serveLayouts, type FromWorker, type ToWorker } from './layoutJob';

// The worker's global, typed by what this file uses: the `webworker` lib would retype the page's globals for the whole program.
const scope = self as unknown as {
  onmessage: ((event: MessageEvent<ToWorker>) => void) | null;
  postMessage(message: FromWorker, transfer: Transferable[]): void;
};
const serve = serveLayouts((answer, transfer) => {
  scope.postMessage(answer, transfer);
});
scope.onmessage = (event) => {
  serve(event.data);
};
