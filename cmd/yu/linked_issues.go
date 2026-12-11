package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/georgejieh/da-yu/internal/buildinfo"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/localreview"
)

// A review reads the GitHub issues that the change names with a closing
// keyword, and those named with --issue, as stated intent. Each is one GET
// of https://api.github.com/repos/OWNER/NAME/issues/NUMBER, with the token
// of GITHUB_TOKEN or GH_TOKEN when one is set. The token goes to
// api.github.com only: a redirect to any other host is refused, and the token
// is never printed, kept or put in an error.

// issuesTransport replaces the default HTTPS transport; tests set it.
var issuesTransport http.RoundTripper

const (
	issuesAPIHost         = "api.github.com"
	maxIssueResponseBytes = 1 << 20
	issueReadTimeout      = 10 * time.Second
	// maxIssueLogBytes bounds the commit messages read for closing keywords.
	maxIssueLogBytes = 1 << 20
)

const (
	issueOwnerPattern = `[A-Za-z0-9][A-Za-z0-9-]{0,38}`
	issueNamePattern  = `[A-Za-z0-9._-]{1,100}`
)

var (
	issueURLArgument = regexp.MustCompile(`^(?i:https://github\.com)/(` + issueOwnerPattern + `)/(` + issueNamePattern + `)/issues/([0-9]{1,9})/?$`)
	issueRefArgument = regexp.MustCompile(`^(?:(` + issueOwnerPattern + `)/(` + issueNamePattern + `)#)?([0-9]{1,9})$`)
	// closingKeyword finds GitHub's closing keywords before an issue
	// reference: #12, OWNER/NAME#12 or an issue URL. Word boundaries are
	// checked around each match.
	closingKeyword = regexp.MustCompile(`(?i)(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?):?[ \t]+(?:https://github\.com/(` + issueOwnerPattern + `)/(` + issueNamePattern + `)/issues/([0-9]{1,9})|(?:(` + issueOwnerPattern + `)/(` + issueNamePattern + `))?#([0-9]{1,9}))`)
)

// issueMention is an issue named with --issue (requested) or with a closing
// keyword in a commit message. repository is OWNER/NAME, or empty for a bare
// number, which names an issue of the checkout's origin.
type issueMention struct {
	repository string
	number     int
	requested  bool
}

// mentionOf builds a mention from the owner, name and number a pattern
// matched; owner and name are empty for a bare number.
func mentionOf(owner, name, number string) (issueMention, bool) {
	value, err := strconv.Atoi(number)
	if err != nil || value < 1 {
		return issueMention{}, false
	}
	mention := issueMention{number: value}
	if owner != "" {
		mention.repository = owner + "/" + name
		if !review.ValidLinkedIssueRepository(mention.repository) {
			return issueMention{}, false
		}
	}
	return mention, true
}

// parseIssueArgument reads a --issue value: a number, OWNER/NAME#NUMBER or
// https://github.com/OWNER/NAME/issues/NUMBER.
func parseIssueArgument(value string) (issueMention, bool) {
	value = strings.TrimSpace(value)
	if match := issueURLArgument.FindStringSubmatch(value); match != nil {
		mention, ok := mentionOf(match[1], match[2], match[3])
		mention.requested = true
		return mention, ok
	}
	if match := issueRefArgument.FindStringSubmatch(value); match != nil {
		mention, ok := mentionOf(match[1], match[2], match[3])
		mention.requested = true
		return mention, ok
	}
	return issueMention{}, false
}

func isWordByte(value byte) bool {
	return value == '_' || value >= '0' && value <= '9' || value >= 'A' && value <= 'Z' || value >= 'a' && value <= 'z'
}

// closingIssueMentions lists the issues message names with a closing keyword,
// in order. "see #12" names none.
func closingIssueMentions(message string) []issueMention {
	var mentions []issueMention
	for _, match := range closingKeyword.FindAllStringSubmatchIndex(message, -1) {
		start, end := match[0], match[1]
		if start > 0 && isWordByte(message[start-1]) || end < len(message) && isWordByte(message[end]) {
			continue
		}
		group := func(index int) string {
			if match[2*index] < 0 {
				return ""
			}
			return message[match[2*index]:match[2*index+1]]
		}
		mention, ok := mentionOf(group(1), group(2), group(3))
		if group(3) == "" {
			mention, ok = mentionOf(group(4), group(5), group(6))
		}
		if ok {
			mentions = append(mentions, mention)
		}
	}
	return mentions
}

// commitIssueMentions lists the issues the commit messages of base..head
// name with a closing keyword, oldest commit first.
func commitIssueMentions(ctx context.Context, checkout, base, head string) []issueMention {
	messages, _, err := initGitLimit(ctx, checkout, maxIssueLogBytes, "log", "--reverse", "--max-count=1024", "--format=%B%x00", base+".."+head, "--")
	if err != nil {
		return nil
	}
	return closingIssueMentions(messages)
}

