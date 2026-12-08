package legacycaller

import (
	"context"

	modelhandler "github.com/georgejieh/da-yu/handlers/model"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/provider"
)

func forbidden(ctx context.Context, dispatcher gateway.RouteDispatcher, authorization gateway.RouteAttemptAuthorization, request provider.Request) {
	_, _ = gateway.DispatchAuthorizedSanitizedRoute(ctx, dispatcher, authorization, request, "receipt")
	_, _ = modelhandler.NewSanitizedDispatchProof()
	_ = modelhandler.SanitizedDispatchProof{receiptIdentity: "receipt"}
}
