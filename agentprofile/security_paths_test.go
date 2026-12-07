package agentprofile

import (
	"slices"
	"testing"
)

func TestSecurityPathSignalsFollowTheProbeActivation(t *testing.T) {
	for path, want := range map[string][]Signal{
		"internal/auth/session.go":    {SignalAuth},
		"api/handler.go":              {SignalHTTP},
		".github/workflows/ci.yml":    {SignalCIConfig},
		"go.mod":                      {SignalDependencyManifest},
		"package-lock.json":           {SignalDependencyManifest},
		"deploy/site.pem":             {SignalSecrets},
		"internal/server/login.go":    {SignalAuth, SignalHTTP},
		"config/.env":                 {SignalSecrets},
		"calc/divide.go":              nil,
		"vendor/auth/token.go":        nil,
		"internal/locks/sync_test.go": nil,
		"../auth.go":                  nil,
	} {
		if got := SecurityPathSignals(path); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
