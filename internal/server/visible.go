package server

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Visible is s with each character a reader cannot see written as a \uXXXX escape, as JSON writes it, but
// for the characters in keep, such as the newlines that lay out indented JSON.
//
// Customers, and whoever names resources in a connected account, write the names an answer carries. A
// character with no width can spell text a model reads and no person sees, or reorder what a terminal
// shows. Several scripts and emoji spell with such characters too, so one stands where its script or
// its emoji uses it, and never two in a row, which is how text is hidden behind one that is shown.
func Visible(s, keep string) string {
	if !strings.ContainsFunc(s, unseen) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	runes := []rune(s)
	var seen shown
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if !unseen(r) {
			seen.show(r)
			b.WriteRune(r)
			continue
		}
		if strings.ContainsRune(keep, r) {
			seen = shown{}
			b.WriteRune(r)
			continue
		}
		if r >= tagSpace && seen.last == blackFlag {
			if n := regionTags(runes[i:]); n > 0 {
				b.WriteString(string(runes[i : i+n]))
				i += n - 1
				seen.last = 0
				continue
			}
		}
		next := rune(0)
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		if seen.spells(r, next) {
			b.WriteRune(r)
		} else {
			escapeRune(&b, r)
		}
		seen.mark(r)
	}
	return b.String()
}

const (
	zeroWidthSpace     = '\u200b'
	zeroWidthNonJoiner = '\u200c'
	zeroWidthJoiner    = '\u200d'
	leftToRightMark    = '\u200e'
	rightToLeftMark    = '\u200f'
	arabicLetterMark   = '\u061c'
	emojiVariation     = '\ufe0f'
	blackFlag          = '\U0001F3F4'
	tagSpace           = '\U000E0020'
)

// unseen reports whether r has no glyph of its own: a control or format character, or one Unicode tells
// a renderer to show nothing for. The signs that enclose digits and the hieroglyphs' joiners are format
// characters that do show.
func unseen(r rune) bool {
	if r < unicode.MaxASCII {
		return r < ' '
	}
	switch {
	case unicode.IsControl(r), unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
		return true
	case unicode.Is(unicode.Cf, r):
		return !unicode.Is(unicode.Prepended_Concatenation_Mark, r) && !unicode.Is(unicode.Egyptian_Hieroglyphs, r)
	}
	return false
}

// shown is what a reader has seen of a text so far.
type shown struct {
	last        rune // the character right before, or 0 when it was an unseen one
	base        rune // the last one that is no accent or vowel mark
	emoji       bool // base is a symbol, whatever variation it was given
	rightToLeft bool // the text holds a letter written from right to left
}

func (s *shown) show(r rune) {
	if r == '"' { // where one name of an answer ends and another starts
		*s = shown{}
	}
	s.last = r
	if !unicode.Is(unicode.M, r) {
		s.base, s.emoji = r, symbol(r)
	}
	s.rightToLeft = s.rightToLeft || unicode.In(r, rightToLeftScripts...)
}

// mark notes an unseen character. A variation leaves the emoji it varies one that a joiner can follow.
func (s *shown) mark(r rune) {
	s.emoji = s.emoji && r == emojiVariation && s.last != 0
	s.last = 0
}

// spells reports whether r, an unseen character before next, is part of how what stands before it is
// written.
func (s *shown) spells(r, next rune) bool {
	if r == zeroWidthJoiner && s.emoji {
		return symbol(next)
	}
	if s.last == 0 {
		return false
	}
	switch {
	case r == zeroWidthJoiner, r == zeroWidthNonJoiner:
		return joins(s.base) || joins(next)
	case r == zeroWidthSpace:
		return unicode.In(s.base, unspacedScripts...)
	case r == leftToRightMark, r == rightToLeftMark, r == arabicLetterMark:
		return s.rightToLeft
	case unicode.Is(unicode.Mongolian, r):
		return unicode.Is(unicode.Mongolian, s.base)
	case unicode.Is(unicode.Variation_Selector, r) && r > emojiVariation:
		return unicode.Is(unicode.Han, s.last)
	case unicode.Is(unicode.Variation_Selector, r):
		return s.last != ' ' && !unicode.In(s.last, unvariedScripts...)
	}
	return false
}

func symbol(r rune) bool {
	return r > unicode.MaxASCII && unicode.In(r, unicode.So, unicode.Sm, unicode.Sk)
}

// joins reports whether r is of a script whose letters join or stack. A joiner stands beside one: Persian
// puts it between a Latin word or a digit and its own ending too.
func joins(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsDigit(r)) && !unicode.In(r, unjoinedScripts...)
}

var (
	// unjoinedScripts are those whose letters neither join nor stack, so that a joiner in one only hides.
	unjoinedScripts = []*unicode.RangeTable{unicode.Common, unicode.Latin, unicode.Greek, unicode.Cyrillic, unicode.Armenian, unicode.Georgian,
		unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo, unicode.Hangul}
	// unspacedScripts write no space between words, and mark where a line may break instead.
	unspacedScripts = []*unicode.RangeTable{unicode.Khmer, unicode.Lao, unicode.Myanmar, unicode.Thai}
	unvariedScripts = []*unicode.RangeTable{unicode.Latin, unicode.Greek, unicode.Cyrillic}

	rightToLeftScripts = []*unicode.RangeTable{unicode.Arabic, unicode.Hebrew, unicode.Syriac, unicode.Thaana, unicode.Nko,
		unicode.Adlam, unicode.Hanifi_Rohingya, unicode.Mandaic, unicode.Samaritan}
)

// regions are what the flags of England, Scotland and Wales spell in tag characters behind a black flag.
// They are the only ones Unicode recommends, and any other word there is text nobody sees.
var regions = [][]rune{tagged("gbeng"), tagged("gbsct"), tagged("gbwls")}

func tagged(word string) []rune {
	tags := make([]rune, 0, len(word)+1)
	for _, letter := range word {
		tags = append(tags, tagSpace-' '+letter)
	}
	return append(tags, '\U000E007F')
}

// regionTags is how many of runes, from the first, are the tags of one of regions.
func regionTags(runes []rune) int {
	for _, region := range regions {
		if len(runes) >= len(region) && slices.Equal(runes[:len(region)], region) {
			return len(region)
		}
	}
	return 0
}

// escapeRune writes r as JSON does: a character past U+FFFF is a pair, as four digits hold no more.
func escapeRune(b *strings.Builder, r rune) {
	if high, low := utf16.EncodeRune(r); high != unicode.ReplacementChar {
		fmt.Fprintf(b, `\u%04x\u%04x`, high, low)
		return
	}
	fmt.Fprintf(b, `\u%04x`, r)
}
