/** The classes of a failure that say that a server gave no answer: whatever else a connection failed on, its server answered or was never asked. */
const SILENT = /^(UNAVAILABLE|TIMEOUT|CONNECTION_ERROR)$/;

/** Whether the class of a failure says that nothing answered. */
export const noAnswer = (code: string | undefined): boolean => SILENT.test(code ?? '');

/** Whether a connection that failed with `code` is said not to answer: one that went silent since it worked, or a start that got no answer in time. A start that failed otherwise keeps its own words. */
export function isSilent(code: string | undefined, since: number | undefined): boolean {
  return noAnswer(code) && (since !== undefined || code === 'TIMEOUT');
}

/** How the system writes a time: the host says it as the language of the document (the kit's `timeText`). */
function clockLocale(): string {
  const said = typeof document === 'undefined' ? '' : document.documentElement.lang;
  const region = /-([A-Z]{2}|\d{3})(?:-|$)/.exec(globalThis.navigator?.language ?? '')?.[1];
  return said.includes('-') ? said : region === undefined ? 'en' : `en-${region}`;
}

const DAY = 86_400_000;
const midnight = (at: number): number => new Date(at).setHours(0, 0, 0, 0);

/** When something happened (milliseconds since the epoch), as the kit's `timeText` says a near time. This entry of the runtime loads without the kit, so it cannot ask it; its test holds the two together. */
export function sinceText(since: number): string {
  const now = Date.now();
  const days = Math.abs(Math.round((midnight(now) - midnight(since)) / DAY));
  const year = new Date(since).getFullYear() === new Date(now).getFullYear();
  return new Intl.DateTimeFormat(clockLocale(), {
    ...(days === 0
      ? {}
      : days < 7
        ? { weekday: 'short' }
        : { month: 'short', day: 'numeric', ...(year ? {} : { year: 'numeric' }) }),
    hour: 'numeric',
    minute: '2-digit',
  }).format(since);
}

/** The host's sentences for a class alone, which say nothing that the sentence of a silent server does not; and that sentence itself, as a plugin's check says it. A text of more than one sentence says more. */
const SAYS_NO_MORE = /^(?!.*\.\s).*(?:not answer|too long to answer)(?: in time| since [^.]*)?\.?$/;

/**
 * What a window says of a connection whose server does not answer: by its name, where what says it does not show the name itself, and since when the host found that out. `cause` is what the failure itself said, which
 * follows where it says more.
 */
export function silentSentence(
  name: string | undefined,
  since: number | undefined,
  cause?: string,
): string {
  const seen = cause === undefined || SAYS_NO_MORE.test(cause) ? '' : ` ${cause}`;
  const when = since! > 0 ? ` since ${sinceText(since!)}` : '';
  return `${name === undefined ? 'Does' : `${name} does`} not answer${when}.${seen}`;
}
