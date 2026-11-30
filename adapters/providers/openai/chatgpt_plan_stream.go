package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
)

// errPlanOutputCapped is a stream whose streamed text passed the client-side
// output limit.
var errPlanOutputCapped = errors.New("ChatGPT plan output limit reached")

// planEventWire is one server-sent event of a Responses stream. Response is
// the response object of response.completed, response.failed and
// response.incomplete; Code and Param are the fields of an error event.
type planEventWire struct {
	Type     string          `json:"type"`
	Delta    json.RawMessage `json:"delta"`
	Response json.RawMessage `json:"response"`
	Code     json.RawMessage `json:"code"`
	Param    json.RawMessage `json:"param"`
}

type planErrorWire struct {
	Code  json.RawMessage `json:"code"`
	Param json.RawMessage `json:"param"`
}

func (w planErrorWire) fields() (code, param string) {
	_ = json.Unmarshal(w.Code, &code)
	_ = json.Unmarshal(w.Param, &param)
	return code, param
}

// planResult reads the answer to a ChatGPT plan request: an admission error
// or the event stream up to its terminal event. Only response.completed is a
// success. stop cancels the request; it runs before the body is closed, so
// a capped stream is not read further.
func (a *Adapter) planResult(ctx context.Context, response *http.Response, route provider.RouteReference, maxOutputTokens uint32, stop context.CancelFunc) gateway.RouteDispatchResult {
	requestID := response.Header.Get("X-Request-Id")
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, maximumErrorBodyBytes))
		drainAndClose(response.Body)
		refusal := chatgpt.AdmissionError(response.StatusCode, requestID, body)
		refusal.RetryAfter = time.Duration(retryAfterMilliseconds(response.Header.Get("Retry-After"))) * time.Millisecond
		return a.planFailure(refusal, statusFailure(response.StatusCode, response.Header))
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "text/event-stream" {
		drainAndClose(response.Body)
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0)
	}
	event, err := readPlanStream(response.Body, uint64(maxOutputTokens)*planOutputBytesPerToken)
	stop()
	_ = response.Body.Close()
	streamFailure := func(failure chatgpt.Failure, class gateway.RouteFailureClass) gateway.RouteDispatchResult {
		return a.planFailure(chatgpt.NewPlanError(failure, http.StatusOK, requestID, "", "", ""), failed(class, gateway.RouteReplayOutcomeUnknown, 0))
	}
	switch {
	case errors.Is(err, errPlanOutputCapped):
		return streamFailure(chatgpt.FailureOutputCapped, gateway.RouteFailureOutputExhausted)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return streamFailure(chatgpt.FailureInterrupted, gateway.RouteFailureTransport)
	case errors.Is(err, errInvalidResponseBody):
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0)
	case err != nil:
		class := bodyReadFailure(ctx, err)
		if class == gateway.RouteFailureCancelled {
			return streamFailure(chatgpt.FailureCancelled, class)
		}
		return streamFailure(chatgpt.FailureInterrupted, class)
	}
	var wire struct {
		responseWire
		Error *planErrorWire `json:"error"`
	}
	if len(event.Response) != 0 && json.Unmarshal(event.Response, &wire) != nil {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0)
	}
	if event.Type == "response.completed" || event.Type == "response.incomplete" {
		a.planReasoning(wire.Usage)
	}
	switch event.Type {
	case "response.completed":
		if wire.Status != "completed" {
			return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0)
		}
		normalized, err := normalizeResponse(event.Response, route)
		if err != nil {
			return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0)
		}
		result, err := gateway.NewSuccessfulRouteDispatchResult(normalized)
		if err != nil {
			return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0)
		}
		return result
	case "response.incomplete":
		reason := ""
		if wire.IncompleteDetails != nil {
			reason = wire.IncompleteDetails.Reason
		}
		usage, err := normalizeUsage(wire.Usage)
		if err != nil {
			usage = provider.NewUnknownRouteTokenUsage()
		}
		class := gateway.RouteFailureInvalidResponse
		if reason == "max_output_tokens" {
			class = gateway.RouteFailureOutputExhausted
		}
		return a.planFailure(chatgpt.NewPlanError(chatgpt.FailureIncomplete, http.StatusOK, requestID, "", "", reason), failedWithUsage(class, gateway.RouteReplayOutcomeUnknown, usage))
	default:
		// response.failed carries its error in the response; an error event
		// carries it at the top level.
		code, param := planErrorWire{Code: event.Code, Param: event.Param}.fields()
		if wire.Error != nil {
			code, param = wire.Error.fields()
		}
		return a.planFailure(chatgpt.NewPlanError(chatgpt.FailureResponse, http.StatusOK, requestID, code, param, ""), failed(gateway.RouteFailureProviderServer, gateway.RouteReplayOutcomeUnknown, 0))
	}
}

// planReasoning reports the reasoning tokens of a terminal event's usage to
// the configured observer, when the usage names them within its output
// tokens.
func (a *Adapter) planReasoning(usage *usageWire) {
	if a.onPlanReasoning == nil || usage == nil || usage.OutputTokenDetails == nil {
		return
	}
	if reasoning := usage.OutputTokenDetails.ReasoningTokens; reasoning != 0 && reasoning <= usage.OutputTokens {
		a.onPlanReasoning(reasoning)
	}
}

