/**
 * Parses "DD/MM/YYYY" or "YYYY-MM-DD" into a UTC date.
 *
 * @deprecated Slash dates are ambiguous. Use {@link parseIsoDate}; parseDate
 * will be removed in 3.0.
 */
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

/** Parses "YYYY-MM-DD" into a UTC date and rejects days the month lacks. */
export function parseIsoDate(text: string): Date {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(text);
  if (!match) {
    throw new RangeError(`not an ISO date: ${text}`);
  }
  const [year, month, day] = [Number(match[1]), Number(match[2]), Number(match[3])];
  const date = new Date(Date.UTC(year, month - 1, day));
  if (date.getUTCFullYear() !== year || date.getUTCMonth() !== month - 1 || date.getUTCDate() !== day) {
    throw new RangeError(`not a calendar date: ${text}`);
  }
  return date;
}
