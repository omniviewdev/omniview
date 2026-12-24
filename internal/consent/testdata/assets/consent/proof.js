for (const type of ['dragenter', 'dragover', 'drop', 'contextmenu']) {
  window.addEventListener(type, (event) => event.preventDefault(), { capture: true });
}

// What the real page tells the host about its window.
const tell = (path, height) => fetch(path, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(height === undefined ? {} : { height }),
});

const request = await fetch('/__omniview_consent/request');
if (!request.ok) throw new Error(`Consent request: ${request.status}`);
const { request: { id, argumentsJSON }, challenge } = await request.json();
// Once it has drawn its prompt the page asks for the window, and says how tall it needs to be.
await tell('/__omniview_consent/rendered', id === 'native-fit' ? 420 : undefined);
if (id === 'native-fit') {
  // The window must be shown at its content's height before any resize.
  await fetch('/__native-proof/shown');
  for (const height of [520, 100, 4000]) {
    await tell('/__omniview_consent/resize', height);
    await fetch('/__native-proof/settled');
  }
}
if (id !== 'native-close') {
  if (!['native-proof', 'native-warm', 'native-fit'].includes(id) || argumentsJSON !== '{"number":9007199254740993}') {
    throw new Error('Consent document did not get the exact prompt');
  }
  if (id === 'native-proof') {
    const foreign = await fetch('/__native-proof/wait');
    if (!foreign.ok) throw new Error(`Foreign window proof: ${foreign.status}`);
  }
  await fetch('/__omniview_consent/answer', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ challenge, approved: true }),
  });
}
