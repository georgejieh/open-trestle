import { location, recordedWhen, verdict, verdictLine } from "./format";
import type { Finding, HistoryRecord } from "./types";

// shownMatches bounds how many results of one kind are listed.
export const shownMatches = 20;

// recentReviews is how many reviews show before anything is typed.
export const recentReviews = 5;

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
        new Date(at).toLocaleDateString("en-US", { dateStyle: "long" }),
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
