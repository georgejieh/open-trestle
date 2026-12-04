package agentprofile

import (
	"sync"

	"github.com/georgejieh/open-trestle/internal/pathglob"
)

var packagedCatalog = sync.OnceValues(DefaultCatalog)

// SecurityPathSignals returns what in a changed file's path activates the
// security probe, in signal order: the probe's signals that the path's words
// and file class give, and secrets for a path its path globs match. A
// vendored or generated file activates no profile and returns none.
func SecurityPathSignals(filePath string) []Signal {
	catalog, err := packagedCatalog()
	if err != nil || !validRepositoryPath(filePath) {
		return nil
	}
	profile, ok := catalog.Profile(ProfileSecurityProbe)
	if !ok {
		return nil
	}
	language, hasLanguage := languageForPath(filePath)
	class := classifyPath(filePath, language, hasLanguage)
	if class == FileClassVendor || class == FileClassGenerated {
		return nil
	}
	set := map[Signal]struct{}{}
	for _, signal := range pathSignals(filePath, class) {
		if containsSignal(profile.activation.Signals, signal) {
			set[signal] = struct{}{}
		}
	}
	for _, glob := range profile.activation.PathGlobs {
		if pathglob.Match(glob, filePath) {
			set[SignalSecrets] = struct{}{}
		}
	}
	return sortedSignals(set)
}