// planFailure reports err to the configured observer and returns the result
// of its documented recovery, or fallback when OpenAI documents none. A
// usage limit pauses the adapter's later plan requests. Only a refusal at
// admission had no side effect; a failure in the stream of an accepted
// request keeps the unknown outcome of a request the model may have run.
func (a *Adapter) planFailure(err *chatgpt.PlanError, fallback gateway.RouteDispatchResult) gateway.RouteDispatchResult {
	if a.onPlanFailure != nil {
		a.onPlanFailure(err)
	}
	safety := gateway.RouteReplayOutcomeUnknown
	if err.Failure == chatgpt.FailureAdmission {
		safety = gateway.RouteReplayNoSideEffect
	}
	switch err.Recovery() {
	case chatgpt.RecoveryPause:
		a.planPaused.Store(true)
		return failed(gateway.RouteFailurePaymentRequired, safety, 0)
	case chatgpt.RecoveryRetryLater:
		// OpenAI documents a retry later with bounded backoff. A refusal at
		// admission processed nothing, so it is a rate limit: the gateway
		// sends it again on the same route a bounded number of times, after
		// its Retry-After. It pauses nothing.
		if err.Failure == chatgpt.FailureAdmission {
			return failed(gateway.RouteFailureRateLimited, safety, uint32(min(err.RetryAfter.Milliseconds(), int64(^uint32(0)))))
		}
		// After the request was accepted it may have run, so it is not sent
		// again; unavailable plan usage stops inference like a usage limit.
		if err.Code == "subscription_sharing_usage_unavailable" {
			return failed(gateway.RouteFailurePaymentRequired, safety, 0)
		}
		return failed(gateway.RouteFailureProviderServer, safety, 0)
	case chatgpt.RecoveryNotEligible, chatgpt.RecoveryFixConfiguration:
		return failed(gateway.RouteFailureAuthorization, safety, 0)
	case chatgpt.RecoveryFixRequest:
		return failed(gateway.RouteFailureRequestRejected, safety, 0)
	case chatgpt.RecoveryCheckCredential:
		return failed(gateway.RouteFailureAuthentication, safety, 0)
	}
	return fallback
}

// readPlanStream reads server-sent events until a terminal event
// (response.completed, response.failed, response.incomplete or error) and
// returns it. The text of the delta events counts toward limit bytes, and so
// does the output text of the terminal event; passing it returns
// errPlanOutputCapped. A stream that ends before a
// terminal event returns io.ErrUnexpectedEOF; a malformed one, or one longer
// than maximumResponseBytes, returns errInvalidResponseBody.
func readPlanStream(body io.Reader, limit uint64) (planEventWire, error) {
	scanner := bufio.NewScanner(&boundedReader{reader: body, remaining: maximumResponseBytes})
	scanner.Buffer(make([]byte, 0, 64<<10), maximumResponseBytes)
	var data []byte
	pending := false
	streamed := uint64(0)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) != 0 {
			// The event type is read from the data; other fields are ignored.
			field, value, _ := bytes.Cut(line, []byte(":"))
			if string(field) == "data" {
				if pending {
					data = append(data, '\n')
				}
				data, pending = append(data, bytes.TrimPrefix(value, []byte(" "))...), true
			}
			continue
		}
		if !pending {
			continue
		}
		var event planEventWire
		if !utf8.Valid(data) || json.Unmarshal(data, &event) != nil || event.Type == "" {
			return planEventWire{}, errInvalidResponseBody
		}
		switch event.Type {
		case "response.completed", "response.failed", "response.incomplete", "error":
			if validateJSONShape(data) != nil || event.Type != "error" && len(event.Response) == 0 {
				return planEventWire{}, errInvalidResponseBody
			}
			// The final output is held to the limit too, since a stream may
			// carry it without deltas. It holds the streamed text, so it is
			// measured on its own.
			if planOutputBytes(event.Response) > limit {
				return planEventWire{}, errPlanOutputCapped
			}
			return event, nil
		}
		if strings.HasSuffix(event.Type, ".delta") {
			var text string
			size := uint64(len(event.Delta))
			if json.Unmarshal(event.Delta, &text) == nil {
				size = uint64(len(text))
			}
			if streamed += size; streamed > limit {
				return planEventWire{}, errPlanOutputCapped
			}
		}
		data, pending = data[:0], false
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return planEventWire{}, errInvalidResponseBody
		}
		return planEventWire{}, err
	}
	return planEventWire{}, io.ErrUnexpectedEOF
}

// planOutputBytes is the length of the output text of a response object, or 0
// when it has none or cannot be read.
func planOutputBytes(response json.RawMessage) uint64 {
	var wire struct {
		Output []struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if len(response) == 0 || json.Unmarshal(response, &wire) != nil {
		return 0
	}
	total := uint64(0)
	for _, item := range wire.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" {
				total += uint64(len(part.Text))
			}
		}
	}
	return total
}

// boundedReader reads at most remaining bytes and then fails with
// errInvalidResponseBody.
type boundedReader struct {
	reader    io.Reader
	remaining int64
}

func (r *boundedReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, errInvalidResponseBody
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.reader.Read(p)
	r.remaining -= int64(n)
	return n, err
}
