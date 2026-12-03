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
		fallback := statusFailure(response.StatusCode, response.Header)
		if refusal.Recovery() == chatgpt.RecoveryReport && fallback.Failure() == gateway.RouteFailureInvalidResponse {
			refusal.Rejection = chatgpt.RejectUnexpectedStatus
		}
		return a.planFailure(refusal, fallback)
	}
	// A stream that ends in an answer Open Trestle does not accept keeps the
	// unknown outcome of a request the model may have run.
	rejected := func(rejection chatgpt.Rejection) gateway.RouteDispatchResult {
		refusal := chatgpt.NewPlanError(chatgpt.FailureNotAccepted, http.StatusOK, requestID, "", "", "")
		refusal.Rejection = rejection
		return a.planFailure(refusal, failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0))
	}
	limit := uint64(maxOutputTokens) * planOutputBytesPerToken
	var event planEventWire
	body := bufio.NewReader(response.Body)
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		mediaType = sniffPlanBody(body)
	}
	switch mediaType {
	case "text/event-stream":
		event, err = readPlanStream(body, limit)
	case "application/json":
		event, err = readPlanBody(body, limit)
	case "text/html":
		err = planStreamError{chatgpt.RejectHTML}
	case "":
		err = planStreamError{chatgpt.RejectEmptyBody}
	case sniffedUnknown:
		err = planStreamError{chatgpt.RejectNoContentType}
	default:
		err = planStreamError{chatgpt.RejectNotEventStream}
	}
	stop()
	_ = response.Body.Close()
	streamFailure := func(failure chatgpt.Failure, class gateway.RouteFailureClass) gateway.RouteDispatchResult {
		return a.planFailure(chatgpt.NewPlanError(failure, http.StatusOK, requestID, "", "", ""), failed(class, gateway.RouteReplayOutcomeUnknown, 0))
	}
	var malformed planStreamError
	switch {
	case errors.Is(err, errPlanOutputCapped):
		return streamFailure(chatgpt.FailureOutputCapped, gateway.RouteFailureOutputExhausted)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return streamFailure(chatgpt.FailureInterrupted, gateway.RouteFailureTransport)
	case errors.As(err, &malformed):
		return rejected(malformed.rejection)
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
		return rejected(chatgpt.RejectUndecodableResponse)
	}
	if event.Type == "response.completed" || event.Type == "response.incomplete" {
		a.planReasoning(wire.Usage)
	}
	switch event.Type {
	case "response.completed":
		if wire.Status != "completed" {
			return rejected(chatgpt.RejectStatusNotCompleted)
		}
		normalized, err := normalizeResponse(event.Response, route)
		if err != nil {
			return rejected(planRejection(wire.responseWire, route))
		}
		result, err := gateway.NewSuccessfulRouteDispatchResult(normalized)
		if err != nil {
			return rejected(chatgpt.RejectResponse)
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
		incomplete := chatgpt.NewPlanError(chatgpt.FailureIncomplete, http.StatusOK, requestID, "", "", reason)
		if incomplete.Reason == "" {
			incomplete.Rejection = chatgpt.RejectIncompleteReason
		}
		return a.planFailure(incomplete, failedWithUsage(class, gateway.RouteReplayOutcomeUnknown, usage))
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

// planStreamError is a stream Open Trestle does not accept, with the
// rejection that says why. It is errInvalidResponseBody to other callers.
type planStreamError struct{ rejection chatgpt.Rejection }

func (e planStreamError) Error() string        { return errInvalidResponseBody.Error() }
func (e planStreamError) Is(target error) bool { return target == errInvalidResponseBody }

// planRejection says why normalizeResponse refused the response object of a
// response.completed event whose status is completed. It runs only after that
// refusal, so it changes nothing that is accepted, and it compares the fields
// without keeping any of them. It checks in normalizeResponse's order.
func planRejection(wire responseWire, route provider.RouteReference) chatgpt.Rejection {
	requested := modelSelector(route)
	switch {
	case wire.ID == "" || len(wire.ID) > 512:
		return chatgpt.RejectID
	case wire.Object != "response":
		return chatgpt.RejectObjectNotResponse
	case wire.Model != requested && strings.HasPrefix(wire.Model, requested+"-"):
		return chatgpt.RejectModelVariant
	case wire.Model != requested:
		return chatgpt.RejectModelDiffers
	case len(wire.Output) > maximumOutputItems:
		return chatgpt.RejectTooManyOutputItems
	}
	if _, err := finishReason(wire); err != nil {
		return chatgpt.RejectFinishReason
	}
	parts := 0
	for _, raw := range wire.Output {
		var header outputHeaderWire
		if json.Unmarshal(raw, &header) != nil {
			return chatgpt.RejectOutputItemKind
		}
		switch header.Type {
		case "reasoning":
			var reasoning reasoningWire
			if json.Unmarshal(raw, &reasoning) != nil || !validReasoning(reasoning) {
				return chatgpt.RejectReasoningItem
			}
		case "message":
			var message messageWire
			if json.Unmarshal(raw, &message) != nil || message.ID == "" || len(message.ID) > 512 || message.Role != "assistant" || message.Status != "completed" {
				return chatgpt.RejectMessage
			}
			if len(message.Content) > maximumOutputItems {
				return chatgpt.RejectTooManyOutputItems
			}
			for _, item := range message.Content {
				if _, err := normalizeContent(item); err != nil {
					return chatgpt.RejectOutputPart
				}
				if parts++; parts > maximumOutputItems {
					return chatgpt.RejectTooManyOutputItems
				}
			}
		default:
			return chatgpt.RejectOutputItemKind
		}
	}
	if parts == 0 {
		return chatgpt.RejectNoOutputText
	}
	if _, err := normalizeUsage(wire.Usage); err != nil {
		return chatgpt.RejectUsage
	}
	return chatgpt.RejectResponse
}

// readPlanStream reads server-sent events until a terminal event
// (response.completed, response.failed, response.incomplete or error) and
// returns it. The text of the delta events counts toward limit bytes, and so
// does the output text of the terminal event; passing it returns
// errPlanOutputCapped. A stream that ends before a
// terminal event returns io.ErrUnexpectedEOF; a malformed one, or one longer
// than maximumResponseBytes, returns a planStreamError.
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
			return planEventWire{}, planStreamError{chatgpt.RejectMalformedStream}
		}
		switch event.Type {
		case "response.completed", "response.failed", "response.incomplete", "error":
			if validateJSONShape(data) != nil {
				return planEventWire{}, planStreamError{chatgpt.RejectEventKeys}
			}
			if event.Type != "error" && len(event.Response) == 0 {
				return planEventWire{}, planStreamError{chatgpt.RejectNoResponse}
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
		if errors.Is(err, bufio.ErrTooLong) || errors.Is(err, errInvalidResponseBody) {
			return planEventWire{}, planStreamError{chatgpt.RejectStreamTooLarge}
		}
		return planEventWire{}, err
	}
	return planEventWire{}, io.ErrUnexpectedEOF
}

// sniffedUnknown is what sniffPlanBody returns for a body it does not know.
const sniffedUnknown = "unknown"

// sniffPlanBody names the media type of an answer that came without a
// Content-Type header, from the first byte after any white space: a field of
// an event stream, a JSON object or a tag. It is "" for an empty body. The
// body is then read and checked as that type, so a wrong guess is refused
// there.
func sniffPlanBody(body *bufio.Reader) string {
	for {
		first, err := body.Peek(1)
		if err != nil {
			return ""
		}
		switch first[0] {
		case ' ', '\t', '\r', '\n':
			_, _ = body.Discard(1)
		case ':', 'd', 'e', 'i', 'r':
			return "text/event-stream"
		case '{':
			return "application/json"
		case '<':
			return "text/html"
		default:
			return sniffedUnknown
		}
	}
}

// readPlanBody reads a 200 answer sent as one JSON document instead of an
// event stream, and returns it as the terminal event it stands for: a
// response object as the event of its status, an error object as an error
// event. The response is then held to the checks of a streamed one.
func readPlanBody(body io.Reader, limit uint64) (planEventWire, error) {
	content, err := io.ReadAll(&boundedReader{reader: body, remaining: maximumResponseBytes})
	if errors.Is(err, errInvalidResponseBody) {
		return planEventWire{}, planStreamError{chatgpt.RejectStreamTooLarge}
	}
	if err != nil {
		return planEventWire{}, err
	}
	var wire struct {
		Object string         `json:"object"`
		Status string         `json:"status"`
		Error  *planErrorWire `json:"error"`
	}
	if !utf8.Valid(content) || json.Unmarshal(content, &wire) != nil {
		return planEventWire{}, planStreamError{chatgpt.RejectJSONBody}
	}
	switch {
	case wire.Object == "response":
		if validateJSONShape(content) != nil {
			return planEventWire{}, planStreamError{chatgpt.RejectEventKeys}
		}
		if planOutputBytes(content) > limit {
			return planEventWire{}, errPlanOutputCapped
		}
		event := planEventWire{Type: "response.completed", Response: content}
		if wire.Status == "failed" || wire.Status == "incomplete" {
			event.Type = "response." + wire.Status
		}
		return event, nil
	case wire.Error != nil:
		return planEventWire{Type: "error", Code: wire.Error.Code, Param: wire.Error.Param}, nil
	}
	return planEventWire{}, planStreamError{chatgpt.RejectJSONBody}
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
