package core

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

type Language string

const (
	English Language = "en"
	Chinese Language = "zh"
)

func (lang Language) Text(zh, en string) string {
	if lang == Chinese {
		return zh
	}
	return en
}

// Copy holds both versions when a message is defined before its audience is known.
func Copy(zh, en string) Bilingual { return Bilingual{zh, en} }

type Bilingual struct {
	zh, en string
}

func (b Bilingual) Text(lang Language) string { return lang.Text(b.zh, b.en) }
func (b Bilingual) Error() string             { return b.en }

func (b Bilingual) Format(args ...any) Bilingual {
	return Copy(fmt.Sprintf(b.zh, args...), fmt.Sprintf(b.en, args...))
}

type languageKey struct{}

// RequestLanguage gives an explicit body or query choice priority over the
// first language tag sent by the client.
func RequestLanguage(r *http.Request, bodyLang ...string) Language {
	for _, lang := range bodyLang {
		if choice := parseLanguageTag(lang); choice != "" {
			return choice
		}
	}
	if lang, ok := r.Context().Value(languageKey{}).(Language); ok {
		return lang
	}
	if lang := parseLanguageTag(r.URL.Query().Get("lang")); lang != "" {
		return lang
	}
	for _, value := range r.Header.Values("Accept-Language") {
		for tag := range strings.SplitSeq(value, ",") {
			tag, _, _ = strings.Cut(tag, ";")
			if strings.TrimSpace(tag) != "" {
				return LanguageForTag(tag)
			}
		}
	}
	return English
}

func LanguageForTag(tag string) Language {
	if lang := parseLanguageTag(tag); lang != "" {
		return lang
	}
	return English
}

func parseLanguageTag(tag string) Language {
	primary, suffix, hasSuffix := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
	lang := Language(primary)
	if lang != English && lang != Chinese {
		return ""
	}
	if hasSuffix {
		for part := range strings.SplitSeq(suffix, "-") {
			if len(part) == 0 || len(part) > 8 || strings.ContainsFunc(part, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
			}) {
				return ""
			}
		}
	}
	return lang
}

// WithRequestLanguage carries the negotiated language past request decoding.
func WithRequestLanguage(r *http.Request, bodyLang string) *http.Request {
	return r.WithContext(WithLanguage(r.Context(), RequestLanguage(r, bodyLang)))
}

func ErrorText(lang Language, err error) string {
	if local, ok := err.(interface{ Text(Language) string }); ok {
		return local.Text(lang)
	}
	return err.Error()
}

// ContextLanguage reads the language carried from a request, or English for background work.
func ContextLanguage(ctx context.Context) Language {
	if lang, ok := ctx.Value(languageKey{}).(Language); ok {
		return lang
	}
	return English
}

// ValidLanguage accepts an omitted value or a supported language tag.
func ValidLanguage(lang string) bool {
	return lang == "" || parseLanguageTag(lang) != ""
}

func WithLanguage(ctx context.Context, lang Language) context.Context {
	return context.WithValue(ctx, languageKey{}, lang)
}
