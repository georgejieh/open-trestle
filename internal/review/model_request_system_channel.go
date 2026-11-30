package review

import (
	"math"

	"github.com/georgejieh/open-trestle/internal/provider"
)

// ModelRequestSystemChannelBytes returns the byte length of the trusted system
// channel an adapter sends alongside request: the pinned host contract and any
// specialist guidance from TrustedModelRequestInstructions. A sanitized egress
// request and a local verification envelope are measured by the inner request
// they carry, which is the request the adapter unwraps and sends. A request
// without a trusted contract has no system channel and returns 0.
//
// ModelRequestBudget adds exactly these bytes to its estimate. Callers that
// plan or record an estimate outside this package count the same value.
func ModelRequestSystemChannelBytes(request provider.Request) uint32 {
	_, systemBytes := modelRequestEstimateParts(request)
	return systemBytes
}

// ModelRequestInputBytes is the input count ModelRequestBudget measures for
// request, before any declared floor: its payload, the trusted system channel
// and the framing reserve. A request is measured the same before and after the
// sanitizer wraps it.
func ModelRequestInputBytes(request provider.Request) uint64 {
	payload, systemBytes := modelRequestEstimateParts(request)
	return uint64(len(payload)) + uint64(systemBytes) + modelRequestFramingReserve
}

// modelRequestEstimateParts returns the payload ModelRequestBudget measures and
// the system channel bytes sent with it.
func modelRequestEstimateParts(request provider.Request) ([]byte, uint32) {
	payload, contract := modelRequestMeasuredPayloads(request)
	instructions, err := TrustedModelRequestInstructions(contract)
	if err != nil {
		return payload, 0
	}
	// The system channel is bounded by the pinned contracts and the embedded
	// catalog; saturating keeps an impossible overflow from shrinking it.
	return payload, uint32(min(uint64(len(instructions)), math.MaxUint32))
}

// modelRequestMeasuredPayloads returns the payload ModelRequestBudget measures
// and the payload whose trusted contract the adapter sends. A sanitized
// request and a valid local verification envelope are measured by the inner
// request they carry, which is what the model receives, and carry their
// contract in it; every other request is measured by its complete payload.
func modelRequestMeasuredPayloads(request provider.Request) ([]byte, []byte) {
	payload := request.Payload()
	contract := payload
	if sanitized, err := ParseSanitizedModelRequest(payload); err == nil {
		payload, contract = sanitized.request.Payload(), sanitized.request.Payload()
	} else if scope, err := ModelRequestReviewScopeIdentity(request); err == nil {
		if inner, err := LocalVerificationPayload(request, scope, provider.ProviderZoneLocal); err == nil {
			contract = inner
		}
	}
	return payload, contract
}
