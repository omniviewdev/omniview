// Starts the dev server of a project, has the preset build and compile once, closes the server and returns. A process that holds a handle (the page build's
// watcher, a timer, a socket) does not exit, so the test that runs this file proves that closing the server leaves nothing behind.
import { startDevServer } from './dev-server';

const [root] = process.argv.slice(2);
if (root === undefined) {
  throw new Error('usage: dev-server-exit <project root>');
}

const { server, url } = await startDevServer(root);
const answer = await fetch(`${url}/__omniview/extensions/v1`);
await answer.text();
await server.close();
console.log('closed');
