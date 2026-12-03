package services

import (
	"errors"
	"strings"
	"unicode"
)

// ErrObjectionableContent is text the filter refused: slurs, sexual or
// abusive language. Handlers answer 422 with ObjectionableContentMessage.
var ErrObjectionableContent = errors.New("objectionable content")

// ObjectionableContentMessage is what the person who typed it is told.
const ObjectionableContentMessage = "Please remove offensive language and try again."

// blockedWords match a whole word after normalising (see normaliseForFilter).
// They are words with no innocent everyday meaning, so a gift message about
// "Scunthorpe" or a "cocktail" still goes through.
var blockedWords = map[string]bool{
	"arsehole": true, "asshole": true, "assholes": true, "bastard": true, "bastards": true,
	"bitch": true, "bitches": true, "bollocks": true, "bullshit": true,
	"cunt": true, "cunts": true, "dickhead": true, "faggot": true, "faggots": true,
	"fck": true, "fcking": true, "fking": true, "fuk": true, "fuking": true,
	"gook": true, "gooks": true, "kike": true, "kikes": true,
	"motherfucker": true, "motherfuckers": true, "nigga": true, "niggas": true,
	"nigger": true, "niggers": true, "paki": true, "pakis": true,
	"porn": true, "porno": true, "pussy": true, "rape": true, "raped": true, "rapist": true,
	"retard": true, "retards": true, "shit": true, "shits": true, "shitty": true,
	"slut": true, "sluts": true, "tranny": true,
	"twat": true, "twats": true, "wank": true, "wanker": true, "wankers": true,
	"wetback": true, "whore": true, "whores": true,
	// Sinhala and Tamil abuse as it is usually typed in English letters.
	"hutta": true, "huththa": true, "huttha": true, "pakaya": true,
	"ponnaya": true, "wesi": true, "wesige": true, "kariya": true,
	"pundai": true, "thevidiya": true,
}

// blockedStems match the start of a word, for words that are offensive in
// every form ("fucking", "fucked", "fuckwit").
var blockedStems = []string{"fuck", "cunt", "motherf", "shithead", "whore"}

// leetDigits undoes digit and symbol swaps used to slip past a filter
// ("sh1t", "@ss"). leetMarks also reads "!" and "|" as "i" ("sh!t"); that
// variant is checked separately, because "shit!" must still read as "shit".
var (
	leetDigits = strings.NewReplacer(
		"0", "o", "1", "i", "3", "e", "4", "a", "5", "s", "7", "t", "8", "b",
		"@", "a", "$", "s", "€", "e",
	)
	leetMarks = strings.NewReplacer("!", "i", "|", "i")
)

// normaliseForFilter lower-cases text, applies a letter-swap replacer, and
// squeezes letters repeated three or more times ("fuuuuck") down to two.
func normaliseForFilter(text string, swaps ...*strings.Replacer) string {
	lower := strings.ToLower(text)
	for _, r := range swaps {
		lower = r.Replace(lower)
	}
	var b strings.Builder
	var last rune
	run := 0
	for _, r := range lower {
		if r == last {
			run++
		} else {
			run = 1
			last = r
		}
		if run > 2 && unicode.IsLetter(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// words splits normalised text into runs of letters.
func words(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) })
}

// squeezeSpelledOut joins letters written one at a time with separators,
// such as "f u c k" or "f.u.c.k", into one word.
func squeezeSpelledOut(tokens []string) []string {
	out := make([]string, 0, len(tokens))
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			out = append(out, run.String())
			run.Reset()
		}
	}
	for _, t := range tokens {
		if len([]rune(t)) == 1 {
			run.WriteString(t)
			continue
		}
		flush()
		out = append(out, t)
	}
	flush()
	return out
}

func matchesBlocked(word string) bool {
	if blockedWords[word] {
		return true
	}
	for _, stem := range blockedStems {
		if strings.HasPrefix(word, stem) {
			return true
		}
	}
	// "fuuck" squeezes to "fuuck"; drop doubled letters for one more try.
	if dedup := dedupeLetters(word); dedup != word {
		if blockedWords[dedup] {
			return true
		}
		for _, stem := range blockedStems {
			if strings.HasPrefix(dedup, stem) {
				return true
			}
		}
	}
	return false
}

func dedupeLetters(word string) string {
	var b strings.Builder
	var last rune
	for _, r := range word {
		if r != last {
			b.WriteRune(r)
		}
		last = r
	}
	return b.String()
}

// ContainsObjectionable reports whether text uses a blocked word.
func ContainsObjectionable(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	for _, variant := range []string{
		normaliseForFilter(text, leetDigits),
		normaliseForFilter(text, leetDigits, leetMarks),
	} {
		tokens := words(variant)
		for _, w := range tokens {
			if matchesBlocked(w) {
				return true
			}
		}
		for _, w := range squeezeSpelledOut(tokens) {
			if matchesBlocked(w) {
				return true
			}
		}
	}
	return false
}

// checkText returns ErrObjectionableContent when any of the texts uses a
// blocked word. Nil and empty texts pass.
func checkText(texts ...*string) error {
	for _, t := range texts {
		if t != nil && ContainsObjectionable(*t) {
			return ErrObjectionableContent
		}
	}
	return nil
}
