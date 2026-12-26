package main

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
)

const (
	recapMinimum    = 20 // photos, for a year worth looking back on
	recapHighlights = 9
	recapPeople     = 4
	recapPlaces     = 5
	farFromHome     = 100 // km
)

var yearPattern = regexp.MustCompile(`^(19|20)\d\d$`)

type RecapYear struct {
	Year  string `json:"year"`
	Count int    `json:"count"`
	Cover string `json:"cover"`
}

type RecapPlace struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type RecapDay struct {
	Day    string   `json:"day"`
	Count  int      `json:"count"`
	Photos []string `json:"photos"`
}

type Farthest struct {
	Place      string  `json:"place"`
	Kilometers float64 `json:"kilometers"`
	Photo      string  `json:"photo"`
}

// Recap is a year in numbers and pictures.
type Recap struct {
	Year       string       `json:"year"`
	Name       string       `json:"name"`
	Photos     int          `json:"photos"`
	Videos     int          `json:"videos"`
	Seconds    float64      `json:"seconds"` // of video
	Months     [12]int      `json:"months"`
	Days       int          `json:"days"` // with at least one photo
	BusiestDay RecapDay     `json:"busiestDay"`
	Places     []RecapPlace `json:"places"`
	PlaceCount int          `json:"placeCount"`
	Countries  int          `json:"countries"`
	Farthest   *Farthest    `json:"farthest"`
	People     []FacePerson `json:"people"`
	Highlights []string     `json:"highlights"`
}

const (
	ofYear = ` FROM items WHERE owner_id = ? AND trashed = 0 AND is_hidden = 0 AND is_motion = 0 AND substr(taken_at, 1, 4) = ?`

	// Pictures from a camera, without much text: no screenshots, receipts or documents.
	worthShowing = ` AND mime LIKE 'image/%' AND camera != ''
		AND length(COALESCE((SELECT value FROM texts WHERE asset_id = items.id), '')) < 60`

	// Favorites first, then photos with a few people, then the rest.
	bestFirst = ` favorite DESC, (SELECT count(*) FROM faces JOIN face_people ON face_people.id = person_id
		WHERE asset_id = items.id AND name != '') BETWEEN 1 AND 6 DESC, latitude IS NULL`
)

func (a Account) RecapYears() ([]RecapYear, error) {
	rows, err := a.db.Query(`SELECT substr(taken_at, 1, 4) AS year, count(*) AS photos,
			COALESCE((SELECT id FROM items cover WHERE cover.owner_id = items.owner_id AND cover.trashed = 0 AND cover.is_hidden = 0 AND cover.is_motion = 0
			AND cover.mime LIKE 'image/%' AND cover.camera != '' AND substr(cover.taken_at, 1, 4) = substr(items.taken_at, 1, 4)
			ORDER BY cover.favorite DESC, cover.taken_at DESC LIMIT 1), '')
		FROM items WHERE owner_id = ? AND trashed = 0 AND is_hidden = 0 AND is_motion = 0 GROUP BY year HAVING photos >= ? ORDER BY year DESC`, a.User.ID, recapMinimum)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (y RecapYear, err error) {
		err = row.Scan(&y.Year, &y.Count, &y.Cover)
		return y, err
	})
}

func (a Account) Recap(year string) (Recap, error) {
	recap := Recap{Year: year, Name: a.User.Name}
	if !yearPattern.MatchString(year) {
		return recap, ErrNotFound
	}
	err := errors.Join(
		a.countYear(&recap),
		a.busiestDay(&recap),
		a.placesOf(&recap),
		a.peopleOf(&recap),
		a.highlightsOf(&recap),
	)
	if err == nil && recap.Photos+recap.Videos < recapMinimum {
		err = ErrNotFound
	}
	return recap, err
}

func (a Account) countYear(recap *Recap) error {
	err := a.db.QueryRow(`SELECT count(*) FILTER (WHERE mime LIKE 'image/%'), count(*) FILTER (WHERE mime LIKE 'video/%'),
		COALESCE(sum(duration) FILTER (WHERE mime LIKE 'video/%'), 0), count(DISTINCT substr(taken_at, 1, 10))`+ofYear, a.User.ID, recap.Year).
		Scan(&recap.Photos, &recap.Videos, &recap.Seconds, &recap.Days)
	if err != nil {
		return err
	}
	rows, err := a.db.Query(`SELECT CAST(substr(taken_at, 6, 2) AS INTEGER), count(*)`+ofYear+` GROUP BY 1`, a.User.ID, recap.Year)
	if err != nil {
		return err
	}
	_, err = collect(rows, func(row scanner) (month int, err error) {
		var count int
		err = row.Scan(&month, &count)
		if month >= 1 && month <= 12 {
			recap.Months[month-1] = count
		}
		return month, err
	})
	return err
}

func (a Account) busiestDay(recap *Recap) error {
	err := a.db.QueryRow(`SELECT COALESCE(max(day), ''), COALESCE(max(photos), 0) FROM (SELECT substr(taken_at, 1, 10) AS day, count(*) AS photos`+ofYear+`
		GROUP BY day ORDER BY photos DESC, day DESC LIMIT 1)`, a.User.ID, recap.Year).Scan(&recap.BusiestDay.Day, &recap.BusiestDay.Count)
	if err != nil {
		return err
	}
	recap.BusiestDay.Photos, err = a.ids(`SELECT id`+ofYear+worthShowing+` AND substr(taken_at, 1, 10) = ? ORDER BY`+bestFirst+`, id LIMIT 3`,
		a.User.ID, recap.Year, recap.BusiestDay.Day)
	return err
}

