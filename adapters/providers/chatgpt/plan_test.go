package chatgpt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestPlanErrorRecovery(t *testing.T) {
	for _, test := range []struct {
		failure Failure
		status  int
		code    string
		want    Recovery
	}{
		{FailureAdmission, 429, "subscription_sharing_usage_limit_exceeded", RecoveryPause},
		{FailureResponse, 200, "subscription_sharing_usage_limit_exceeded", RecoveryPause},
		{FailureAdmission, 503, "subscription_sharing_usage_unavailable", RecoveryRetryLater},
		{FailureResponse, 200, "subscription_sharing_usage_unavailable", RecoveryRetryLater},
		{FailureAdmission, 503, "subscription_sharing_user_unavailable", RecoveryRetryLater},
		{FailureAdmission, 403, "subscription_sharing_user_not_eligible", RecoveryNotEligible},
		{FailureAdmission, 400, "subscription_sharing_unsupported_capability", RecoveryFixRequest},
		{FailureAdmission, 403, "subscription_sharing_route_not_supported", RecoveryFixRequest},
		{FailureAdmission, 401, "subscription_sharing_invalid_user", RecoveryCheckCredential},
		{FailureAdmission, 403, "chatpass_v2_scope_not_authorized", RecoveryFixConfiguration},
		{FailureAdmission, 403, "chatpass_v2_invalid_authorization_context", RecoveryFixConfiguration},
		{FailureAdmission, 401, "", RecoveryCheckCredential},
		{FailureAdmission, 403, "", RecoveryNotEligible},
		{FailureAdmission, 503, "", RecoveryRetryLater},
		{FailureAdmission, 500, "", RecoveryReport},
		{FailureAdmission, 429, "rate_limit_exceeded", RecoveryReport},
		{FailureResponse, 200, "server_error", RecoveryReport},
		{FailureOutputCapped, 200, "", RecoveryReport},
	} {
		if got := NewPlanError(test.failure, test.status, "", test.code, "", "").Recovery(); got != test.want {
			t.Errorf("%s %d %q: recovery %d, want %d", test.failure, test.status, test.code, got, test.want)
		}
	}
}

func TestAdmissionErrorKeepsOnlyFormattedFields(t *testing.T) {
	planErr := AdmissionError(400, "req_abc-123", []byte(`{"error":{"code":"subscription_sharing_unsupported_capability","param":"tools[0].type","message":"secret `+canary+`"}}`))
	if planErr.Status != 400 || planErr.Code != "subscription_sharing_unsupported_capability" || planErr.Param != "tools[0].type" || planErr.RequestID != "req_abc-123" || planErr.Failure != FailureAdmission {
		t.Fatalf("admission error = %+v", *planErr)
	}
	if text := planErr.Error(); strings.Contains(text, canary) || text != "ChatGPT plan request failed: admission, HTTP 400, subscription_sharing_unsupported_capability, param tools[0].type, request req_abc-123" {
		t.Fatalf("admission error text = %q", text)
	}
	detail := AdmissionError(503, "req id with spaces", []byte(`{"detail":"Direct routing unavailable `+canary+`"}`))
	if detail.Code != "" || detail.RequestID != "" || strings.Contains(fmt.Sprintf("%+v", *detail), canary) {
		t.Fatalf("detail admission error = %+v", *detail)
	}
	odd := AdmissionError(400, "", []byte(`{"error":{"code":"Bearer `+canary+`","param":"`+canary+` x"}}`))
	if odd.Code != "" || odd.Param != "" {
		t.Fatalf("unformatted fields kept: %+v", *odd)
	}
}

func TestModelsKeepsListedModelsInOrder(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	var authorization string
	f.models = func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"models":[
			{"slug":"gpt-6.2-sol","display_name":"GPT-6.2 Sol","visibility":"list"},
			{"slug":"internal-model","display_name":"Internal","visibility":"hide"},
			{"slug":"gpt-6-luna","display_name":"","visibility":"list"},
			{"slug":"gpt-6.1-sol","display_name":"GPT-6.1 Sol","visibility":"list","extra":true}
		]}`)
	}
	models, err := c.Models(context.Background(), f.issuedID)
	if err != nil {
		t.Fatal(err)
	}
	want := []Model{{"gpt-6.2-sol", "GPT-6.2 Sol"}, {"gpt-6-luna", "gpt-6-luna"}, {"gpt-6.1-sol", "GPT-6.1 Sol"}}
	if !slices.Equal(models, want) {
		t.Fatalf("models = %v", models)
	}
	if !strings.HasPrefix(authorization, "Bearer access-") || !strings.HasSuffix(authorization, canary) {
		t.Fatalf("model list was not sent with the access token")
	}
}

func TestModelsErrors(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	for _, test := range []struct {
		name    string
		status  int
		body    string
		check   func(error) bool
		message string
	}{
		{"usage limit", 429, `{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"%s"}}`, func(err error) bool {
			var planErr *PlanError
			return errors.As(err, &planErr) && planErr.Recovery() == RecoveryPause && planErr.RequestID == "req_models1"
		}, "plan error with request ID"},
		{"not eligible", 403, `{"detail":"%s"}`, func(err error) bool {
			var planErr *PlanError
			return errors.As(err, &planErr) && planErr.Recovery() == RecoveryNotEligible
		}, "not eligible plan error"},
		{"no models array", 200, `{"data":["%s"]}`, func(err error) bool { return errors.Is(err, ErrProtocol) }, "protocol error"},
		{"bad slug", 200, `{"models":[{"slug":"a b %s","display_name":"x","visibility":"list"}]}`, func(err error) bool { return errors.Is(err, ErrProtocol) }, "protocol error"},
		{"control character", 200, `{"models":[{"slug":"gpt-x","display_name":"a\u0007%s","visibility":"list"}]}`, func(err error) bool { return errors.Is(err, ErrProtocol) }, "protocol error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f.models = func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-Id", "req_models1")
				w.WriteHeader(test.status)
				_, _ = fmt.Fprintf(w, test.body, r.Header.Get("Authorization"))
			}
			models, err := c.Models(context.Background(), f.issuedID)
			if models != nil || !test.check(err) {
				t.Fatalf("got %v, %v; want %s", models, err, test.message)
			}
			f.requireNoSecret(t, err.Error())
		})
	}
}

func TestModelsReadsThePublicListShape(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	f.models = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"gpt-6.1-sol","object":"model","created":1,"owned_by":"openai"},{"id":"gpt-6-luna","object":"model"}]}`)
	}
	models, err := c.Models(context.Background(), f.issuedID)
	if err != nil || !slices.Equal(models, []Model{{"gpt-6.1-sol", "gpt-6.1-sol"}, {"gpt-6-luna", "gpt-6-luna"}}) {
		t.Fatalf("models = %v %v", models, err)
	}
	f.models = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"a b"}]}`)
	}
	if _, err := c.Models(context.Background(), f.issuedID); !errors.Is(err, ErrProtocol) {
		t.Fatalf("an unusable ID was accepted: %v", err)
	}
}

func TestModelsWithoutSignIn(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	if _, err := c.Models(context.Background(), f.issuedID); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("models without an account = %v", err)
	}
}
