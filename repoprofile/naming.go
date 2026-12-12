package repoprofile

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/syntaxanalysis"
)

// Naming styles, in the order that breaks a tie between leading styles.
const (
	StyleSnake     = "snake_case"
	StyleCamel     = "camelCase"
	StylePascal    = "PascalCase"
	StyleScreaming = "SCREAMING_SNAKE_CASE"
	StyleKebab     = "kebab-case"
	StyleOther     = "other"
)

var namingStyles = []string{StyleSnake, StyleCamel, StylePascal, StyleScreaming, StyleKebab, StyleOther}

// kebabLanguages are the languages whose names may hold hyphens.
var kebabLanguages = map[syntaxanalysis.Language]bool{syntaxanalysis.LanguageHTML: true}

// nameStyles returns the styles a name is written in. A name of one word,
// such as "run" or "ID", fits more than one. Leading underscores, dollar
// and at signs, and trailing underscores, ?, ! and =, are not part of the
// style. A name in no style is other. ok is false for a name with nothing
// left once those are removed, such as "_".
func nameStyles(name string, kebab bool) (styles []string, ok bool) {
	core := strings.TrimRight(strings.TrimLeft(name, "_$@"), "_?!=")
	if core == "" {
		return nil, false
	}
	other := []string{StyleOther}
	first, _ := utf8.DecodeRuneInString(core)
	if !unicode.IsLetter(first) || strings.Contains(core, "__") || strings.Contains(core, "--") || strings.HasSuffix(core, "-") {
		return other, true
	}
	var upper, lower, underscore, hyphen bool
	for _, r := range core {
		switch {
		case r == '_':
			underscore = true
		case r == '-':
			hyphen = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case !unicode.IsDigit(r):
			return other, true
		}
	}
	if hyphen {
		if kebab && !underscore && !upper {
			return []string{StyleKebab}, true
		}
		return other, true
	}
	if !upper {
		styles = append(styles, StyleSnake)
	}
	if !underscore && unicode.IsLower(first) {
		styles = append(styles, StyleCamel)
	}
	if !underscore && unicode.IsUpper(first) {
		styles = append(styles, StylePascal)
	}
	if !lower {
		styles = append(styles, StyleScreaming)
	}
	if kebab && !upper && !underscore {
		styles = append(styles, StyleKebab)
	}
	if len(styles) == 0 {
		return other, true
	}
	return styles, true
}