// githubRepository is the OWNER/NAME of a remote URL on github.com, in its
// https, ssh or scp-like form.
func githubRepository(remote string) (string, bool) {
	var path string
	if strings.HasPrefix(remote, "https://") || strings.HasPrefix(remote, "ssh://") {
		parsed, err := url.Parse(remote)
		if err != nil || !strings.EqualFold(parsed.Hostname(), "github.com") || parsed.Scheme == "https" && parsed.Port() != "" {
			return "", false
		}
		path = parsed.Path
	} else {
		host, rest, ok := strings.Cut(remote, ":")
		if !ok || strings.Contains(host, "/") {
			return "", false
		}
		if at := strings.LastIndexByte(host, '@'); at >= 0 {
			host = host[at+1:]
		}
		if !strings.EqualFold(host, "github.com") {
			return "", false
		}
		path = rest
	}
	repository := strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if !review.ValidLinkedIssueRepository(repository) {
		return "", false
	}
	return repository, true
}

// checkoutGitHubRepository is the repository of the checkout's origin remote
// when it is on github.com.
func checkoutGitHubRepository(ctx context.Context, checkout string) (string, bool) {
	remote, _, err := initGit(ctx, checkout, "config", "--get", "remote.origin.url")
	if err != nil {
		return "", false
	}
	return githubRepository(strings.TrimSpace(remote))
}

// githubToken is the token of GITHUB_TOKEN, else GH_TOKEN, or empty when
// neither holds one a request header can carry.
func githubToken() string {
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		token := strings.TrimSpace(os.Getenv(name))
		if token == "" {
			continue
		}
		for index := 0; index < len(token); index++ {
			if token[index] <= ' ' || token[index] >= 0x7f {
				return ""
			}
		}
		return token
	}
	return ""
}

func issuesUserAgent() string {
	if version := buildinfo.Version(); version != "" {
		return "da-yu/" + version
	}
	return "da-yu"
}

func issuesHTTPTransport() http.RoundTripper {
	if issuesTransport != nil {
		return issuesTransport
	}
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true,
		TLSHandshakeTimeout: issueReadTimeout, MaxResponseHeaderBytes: 64 << 10, DisableKeepAlives: true,
	}
}

var errIssueRedirect = errors.New("redirect away from api.github.com")

// readLinkedIssue reads one issue within issueReadTimeout. It returns the
// issue, or why it was not read: a localreview.Issue... reason.
func readLinkedIssue(ctx context.Context, repository string, number int) (review.LinkedIssue, string) {
	ctx, cancel := context.WithTimeout(ctx, issueReadTimeout)
	defer cancel()
	owner, name, _ := strings.Cut(repository, "/")
	address := "https://" + issuesAPIHost + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/issues/" + strconv.Itoa(number)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return review.LinkedIssue{}, localreview.IssueUnreachable
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", issuesUserAgent())
	if token := githubToken(); token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Transport: issuesHTTPTransport(), CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= 3 || next.URL.Scheme != "https" || next.URL.Host != issuesAPIHost || next.URL.User != nil {
			return errIssueRedirect
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		switch {
		case errors.Is(err, errIssueRedirect):
			return review.LinkedIssue{}, localreview.IssueRedirectRefused
		case ctx.Err() != nil:
			return review.LinkedIssue{}, localreview.IssueTimeout
		}
		return review.LinkedIssue{}, localreview.IssueUnreachable
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusOK:
	case response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone:
		return review.LinkedIssue{}, localreview.IssueNotFound
	case response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusForbidden && (response.Header.Get("X-RateLimit-Remaining") == "0" || response.Header.Get("Retry-After") != ""):
		return review.LinkedIssue{}, localreview.IssueRateLimited
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return review.LinkedIssue{}, localreview.IssueForbidden
	default:
		return review.LinkedIssue{}, localreview.IssueHTTPError
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxIssueResponseBytes+1))
	switch {
	case err != nil && ctx.Err() != nil:
		return review.LinkedIssue{}, localreview.IssueTimeout
	case err != nil:
		return review.LinkedIssue{}, localreview.IssueUnreachable
	case len(body) > maxIssueResponseBytes:
		return review.LinkedIssue{}, localreview.IssueTooLarge
	}
	var value struct {
		Number      int             `json:"number"`
		Title       string          `json:"title"`
		Body        *string         `json:"body"`
		State       string          `json:"state"`
		PullRequest json.RawMessage `json:"pull_request"`
	}
	if json.Unmarshal(body, &value) != nil || value.Number != number {
		return review.LinkedIssue{}, localreview.IssueBadResponse
	}
	if len(value.PullRequest) > 0 && string(value.PullRequest) != "null" {
		return review.LinkedIssue{}, localreview.IssuePullRequest
	}
	text := ""
	if value.Body != nil {
		text = *value.Body
	}
	issue, err := review.NewLinkedIssue(repository, number, value.Title, text, value.State)
	if err != nil {
		return review.LinkedIssue{}, localreview.IssueBadResponse
	}
	return issue, ""
}

