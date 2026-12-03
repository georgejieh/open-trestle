// Package repoconfig reads a repository's committed review configuration,
// .trestle/config.yaml, into a closed set of settings with bounds checked.
package repoconfig

import (
	"fmt"

	"github.com/georgejieh/open-trestle/internal/pathglob"
)

// Limits of schema version 1.
const (
	MaxBytes            = 64 << 10
	maxExclude          = 32
	maxInstructions     = 16
	maxChecks           = 16
	maxGlobs            = 16
	maxInstructionBytes = 1 << 10
	maxCheckBytes       = 2 << 10
	maxNameBytes        = 64
)

// Strictness selects which findings a review reports.
type Strictness string

const (
	StrictnessSerious  Strictness = "serious"
	StrictnessStandard Strictness = "standard"
	StrictnessAll      Strictness = "all"
)

// Mode is how a check's failure is reported.
type Mode string

const (
	ModeError   Mode = "error"
	ModeWarning Mode = "warning"
)

// LinkedIssues turns reading issues linked to a change on or off.
type LinkedIssues string

const (
	LinkedIssuesAuto LinkedIssues = "auto"
	LinkedIssuesOff  LinkedIssues = "off"
)

// Config is a decoded configuration with defaults applied.
type Config struct {
	Version      int
	Review       Review
	Paths        Paths
	Instructions []Instruction
	Checks       []Check
	Intent       Intent
}

// Review holds the review settings.
type Review struct {
	Strictness Strictness
}

// Paths holds the globs of files a review leaves out.
type Paths struct {
	Exclude []string
}

// Instruction is review guidance for the paths that match its globs.
type Instruction struct {
	Paths []string
	Text  string
	Line  int
}

// Check is a named rule the review checks on the paths that match its globs.
type Check struct {
	Name  string
	Paths []string
	Mode  Mode
	Text  string
	Line  int
}

// Intent holds where a review reads a change's stated intent from.
type Intent struct {
	LinkedIssues LinkedIssues
}

// Error is a refusal at a line. Line is 0 when it concerns the whole file.
type Error struct {
	Line   int
	Reason string
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return e.Reason
	}
	return fmt.Sprintf("line %d: %s", e.Line, e.Reason)
}

// Default is the configuration of a repository without a config file.
func Default() Config {
	return Config{
		Version: 1,
		Review:  Review{Strictness: StrictnessStandard},
		Intent:  Intent{LinkedIssues: LinkedIssuesAuto},
	}
}

// Excluded reports whether a repository path matches an exclude glob.
func (c Config) Excluded(path string) bool {
	for _, glob := range c.Paths.Exclude {
		if pathglob.Match(glob, path) {
			return true
		}
	}
	return false
}

// InstructionsFor returns the instructions whose globs match a repository
// path, in file order.
func (c Config) InstructionsFor(path string) []Instruction {
	var matched []Instruction
	for _, instruction := range c.Instructions {
		for _, glob := range instruction.Paths {
			if pathglob.Match(glob, path) {
				matched = append(matched, instruction)
				break
			}
		}
	}
	return matched
}
