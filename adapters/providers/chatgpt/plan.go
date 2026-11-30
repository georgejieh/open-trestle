package chatgpt

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// UsageURL is the ChatGPT settings page where the user reviews and manages
// plan usage.
const UsageURL = "https://chatgpt.com/settings/usage"

// Failure is the stage at which a ChatGPT plan request failed.
type Failure uint8

const (
	// FailureAdmission is an HTTP error answer sent before any event stream.
	FailureAdmission Failure = iota + 1
	// FailureResponse is a response.failed or error event.
	FailureResponse
	// FailureIncomplete is a response.incomplete event.
	FailureIncomplete
	// FailureInterrupted is a stream that ended, timed out or broke before
	// its terminal event.
	FailureInterrupted
	// FailureCancelled is a request the caller cancelled.
	FailureCancelled
	// FailureOutputCapped is a stream the client stopped at its output limit.
	// The answer is truncated.
	FailureOutputCapped
)

func (f Failure) String() string {
	switch f {
	case FailureAdmission:
		return "admission"
	case FailureResponse:
		return "response_failed"
	case FailureIncomplete:
		return "response_incomplete"
	case FailureInterrupted:
		return "interrupted"
	case FailureCancelled:
		return "cancelled"
	case FailureOutputCapped:
		return "output_capped"
	}
	return ""
}

// Recovery is what OpenAI documents for a failed plan request.
type Recovery uint8

const (
	// RecoveryReport has no documented recovery: report the failure with its
	// status, code and request ID.
	RecoveryReport Recovery = iota + 1
	// RecoveryPause is a usage limit: pause new plan requests and point the
	// user to UsageURL. No reset time is known.
	RecoveryPause
	// RecoveryRetryLater keeps the credentials and retries later with bounded
	// backoff.
	RecoveryRetryLater
	// RecoveryNotEligible is plan usage that the user, workspace, region or
	// policy does not allow: explain it, without a retry or a new sign-in.
	RecoveryNotEligible
	// RecoveryFixRequest is a request that uses a capability (PlanError.Param)
	// or route the plan does not support. The same request is not sent again.
	RecoveryFixRequest
	// RecoveryCheckCredential is a signed identity OpenAI did not accept. Keep
	// the request ID; ask for a new sign-in only after a confirmed revocation
	// or a terminal refresh error.
	RecoveryCheckCredential
	// RecoveryFixConfiguration is a client or grant configuration that does
	// not authorize the request. It is not retried.
	RecoveryFixConfiguration
)

// PlanError is a failed ChatGPT plan request. It holds OpenAI's status,
// error code, parameter and request ID, each only when it has the expected
// form; response text is not kept.
type PlanError struct {
	Failure Failure
	// Status is the HTTP status of the answer: the error status at
	// admission, 200 once a stream was open.
	Status int
	// Code is error.code.
	Code string
	// Param is error.param, the request field OpenAI refused.
	Param string
	// Reason is incomplete_details.reason of an incomplete response.
	Reason string
	// RequestID is the x-request-id header of the answer.
	RequestID string
	// RetryAfter is the delay an admission answer's Retry-After header
	// named in seconds, or zero.
	RetryAfter time.Duration
}