// readReviewLinkedIssues reads the issues of a review of base..head: those
// requested with --issue first, then, with detect, those the commit messages
// name, in order of first mention, each once. It asks GitHub for at most
// review.MaxLinkedIssues; the rest are listed as not read, and those past
// localreview.MaxLinkedIssueMentions are counted in notListed. On a
// local-only setup it asks only for the requested ones. A bare number names an
// issue of the checkout's origin, and is not read when the origin is not on
// github.com.
func readReviewLinkedIssues(ctx context.Context, checkout, base, head string, requested []issueMention, detect, localOnly bool) (linked []localreview.LinkedIssue, notListed int) {
	origin, _ := checkoutGitHubRepository(ctx, checkout)
	mentions := slices.Clone(requested)
	if detect {
		mentions = append(mentions, commitIssueMentions(ctx, checkout, base, head)...)
	}
	seen := map[string]bool{}
	asked := 0
	for _, mention := range mentions {
		repository := mention.repository
		if repository == "" {
			repository = origin
		}
		key := strings.ToLower(repository) + "#" + strconv.Itoa(mention.number)
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(linked) == localreview.MaxLinkedIssueMentions {
			notListed++
			continue
		}
		issue := localreview.LinkedIssue{Reference: "#" + strconv.Itoa(mention.number)}
		if repository != "" && !strings.EqualFold(repository, origin) {
			issue.Reference = repository + issue.Reference
		}
		switch {
		case repository == "":
			issue.NotRead = localreview.IssueNoGitHubOrigin
		case localOnly && !mention.requested:
			issue.NotRead = localreview.IssueLocalOnly
		case asked == review.MaxLinkedIssues:
			issue.NotRead = localreview.IssueOverLimit
		default:
			asked++
			issue.Issue, issue.NotRead = readLinkedIssue(ctx, repository, mention.number)
			if issue.NotRead == "" {
				issue.ReadAt, issue.Requested = localReviewClock{}.Now().UTC().Truncate(time.Second), localOnly
			}
		}
		linked = append(linked, issue)
	}
	return linked, notListed
}

type reviewLinkedIssuesKey struct{}

type reviewLinkedIssues struct {
	linked    []localreview.LinkedIssue
	notListed int
}

// withReviewLinkedIssues carries the linked issues a review read, or a
// discussion took from the review's record, and the count of those past the
// listed ones, to the review command it runs.
func withReviewLinkedIssues(ctx context.Context, linked []localreview.LinkedIssue, notListed int) context.Context {
	return context.WithValue(ctx, reviewLinkedIssuesKey{}, reviewLinkedIssues{linked, notListed})
}

// reviewLinkedIssuesOf are the linked issues and the count of
// withReviewLinkedIssues, or nil and 0.
func reviewLinkedIssuesOf(ctx context.Context) ([]localreview.LinkedIssue, int) {
	if ctx == nil {
		return nil, 0
	}
	value, _ := ctx.Value(reviewLinkedIssuesKey{}).(reviewLinkedIssues)
	return value.linked, value.notListed
}

// recordedLinkedIssues are the issues of linked that were read, as the
// review record keeps them.
func recordedLinkedIssues(linked []localreview.LinkedIssue) []reviewapp.LinkedIssue {
	var issues []reviewapp.LinkedIssue
	for _, value := range linked {
		if value.NotRead != "" {
			continue
		}
		issue := value.Issue
		issues = append(issues, reviewapp.LinkedIssue{Repository: issue.Repository, Number: issue.Number, Title: issue.Title, Text: issue.Text, State: issue.State, Truncated: issue.Truncated, ReadAt: value.ReadAt})
	}
	return issues
}

// linkedIssuesOfRecord are the linked issues a review record kept, as a
// discussion of the review sends them again. An issue the record cannot
// give back is left out.
func linkedIssuesOfRecord(recorded []reviewapp.LinkedIssue) []localreview.LinkedIssue {
	var linked []localreview.LinkedIssue
	for _, value := range recorded {
		issue, err := review.NewLinkedIssue(value.Repository, value.Number, value.Title, value.Text, value.State)
		if err != nil || value.ReadAt.IsZero() || len(linked) == review.MaxLinkedIssues {
			continue
		}
		issue.Truncated = issue.Truncated || value.Truncated
		linked = append(linked, localreview.LinkedIssue{Reference: value.Repository + "#" + strconv.Itoa(value.Number), Issue: issue, ReadAt: value.ReadAt})
	}
	return linked
}
