package localreview

import "github.com/georgejieh/open-trestle/runtimecatalog"

// observedPlanResolver is a credential resolver that also serves ChatGPT plan
// connections; the reasoning tokens their responses report are added to the
// observer's plan observation as well.
type observedPlanResolver struct {
	runtimecatalog.OpenAICredentialResolver
	plan     runtimecatalog.ChatGPTPlanResolver
	observer *routeFailureObserver
}

// observePlanResolver returns resolver, wrapped when it serves ChatGPT plan
// connections.
func observePlanResolver(resolver runtimecatalog.OpenAICredentialResolver, observer *routeFailureObserver) runtimecatalog.OpenAICredentialResolver {
	plan, ok := resolver.(runtimecatalog.ChatGPTPlanResolver)
	if !ok {
		return resolver
	}
	return observedPlanResolver{OpenAICredentialResolver: resolver, plan: plan, observer: observer}
}

func (r observedPlanResolver) ResolveChatGPTPlan(clientID string) (runtimecatalog.ChatGPTPlanConnection, error) {
	connection, err := r.plan.ResolveChatGPTPlan(clientID)
	if err != nil {
		return runtimecatalog.ChatGPTPlanConnection{}, err
	}
	report := connection.OnReasoning
	connection.OnReasoning = func(tokens uint64) {
		if report != nil {
			report(tokens)
		}
		r.observer.recordReasoning(tokens)
	}
	return connection, nil
}