func (a Account) ids(query string, args ...any) ([]string, error) {
	rows, err := a.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (id string, err error) { return id, row.Scan(&id) })
}

// spot is a place with how often it was in photos, and one of them.
type spot struct {
	label, photo        string
	latitude, longitude float64
	count               int
}

func (a Account) placesOf(recap *Recap) error {
	rows, err := a.db.Query(`SELECT place, avg(latitude), avg(longitude), count(*), min(id)`+ofYear+` AND place != '' AND latitude IS NOT NULL
		GROUP BY place ORDER BY count(*) DESC, place`, a.User.ID, recap.Year)
	if err != nil {
		return err
	}
	spots, err := collect(rows, func(row scanner) (s spot, err error) {
		err = row.Scan(&s.label, &s.latitude, &s.longitude, &s.count, &s.photo)
		return s, err
	})
	if err != nil {
		return err
	}
	recap.Places, recap.PlaceCount = []RecapPlace{}, len(spots)
	countries := map[string]bool{}
	for i, spot := range spots {
		name, _, _ := strings.Cut(spot.label, ", ")
		countries[spot.label[strings.LastIndex(spot.label, ", ")+1:]] = true
		if i < recapPlaces {
			recap.Places = append(recap.Places, RecapPlace{name, spot.count})
		}
	}
	recap.Countries = len(countries)
	return a.farthest(recap, spots)
}

// farthest compares every place with where most photos were taken, which is usually home.
func (a Account) farthest(recap *Recap, spots []spot) error {
	if len(spots) < 2 {
		return nil
	}
	home, best := spots[0], spots[0]
	for _, spot := range spots[1:] {
		if kilometers(home, spot) > kilometers(home, best) {
			best = spot
		}
	}
	if kilometers(home, best) < farFromHome {
		return nil
	}
	photos, err := a.ids(`SELECT id`+ofYear+worthShowing+` AND place = ? ORDER BY`+bestFirst+`, id LIMIT 1`, a.User.ID, recap.Year, best.label)
	recap.Farthest = &Farthest{Place: best.label, Kilometers: math.Round(kilometers(home, best))}
	if len(photos) > 0 {
		recap.Farthest.Photo = photos[0]
	}
	return err
}

// kilometers follows the curve of the earth, since these can be far apart.
func kilometers(a, b spot) float64 {
	const radius, rad = 6371, math.Pi / 180
	sinLatitude := math.Sin((b.latitude - a.latitude) * rad / 2)
	sinLongitude := math.Sin((b.longitude - a.longitude) * rad / 2)
	h := sinLatitude*sinLatitude + math.Cos(a.latitude*rad)*math.Cos(b.latitude*rad)*sinLongitude*sinLongitude
	return 2 * radius * math.Asin(math.Min(1, math.Sqrt(h)))
}

// peopleOf only has those with a name, and not the hidden ones.
func (a Account) peopleOf(recap *Recap) error {
	rows, err := a.db.Query(`SELECT face_people.id, face_people.name, count(DISTINCT asset_id) AS photos FROM face_people JOIN faces ON person_id = face_people.id
		WHERE face_people.owner_id = ? AND face_people.name != '' AND NOT hidden AND asset_id IN (SELECT id`+ofYear+`)
		GROUP BY 1 ORDER BY photos DESC, face_people.id LIMIT ?`, a.User.ID, a.User.ID, recap.Year, recapPeople)
	if err != nil {
		return err
	}
	recap.People, err = collect(rows, func(row scanner) (p FacePerson, err error) {
		err = row.Scan(&p.ID, &p.Name, &p.Count)
		return p, err
	})
	return err
}

// highlightsOf takes the best photo of a day, and goes round the months so that the whole year is in it.
func (a Account) highlightsOf(recap *Recap) (err error) {
	recap.Highlights, err = a.ids(`WITH best AS (SELECT id, taken_at, favorite,
			row_number() OVER (PARTITION BY substr(taken_at, 1, 10) ORDER BY`+bestFirst+`, id) AS of_day`+ofYear+worthShowing+`),
		rounds AS (SELECT id, taken_at, row_number() OVER (PARTITION BY substr(taken_at, 1, 7) ORDER BY favorite DESC, substr(id, 1, 8)) AS round FROM best WHERE of_day = 1),
		chosen AS (SELECT id, taken_at FROM rounds ORDER BY round, substr(id, 1, 8) LIMIT ?)
		SELECT id FROM chosen ORDER BY taken_at`, a.User.ID, recap.Year, recapHighlights)
	return err
}

func (a API) recapYears(w http.ResponseWriter, r *http.Request) {
	years, err := me(r).RecapYears()
	respond(w, http.StatusOK, years, err)
}

func (a API) recap(w http.ResponseWriter, r *http.Request) {
	recap, err := me(r).Recap(r.PathValue("year"))
	if err != nil && !errors.Is(err, ErrNotFound) {
		err = fmt.Errorf("recap of %s: %w", r.PathValue("year"), err)
	}
	respond(w, http.StatusOK, recap, err)
}
