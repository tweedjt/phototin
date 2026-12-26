package main

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strings"
	"sync"
)

const (
	firstToken = 49406
	lastToken  = 49407
	maxTokens  = 77
)

var wordPattern = regexp.MustCompile(`'s|'t|'re|'ve|'m|'ll|'d|\p{L}+|\p{N}|[^\s\p{L}\p{N}]+`)

// vocabulary turns text into the numbers that the text model knows. It joins letters into
// ever longer pieces, in the order the model learned them.
type vocabulary struct {
	numbers map[string]int64
	order   map[[2]string]int
	letters [256]string
}

var loadVocabulary = sync.OnceValues(func() (*vocabulary, error) {
	data, err := os.ReadFile(modelFile("vocab.json"))
	if err != nil {
		return nil, err
	}
	v := &vocabulary{order: map[[2]string]int{}}
	if err := json.Unmarshal(data, &v.numbers); err != nil {
		return nil, err
	}
	merges, err := os.ReadFile(modelFile("merges.txt"))
	if err != nil {
		return nil, err
	}
	for i, line := range strings.Split(string(merges), "\n")[1:] {
		if first, second, isPair := strings.Cut(line, " "); isPair {
			v.order[[2]string{first, second}] = i
		}
	}
	// Bytes that cannot be printed got a letter of their own.
	extra := rune(256)
	for b := range 256 {
		isPrintable := b >= 33 && b <= 126 || b >= 161 && b <= 172 || b >= 174
		if isPrintable {
			v.letters[b] = string(rune(b))
			continue
		}
		v.letters[b] = string(extra)
		extra++
	}
	return v, nil
})

func (v *vocabulary) tokens(text string) []int64 {
	tokens := []int64{firstToken}
	for _, word := range wordPattern.FindAllString(strings.ToLower(text), -1) {
		for _, piece := range v.pieces(word) {
			if number, isKnown := v.numbers[piece]; isKnown {
				tokens = append(tokens, number)
			}
		}
	}
	return append(tokens[:min(len(tokens), maxTokens-1)], lastToken)
}

func (v *vocabulary) pieces(word string) []string {
	var pieces []string
	for _, b := range []byte(word) {
		pieces = append(pieces, v.letters[b])
	}
	pieces[len(pieces)-1] += "</w>"
	for {
		best, at := math.MaxInt, 0
		for i := range len(pieces) - 1 {
			if order, isKnown := v.order[[2]string{pieces[i], pieces[i+1]}]; isKnown && order < best {
				best, at = order, i
			}
		}
		if best == math.MaxInt {
			return pieces
		}
		pieces[at] += pieces[at+1]
		pieces = append(pieces[:at+1], pieces[at+2:]...)
	}
}
