for (const type of ['dragenter', 'dragover', 'drop', 'contextmenu']) {
  window.addEventListener(type, (event) => event.preventDefault(), { capture: true });
}

const request = await fetch('/__omniview_consent/request');
if (!request.ok) throw new Error(`Consent request: ${request.status}`);
const { request: { id, argumentsJSON }, challenge } = await request.json();
if (id !== 'native-close') {
  if (id !== 'native-proof' || argumentsJSON !== '{"number":9007199254740993}') {
    throw new Error('Consent document did not get the exact prompt');
  }
  const foreign = await fetch('/__native-proof/wait');
  if (!foreign.ok) throw new Error(`Foreign window proof: ${foreign.status}`);
  await fetch('/__omniview_consent/answer', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ challenge, approved: true }),
  });
}
