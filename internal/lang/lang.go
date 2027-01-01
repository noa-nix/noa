// Package lang holds what noa says on the screen in the languages it knows.
// The English text is the key, so the code stays readable; a text without a
// translation stays English.
package lang

import (
	"fmt"
	"maps"
	"strings"
)

// Language is one that noa can speak.
type Language struct {
	Code string // as in a locale, such as de
	Name string // in English, for the AI
	text map[string]string
}

var (
	English = &Language{Code: "en", Name: "English"}
	German  = &Language{Code: "de", Name: "German (address the user as du)", text: merged(deScreen, deCommands, deInternal)}

	current = English
)

// merged joins the catalogs of the parts of noa. The same text must not get
// two translations; the test sees that.
func merged(parts ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, p := range parts {
		maps.Copy(out, p)
	}
	return out
}

// Pick chooses the language from a setting ("de", "en" or empty) or else
// from the locale, as the environment variables give it.
func Pick(setting string, getenv func(string) string) (*Language, error) {
	if setting != "" {
		for _, l := range []*Language{English, German} {
			if l.Code == setting {
				return l, nil
			}
		}
		return English, fmt.Errorf("noa does not know the language %q; it knows en and de", setting)
	}
	// The same order as gettext
	for _, name := range []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		v := getenv(name)
		if name == "LANGUAGE" {
			v, _, _ = strings.Cut(v, ":")
		}
		if v == "" || v == "C" || v == "POSIX" || strings.HasPrefix(v, "C.") {
			continue
		}
		if strings.HasPrefix(v, "de") {
			return German, nil
		}
		return English, nil
	}
	return English, nil
}

// Use makes l the language of everything noa says from now on.
func Use(l *Language) { current = l }

// Current is the language in use.
func Current() *Language { return current }

// T translates a text.
func T(s string) string {
	if t, ok := current.text[s]; ok {
		return t
	}
	return s
}

// N marks a text that is translated later with T, where it is shown.
func N(s string) string { return s }

// F translates a format and fills it in like fmt.Sprintf.
func F(format string, args ...any) string {
	return fmt.Sprintf(T(format), args...)
}

// Has reports whether a text has a translation into l.
func (l *Language) Has(s string) bool {
	_, ok := l.text[s]
	return ok || l == English
}
