/**
 * Several of one type where no plural of it is declared, said as the host says it (`counted`, backend; both are held to `testdata/counted.json`): a name that ends
 * in a letter whose plural is a plain "s" gets one, and every other is counted as it is.
 */
export const counted = (count: number, singular: string): string =>
  /[a-gi-rt-w]$/i.test(singular)
    ? `${String(count)} ${singular}s`
    : `${String(count)} × ${singular}`;
