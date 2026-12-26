/** The address as a browser reads it (its host in ASCII, so that a look-alike shows as `xn--…`), or '' for one that is not `http` or `https` or that has a user name or a password in it. */
export function externalURL(value: string): string {
  if (!/^https?:\/\//i.test(value)) {
    return '';
  }

  try {
    const url = new URL(value);
    return url.username || url.password ? '' : url.href;
  } catch {
    return '';
  }
}
