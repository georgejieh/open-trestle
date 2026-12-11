package localreview

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/internal/review"
)

// Why a linked issue was not read, as the walkthrough records it.
const (
	IssueNotFound        = "not_found"
	IssueForbidden       = "forbidden"
	IssueRateLimited     = "rate_limited"
	IssueTimeout         = "timeout"
	IssueUnreachable     = "unreachable"
	IssueHTTPError       = "http_error"
	IssueTooLarge        = "too_large"
	IssueBadResponse     = "bad_response"
	IssueRedirectRefused = "redirect_refused"
	IssuePullRequest     = "pull_request"
	IssueNoGitHubOrigin  = "no_github_origin"
	IssueLocalOnly       = "local_only"
	IssueOverLimit       = "over_limit"
)

var issueNotReadText = map[string]string{
	IssueNotFound:        "GitHub has no such issue, or it was deleted, or the token cannot see it (HTTP 404 or 410)",
	IssueForbidden:       "GitHub refused the request (HTTP 401 or 403); the token in GITHUB_TOKEN or GH_TOKEN may be missing or may not allow reading issues",
	IssueRateLimited:     "GitHub's rate limit was reached; a token in GITHUB_TOKEN or GH_TOKEN raises it",
	IssueTimeout:         "GitHub did not answer within 10 seconds",
	IssueUnreachable:     "GitHub could not be reached",
	IssueHTTPError:       "GitHub answered with an error",
	IssueTooLarge:        "GitHub's answer was over 1 MiB",
	IssueBadResponse:     "GitHub's answer was not a readable issue",
	IssueRedirectRefused: "GitHub redirected the request away from api.github.com, which Da Yu does not follow",
	IssuePullRequest:     "it is a pull request, and only issues are read",
	IssueNoGitHubOrigin:  "the origin remote of this checkout is not on github.com, so the number names no repository",
	IssueLocalOnly:       "this setup is local-only, so an issue named in a commit message is not read; pass --issue to read it",
}

// MaxLinkedIssueMentions bounds the linked issues a review lists, read or
// not; the ones past it are counted, never named. maxLinkedIssuesNotListed
// bounds that count.
const (
	MaxLinkedIssueMentions   = 16
	maxLinkedIssuesNotListed = 1 << 20
)

var linkedIssueReference = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100})?#[1-9][0-9]{0,8}$`)

// LinkedIssue is a GitHub issue that a commit message of the change names
// with a closing keyword, or that the person running the review named with
// --issue, as the review command handled it.
type LinkedIssue struct {
	// Reference names the issue as the walkthrough shows it: #12 in the
	// repository of the checkout's origin, else OWNER/NAME#12.
	Reference string
	// Issue is what was read and ReadAt when; Issue is the zero value when
	// NotRead says why the issue was not read.
	Issue   review.LinkedIssue
	ReadAt  time.Time
	NotRead string
	// Requested marks an issue that a local-only setup read only because
	// --issue named it.
	Requested bool
}

func (i LinkedIssue) read() bool { return i.Issue.Number != 0 }

func (i LinkedIssue) valid() bool {
	if !linkedIssueReference.MatchString(i.Reference) {
		return false
	}
	if i.read() {
		return i.NotRead == "" && !i.ReadAt.IsZero()
	}
	_, known := issueNotReadText[i.NotRead]
	return (known || i.NotRead == IssueOverLimit) && i.ReadAt.IsZero() && !i.Requested
}

// readLinkedIssues are the issues of linked that were read, in order.
func readLinkedIssues(linked []LinkedIssue) []review.LinkedIssue {
	var issues []review.LinkedIssue
	for _, issue := range linked {
		if issue.read() {
			issues = append(issues, issue.Issue)
		}
	}
	return issues
}

// validLinkedIssues checks the linked issues of session options: each
// well-formed, at most MaxLinkedIssueMentions, and the ones read within the
// bounds of a stated intent. notListed counts the ones past the bound.
func validLinkedIssues(linked []LinkedIssue, notListed int) bool {
	if len(linked) > MaxLinkedIssueMentions || notListed < 0 || notListed > maxLinkedIssuesNotListed || notListed > 0 && len(linked) != MaxLinkedIssueMentions {
		return false
	}
	for _, issue := range linked {
		if !issue.valid() {
			return false
		}
	}
	_, err := review.StatedIntent{}.WithLinkedIssues(readLinkedIssues(linked))
	return err == nil
}

