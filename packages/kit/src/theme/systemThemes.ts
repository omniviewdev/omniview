/**
 * The themes that look like the system, and take the accent that the person chose for it. A family cannot extend one: what it would take over changes with the
 * system, and an SDK that is out does not know the names. A copy of one has its colors written out.
 */
const SYSTEM_THEMES: ReadonlySet<string> = new Set(['system-dark', 'system-light']);

export const isSystemTheme = (id: string): boolean => SYSTEM_THEMES.has(id);
