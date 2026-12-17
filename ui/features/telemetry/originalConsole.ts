// Capture unpatched console.error at module load to avoid re-entering the
// patched console (which writes to the sink and would recurse).
export const originalConsoleError = console.error.bind(console);
