package main

import (
	"slices"
	"strings"
)

// verbsElsewhere are verbs other command lines use for one of this one's.
var verbsElsewhere = map[string]string{"ls": "list"}

// meant is the command, or the noun with its verbs, a mistyped command line stands for, or "" when it is
// close to none or to several.
func meant(commands []*command, args []string) string {
	if slices.Contains([]string{"-v", "-V"}, args[0]) {
		return wordVersion
	}
	names := []string{wordHelp, wordVersion}
	for _, own := range ownCommands {
		names = append(names, own.name)
	}
	for _, cmd := range commands {
		names = append(names, cmd.name)
	}
	var nouns, words []string // the first words, and the commands of one word
	for _, name := range names {
		noun, _, two := strings.Cut(name, " ")
		if !two {
			words = append(words, name)
		} else if !slices.Contains(nouns, noun) {
			nouns = append(nouns, noun)
		}
	}
	noun := closest(nouns, args[0])
	if noun == "" {
		return misspelled(words, args[0])
	}
	if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		var verbs []string
		for _, name := range names {
			if verb, ofNoun := strings.CutPrefix(name, noun+" "); ofNoun {
				verbs = append(verbs, verb)
			}
		}
		verb := args[1]
		if usual, known := verbsElsewhere[verb]; known {
			verb = usual
		}
		if !slices.Contains(verbs, verb) {
			verb = misspelled(verbs, verb)
		}
		if verb != "" {
			return noun + " " + verb
		}
	}
	if noun == args[0] {
		return ""
	}
	return noun
}

// closest is the noun word stands for: itself, in the singular or the plural, the noun that ends in it, as
// cost-report ends in report, the one that starts with it, or the one it misspells.
func closest(nouns []string, word string) string {
	if slices.Contains(nouns, word) {
		return word
	}
	one := singular(word)
	for _, fits := range []func(noun string) bool{
		func(noun string) bool { return singular(noun) == one },
		func(noun string) bool { return strings.HasSuffix(noun, "-"+one) },
		func(noun string) bool { return strings.HasPrefix(noun, word+"-") || strings.HasPrefix(noun, one+"-") },
	} {
		if noun := only(nouns, fits); noun != "" {
			return noun
		}
	}
	return misspelled(nouns, word)
}

func singular(word string) string { return strings.TrimSuffix(word, "s") }

// misspelled is the one name that is one slip away from word, or two when word is long enough that two
// leave most of it, or "".
func misspelled(names []string, word string) string {
	for slips := 1; slips <= min(2, len(word)/3); slips++ {
		if name := only(names, func(name string) bool { return distance(name, word) <= slips }); name != "" {
			return name
		}
	}
	return ""
}

// only is the one name that fits, or "": a guess between several is no help.
func only(names []string, fits func(string) bool) string {
	found := ""
	for _, name := range names {
		if !fits(name) {
			continue
		}
		if found != "" {
			return ""
		}
		found = name
	}
	return found
}

// distance counts the letters to add, drop, replace or swap with their neighbour to turn a into b.
func distance(a, b string) int {
	rows := make([][]int, len(a)+1)
	for i := range rows {
		rows[i] = make([]int, len(b)+1)
		rows[i][0] = i
	}
	for j := range rows[0] {
		rows[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			replaced := rows[i-1][j-1]
			if a[i-1] != b[j-1] {
				replaced++
			}
			rows[i][j] = min(rows[i-1][j]+1, rows[i][j-1]+1, replaced)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				rows[i][j] = min(rows[i][j], rows[i-2][j-2]+1)
			}
		}
	}
	return rows[len(a)][len(b)]
}