// WalkthroughLinkedIssue is a linked issue as the walkthrough shows it: what
// was read and when, or why it was not read. The title is a third party's
// text, shown as a commit subject is.
type WalkthroughLinkedIssue struct {
	Reference string `json:"reference"`
	Title     string `json:"title,omitempty"`
	State     string `json:"state,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	// ReadAt is when the issue was read, in UTC.
	ReadAt  string `json:"read_at,omitempty"`
	NotRead string `json:"not_read,omitempty"`
	// Requested marks an issue that a local-only setup read only because
	// --issue named it.
	Requested bool `json:"requested_on_local_only,omitempty"`
}

func linkedIssuesWalkthrough(linked []LinkedIssue) []WalkthroughLinkedIssue {
	var values []WalkthroughLinkedIssue
	for _, issue := range linked {
		value := WalkthroughLinkedIssue{Reference: issue.Reference, NotRead: issue.NotRead}
		if issue.read() {
			value.Title, value.State, value.Truncated = displayText(issue.Issue.Title, review.MaxLinkedIssueTitleBytes), issue.Issue.State, issue.Issue.Truncated
			value.ReadAt, value.Requested = issue.ReadAt.UTC().Format(time.RFC3339), issue.Requested
		}
		values = append(values, value)
	}
	return values
}

func validLinkedIssuesWalkthrough(values []WalkthroughLinkedIssue, notListed int) bool {
	if len(values) > MaxLinkedIssueMentions || notListed < 0 || notListed > maxLinkedIssuesNotListed || notListed > 0 && len(values) != MaxLinkedIssueMentions {
		return false
	}
	for _, value := range values {
		if !linkedIssueReference.MatchString(value.Reference) {
			return false
		}
		if value.NotRead != "" {
			if _, known := issueNotReadText[value.NotRead]; !known && value.NotRead != IssueOverLimit || value.Title != "" || value.State != "" || value.Truncated || value.ReadAt != "" || value.Requested {
				return false
			}
			continue
		}
		if at, err := time.Parse(time.RFC3339, value.ReadAt); err != nil || at.Location() != time.UTC || value.State != "open" && value.State != "closed" ||
			!utf8.ValidString(value.Title) || utf8.RuneCountInString(value.Title) > review.MaxLinkedIssueTitleBytes+1 || displayText(value.Title, review.MaxLinkedIssueTitleBytes) != value.Title {
			return false
		}
	}
	return true
}

// linkedIssueTexts words the linked issues: a line for each one read, a line
// for each one not read with why, then one line naming those past the bound
// and counting those past the listed ones.
func linkedIssueTexts(values []WalkthroughLinkedIssue, notListed int, quote func(string) string) []string {
	var lines, over []string
	for _, value := range values {
		switch {
		case value.NotRead == IssueOverLimit:
			over = append(over, value.Reference)
		case value.NotRead != "":
			lines = append(lines, "linked issue "+value.Reference+" not read: "+issueNotReadText[value.NotRead])
		default:
			details := []string{}
			if value.State == "closed" {
				details = append(details, "closed")
			}
			day, _, _ := strings.Cut(value.ReadAt, "T")
			details = append(details, "read "+day)
			if value.Truncated {
				details = append(details, "cut to fit its bound")
			}
			if value.Requested {
				details = append(details, "this setup is local-only, and GitHub was asked only because --issue named it")
			}
			lines = append(lines, "linked issue "+value.Reference+": "+quote(value.Title)+" ("+strings.Join(details, "; ")+")")
		}
	}
	more := ""
	if notListed > 0 {
		more = fmt.Sprintf(" and %d more", notListed)
	}
	switch {
	case len(over) > 0:
		lines = append(lines, fmt.Sprintf("linked issues not read, past the %d a review asks GitHub for: %s%s", review.MaxLinkedIssues, strings.Join(over, ", "), more))
	case notListed > 0:
		lines = append(lines, fmt.Sprintf("%d more linked issues not read, past the %d a review lists", notListed, MaxLinkedIssueMentions))
	}
	return lines
}

// LinkedIssueLines words linked issues for a terminal, one sentence a line,
// as the text walkthrough does. notListed counts the issues past the listed
// ones.
func LinkedIssueLines(linked []LinkedIssue, notListed int) []string {
	lines := linkedIssueTexts(linkedIssuesWalkthrough(linked), notListed, strconv.Quote)
	for index, line := range lines {
		lines[index] = strings.ToUpper(line[:1]) + line[1:] + "."
	}
	return lines
}
