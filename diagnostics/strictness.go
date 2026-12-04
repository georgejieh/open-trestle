package diagnostics

// Strictness is how many of a review's findings text, Markdown and the
// terminal app list. It does not change what is found or recorded.
type Strictness uint8

const (
	// StrictnessStandard lists the findings of the two highest severities, or
	// the first lower ones when there are none of those.
	StrictnessStandard Strictness = iota
	// StrictnessSerious lists only the findings of the two highest severities.
	StrictnessSerious
	// StrictnessAll lists every finding.
	StrictnessAll
)

var strictnessNames = [...]string{"standard", "serious", "all"}

func (s Strictness) String() string {
	if int(s) < len(strictnessNames) {
		return strictnessNames[s]
	}
	return ""
}

// ParseStrictness reads a level name.
func ParseStrictness(value string) (Strictness, bool) {
	for level, name := range strictnessNames {
		if name == value {
			return Strictness(level), true
		}
	}
	return StrictnessStandard, false
}

// Next is the level after s, in the order standard, serious, all, and then
// standard again.
func (s Strictness) Next() Strictness {
	return Strictness((int(s) + 1) % len(strictnessNames))
}
