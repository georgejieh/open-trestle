/** Parses "DD/MM/YYYY" or "YYYY-MM-DD" into a UTC date. */
export function parseDate(text: string): Date {
  const iso = /^(\d{4})-(\d{2})-(\d{2})$/.exec(text);
  if (iso) {
    return new Date(Date.UTC(Number(iso[1]), Number(iso[2]) - 1, Number(iso[3])));
  }
  const slashed = /^(\d{2})\/(\d{2})\/(\d{4})$/.exec(text);
  if (slashed) {
    return new Date(Date.UTC(Number(slashed[3]), Number(slashed[2]) - 1, Number(slashed[1])));
  }
  throw new RangeError(`unrecognized date: ${text}`);
}
