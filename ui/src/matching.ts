import { location, recordedWhen, verdict, verdictLine } from "./format";
import type { Finding, HistoryRecord } from "./types";

// shownMatches bounds how many results of one kind are listed.
export const shownMatches = 20;

// recentReviews is how many reviews show before anything is typed.
export const recentReviews = 5;

// longDate is made once: making a date formatter costs far more than using
// one, and the first one made loads the locale data.
const longDate = new Intl.DateTimeFormat("en-US", { dateStyle: "long" });

function longDateOf(at: string): string {
  const when = new Date(at);
  return Number.isNaN(when.getTime()) ? "" : longDate.format(when);
}

export interface FoundFinding {
  record: HistoryRecord;
  finding: Finding;
}

// matches reports whether text has every word of the query.
export function matches(text: string, query: string): boolean {
  const all = text.toLowerCase();
  return query
    .toLowerCase()
    .split(/\s+/)
    .every((word) => all.includes(word));
}

// findReviews finds reviews by branch, commit, time and verdict.
export function findReviews(
  history: HistoryRecord[],
  query: string,
): HistoryRecord[] {
  return history.filter(({ recorded_at: at, review }) =>
    matches(
      [
        review.branch ?? "",
        review.base,
        review.head,
        recordedWhen(at),
        longDateOf(at),
        verdictLine(verdict(review)),
      ].join(" "),
      query,
    ),
  );
}

// findFindings finds the findings of the history by title and place.
export function findFindings(
  history: HistoryRecord[],
  query: string,
): FoundFinding[] {
  return history.flatMap((record) =>
    record.review.findings
      .filter((finding) =>
        matches(`${finding.title} ${location(finding)}`, query),
      )
      .map((finding) => ({ record, finding })),
  );
}
