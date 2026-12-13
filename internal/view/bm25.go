package view

import (
	"math"
	"strings"
	"unicode"
)

// foldAccents maps the Latin letters with diacritics to their base letter, so
// a query without accents finds the accented word and the other way around.
var foldAccents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "ā", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "ē", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ī", "i",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o", "ō", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ū", "u",
	"ñ", "n", "ç", "c", "ý", "y", "ÿ", "y", "ß", "ss",
)

var stopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a al algo como con cual cuales de del el en es esta este ese esa la las le lo los mas mi no o para por que se sin su sus un una uno y
the an and are as at be by can do does for from how i in is it its me my of on or that this to was what when where which who why with you your`) {
		stopWords[w] = true
	}
}

// stemLen is the prefix length that stands for a longer word, so "cancelacion"
// finds "cancelaciones" and "permit" finds "permits".
const stemLen = 5

// terms splits s into lower-case, accent-free words without stop words. A word
// longer than stemLen also yields its prefix, marked with a star.
func terms(s string) []string {
	s = foldAccents.Replace(strings.ToLower(s))
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if stopWords[w] {
			continue
		}
		out = append(out, w)
		if r := []rune(w); len(r) > stemLen && !isNumber(w) {
			out = append(out, string(r[:stemLen])+"*")
		}
	}
	return out
}

func isNumber(w string) bool {
	for _, r := range w {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// bm25 scores docs (already split into terms) against a query.
func bm25(docs [][]string, query []string) []float64 {
	const k1, b = 1.2, 0.75
	tf := make([]map[string]int, len(docs))
	df := map[string]int{}
	total := 0
	for i, d := range docs {
		tf[i] = map[string]int{}
		for _, t := range d {
			tf[i][t]++
		}
		for t := range tf[i] {
			df[t]++
		}
		total += len(d)
	}
	avg := float64(total) / float64(max(len(docs), 1))
	if avg == 0 {
		avg = 1
	}
	uniq := map[string]bool{}
	for _, t := range query {
		uniq[t] = true
	}
	scores := make([]float64, len(docs))
	n := float64(len(docs))
	for i, d := range docs {
		l := float64(max(len(d), 1))
		for t := range uniq {
			f := float64(tf[i][t])
			if f == 0 {
				continue
			}
			idf := math.Log(1 + (n-float64(df[t])+0.5)/(float64(df[t])+0.5))
			scores[i] += idf * f * (k1 + 1) / (f + k1*(1-b+b*l/avg))
		}
	}
	return scores
}