var (
	paramPattern     = regexp.MustCompile(`^[A-Za-z0-9_.\[\]-]{1,128}$`)
	requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// NewPlanError builds a PlanError, keeping each of requestID, code, param
// and reason only when it has the expected form.
func NewPlanError(failure Failure, status int, requestID, code, param, reason string) *PlanError {
	keep := func(value string, pattern *regexp.Regexp) string {
		if pattern.MatchString(value) {
			return value
		}
		return ""
	}
	return &PlanError{Failure: failure, Status: status, Code: keep(code, errorCodePattern), Param: keep(param, paramPattern), Reason: keep(reason, errorCodePattern), RequestID: keep(requestID, requestIDPattern)}
}

// AdmissionError reads an HTTP error answer of the plan route, whose body is
// {"error":{"code":...,"param":...}} or {"detail":"..."}. The detail is
// diagnostic text and is not kept.
func AdmissionError(status int, requestID string, body []byte) *PlanError {
	var envelope struct {
		Error struct {
			Code  json.RawMessage `json:"code"`
			Param json.RawMessage `json:"param"`
		} `json:"error"`
	}
	var code, param string
	if json.Unmarshal(body, &envelope) == nil {
		_ = json.Unmarshal(envelope.Error.Code, &code)
		_ = json.Unmarshal(envelope.Error.Param, &param)
	}
	return NewPlanError(FailureAdmission, status, requestID, code, param, "")
}

// Recovery returns the documented recovery for the error code, and for an
// admission answer without a known code the recovery of its status.
func (e *PlanError) Recovery() Recovery {
	switch e.Code {
	case "subscription_sharing_usage_limit_exceeded":
		return RecoveryPause
	case "subscription_sharing_usage_unavailable", "subscription_sharing_user_unavailable":
		return RecoveryRetryLater
	case "subscription_sharing_user_not_eligible":
		return RecoveryNotEligible
	case "subscription_sharing_unsupported_capability", "subscription_sharing_route_not_supported":
		return RecoveryFixRequest
	case "subscription_sharing_invalid_user":
		return RecoveryCheckCredential
	case "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context":
		return RecoveryFixConfiguration
	}
	if e.Failure == FailureAdmission {
		switch e.Status {
		case http.StatusUnauthorized:
			return RecoveryCheckCredential
		case http.StatusForbidden:
			return RecoveryNotEligible
		case http.StatusServiceUnavailable:
			return RecoveryRetryLater
		}
	}
	return RecoveryReport
}

func (e *PlanError) Error() string {
	parts := []string{"ChatGPT plan request failed: " + e.Failure.String()}
	if e.Status != 0 {
		parts = append(parts, "HTTP "+strconv.Itoa(e.Status))
	}
	for _, value := range []string{e.Code, e.Reason} {
		if value != "" {
			parts = append(parts, value)
		}
	}
	if e.Param != "" {
		parts = append(parts, "param "+e.Param)
	}
	if e.RequestID != "" {
		parts = append(parts, "request "+e.RequestID)
	}
	return strings.Join(parts, ", ")
}

// Model is a model the signed-in ChatGPT account may use.
type Model struct {
	// Slug is the model ID that inference requests send.
	Slug string
	// DisplayName is the name to show the user.
	DisplayName string
}

var modelSlugPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

const maxDisplayNameBytes = 256

// Models lists the models of the account's ChatGPT plan that OpenAI marks
// for display, in OpenAI's order. The list depends on the account. An error
// answer from OpenAI returns a *PlanError.
func (c *Client) Models(ctx context.Context, clientID string) ([]Model, error) {
	token, err := c.AccessToken(ctx, clientID)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+"/models", nil)
	if err != nil {
		return nil, ErrProtocol
	}
	if err := token.Authorize(request); err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, ErrTemporary
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, ErrTemporary
	}
	if response.StatusCode != http.StatusOK {
		return nil, AdmissionError(response.StatusCode, response.Header.Get("X-Request-Id"), body)
	}
	var listing struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
		} `json:"models"`
	}
	if len(body) > maxResponseBytes || json.Unmarshal(body, &listing) != nil || listing.Models == nil {
		return nil, fmt.Errorf("%w: unreadable model list", ErrProtocol)
	}
	models := []Model{}
	for _, entry := range listing.Models {
		if entry.Visibility != "list" {
			continue
		}
		if !modelSlugPattern.MatchString(entry.Slug) || !displayable(entry.DisplayName) {
			return nil, fmt.Errorf("%w: model list entry unusable", ErrProtocol)
		}
		name := entry.DisplayName
		if name == "" {
			name = entry.Slug
		}
		models = append(models, Model{Slug: entry.Slug, DisplayName: name})
	}
	return models, nil
}

// displayable reports whether name is bounded UTF-8 text without control
// characters.
func displayable(name string) bool {
	return len(name) <= maxDisplayNameBytes && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}
