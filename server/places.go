package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/csv"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	kmPerDegree = 111.2
	maxPlaceKm  = 100
)

//go:embed places.tsv.gz
var placesFile []byte

type town struct {
	latitude, longitude float64
	label, folded       string
}

var towns = sync.OnceValue(loadTowns)

// placeName returns the nearest town, such as "Honolulu, Hawaii, United States",
// or nothing far from land. It never leaves this machine.
func placeName(latitude, longitude *float64) string {
	if latitude == nil || longitude == nil {
		return ""
	}
	nearest := slices.MinFunc(towns(), func(a, b town) int {
		return int(math.Copysign(1, a.distance(*latitude, *longitude)-b.distance(*latitude, *longitude)))
	})
	if nearest.distance(*latitude, *longitude) > maxPlaceKm {
		return ""
	}
	return nearest.label
}

// distance is in km. Treating the earth as flat is close enough between neighbours.
func (t town) distance(latitude, longitude float64) float64 {
	east := math.Remainder(t.longitude-longitude, 360) * math.Cos(latitude*math.Pi/180)
	return math.Hypot(t.latitude-latitude, east) * kmPerDegree
}

func loadTowns() []town {
	unzipped, err := gzip.NewReader(bytes.NewReader(placesFile))
	if err != nil {
		log.Fatal(err)
	}
	reader := csv.NewReader(unzipped)
	reader.Comma = '\t'
	reader.LazyQuotes = true
	rows, err := reader.ReadAll()
	if err != nil {
		log.Fatal(err)
	}

	loaded := make([]town, len(rows))
	for i, row := range rows {
		latitude, _ := strconv.ParseFloat(row[0], 64)
		longitude, _ := strconv.ParseFloat(row[1], 64)
		parts := slices.DeleteFunc(slices.Compact(row[2:]), func(part string) bool { return part == "" })
		label := strings.Join(parts, ", ")
		loaded[i] = town{latitude, longitude, label, strings.ToLower(label)}
	}
	return loaded
}

type Place struct {
	Label     string  `json:"label"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

const maxPlaces = 8

// findPlaces lists towns whose name starts with the search, largest first.
// Further words narrow it down, as in "portland maine".
func findPlaces(search string) []Place {
	words := strings.Fields(strings.ToLower(strings.ReplaceAll(search, ",", " ")))
	found := []Place{}
	if len(words) == 0 {
		return found
	}
	for _, town := range towns() {
		if len(found) == maxPlaces {
			break
		}
		if strings.HasPrefix(town.folded, words[0]) && containsAll(town.folded, words) {
			found = append(found, Place{town.label, town.latitude, town.longitude})
		}
	}
	return found
}

func containsAll(text string, words []string) bool {
	return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
}
