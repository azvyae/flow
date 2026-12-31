package library

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// fold returns the form of s used to compare names: compatibility-decomposed,
// without diacritics, lower case, with typographic quotes and dashes made
// plain and white space collapsed. "Beyoncé", "BEYONCE" and "Beyonce\u0301"
// all fold to "beyonce".
func fold(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x7F || c < 0x20 || (c >= 'A' && c <= 'Z') || c == '`' || (c == ' ' && (i == 0 || i == len(s)-1 || s[i+1] == ' ')) {
			ascii = false
			break
		}
	}
	if ascii {
		return s // already folded: the common case for sort keys of plain titles
	}
	var b strings.Builder
	b.Grow(len(s))
	space := false
	write := func(r rune) {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			space = b.Len() > 0
			return
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	src := s
	if !isASCII(s) {
		src = norm.NFKD.String(s)
	}
	for _, r := range src {
		if isCombiningMark(r) {
			continue
		}
		r = unicode.ToLower(r)
		switch r {
		case 'ß':
			write('s')
			write('s')
		case 'æ':
			write('a')
			write('e')
		case 'œ':
			write('o')
			write('e')
		case 'þ':
			write('t')
			write('h')
		case 'ø':
			write('o')
		case 'đ', 'ð':
			write('d')
		case 'ł':
			write('l')
		case 'ı':
			write('i')
		case 'ħ':
			write('h')
		case 'ŧ':
			write('t')
		case 'ς':
			write('σ')
		case '’', '‘', 'ʼ', '′', '`', '´':
			write('\'')
		case '“', '”', '″':
			write('"')
		case '‐', '‑', '‒', '–', '—', '―', '−':
			write('-')
		default:
			write(r)
		}
	}
	return b.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// isCombiningMark reports the general-purpose combining marks: the accents
// that decomposition splits off Latin, Greek and Cyrillic letters. Marks that
// belong to other scripts (Arabic, Hebrew, Indic vowel signs) are kept: there
// they are part of the spelling, not decoration.
func isCombiningMark(r rune) bool {
	return (r >= 0x0300 && r <= 0x036F) || (r >= 0x1AB0 && r <= 0x1AFF) ||
		(r >= 0x1DC0 && r <= 0x1DFF) || (r >= 0x20D0 && r <= 0x20FF) || (r >= 0xFE20 && r <= 0xFE2F)
}

// sortKey returns the key lists are ordered by: folded, without a leading
// "the", "a" or "an", without leading punctuation, and with numbers padded so
// that "Track 2" comes before "Track 10".
func sortKey(s string) string {
	f := fold(s)
	// "...And Justice for All" sorts under A, "(What's the Story)" under W.
	trimmed := strings.TrimLeftFunc(f, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if trimmed != "" {
		f = trimmed
	}
	for _, article := range [...]string{"the ", "an ", "a "} {
		if rest, ok := strings.CutPrefix(f, article); ok && strings.TrimSpace(rest) != "" {
			f = strings.TrimSpace(rest)
			break
		}
	}
	if !strings.ContainsAny(f, "0123456789") {
		return f
	}
	const width = 6
	var b strings.Builder
	b.Grow(len(f) + width)
	for i := 0; i < len(f); {
		if f[i] < '0' || f[i] > '9' {
			b.WriteByte(f[i])
			i++
			continue
		}
		j := i
		for j < len(f) && f[j] >= '0' && f[j] <= '9' {
			j++
		}
		for n := j - i; n < width; n++ {
			b.WriteByte('0')
		}
		b.WriteString(f[i:j])
		i = j
	}
	return b.String()
}

// isWordRune reports the characters words are made of. The full-text index
// is told to use the same classes (see the tokenizer in schema.go).
func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || unicode.Is(unicode.Co, r)
}

// indexText returns the text stored in the full-text index: the folded words
// of s separated by single spaces. Splitting here, with the same rule the
// query uses, means a query and the text it should find always break at the
// same places, whatever tables the index tokenizer has.
func indexText(s string) string {
	return strings.Join(strings.FieldsFunc(fold(s), func(r rune) bool { return !isWordRune(r) }), " ")
}

// searchTokens splits a query into folded words, at most 12 of 48 bytes.
func searchTokens(text string) []string {
	const maxTokens, maxLen = 12, 48
	var out []string
	for _, w := range strings.FieldsFunc(fold(text), func(r rune) bool { return !isWordRune(r) }) {
		if len(w) > maxLen {
			w = strings.ToValidUTF8(w[:maxLen], "")
		}
		if w != "" {
			out = append(out, w)
		}
		if len(out) == maxTokens {
			break
		}
	}
	return out
}

// ftsQuery builds the full-text query for the tokens: every word must match
// as a prefix. columns restricts the match to those columns ("" = all).
func ftsQuery(tokens []string, columns string) string {
	if len(tokens) == 0 {
		return ""
	}
	var b strings.Builder
	if columns != "" {
		b.WriteString("{" + columns + "} : (")
	}
	for i, t := range tokens {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte('"')
		b.WriteString(strings.ReplaceAll(t, `"`, `""`))
		b.WriteString(`"*`)
	}
	if columns != "" {
		b.WriteByte(')')
	}
	return b.String()
}
