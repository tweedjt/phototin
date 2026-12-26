package main

import (
	"cmp"
	"errors"
	"regexp"
	"strings"
	"time"
)

var views = map[string]string{
	"library":   "trashed = 0 AND is_hidden = 0",
	"favorites": "trashed = 0 AND is_hidden = 0 AND favorite = 1",
	"videos":    "trashed = 0 AND is_hidden = 0 AND mime LIKE 'video/%'",
	"hidden":    "trashed = 0 AND is_hidden = 1",
	"trash":     "trashed = 1",
}

var kinds = map[string]string{
	"photo": "mime LIKE 'image/%'",
	"video": "mime LIKE 'video/%'",
	"live":  "motion IS NOT NULL",
}

const searchable = `(name || ' ' || camera || ' ' || place)`

var (
	yearOrMonth = regexp.MustCompile(`^(19|20)\d\d(-\d\d)?$`)
	likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
)

// Filter picks assets. Empty fields match everything.
type Filter struct {
	View   string
	Album  int64
	Month  string
	Day    string
	Search string
	Box    *Box
	Person int64

	withHidden bool   // hidden photos in the trash show up too
	showing    string // photos of what is searched for, as JSON
}

// Box is an area of the map, including its edges.
type Box struct{ South, West, North, East float64 }

func (f Filter) where(userID int64) (string, []any) {
	conditions := []string{"is_motion = 0", views[f.View]}
	args := []any{}
	add := func(condition string, values ...any) {
		conditions = append(conditions, condition)
		args = append(args, values...)
	}

	if !f.withHidden || f.Album != 0 {
		add("is_hidden = 0")
	}
	if f.Album == 0 {
		add("owner_id = ?", userID)
	} else {
		add(`trashed = 0 AND id IN (SELECT asset_id FROM album_assets JOIN album_people USING (album_id)
			WHERE album_id = ? AND user_id = ?)`, f.Album, userID)
	}
	if f.Month != "" {
		add("substr(taken_at, 1, 7) = ?", f.Month)
	}
	if f.Day != "" {
		add("substr(taken_at, 1, 10) = ?", f.Day)
	}
	if f.Person != 0 {
		add("id IN (SELECT asset_id FROM faces WHERE person_id = ?)", f.Person)
	}
	if f.Box != nil {
		add("latitude BETWEEN ? AND ? AND longitude BETWEEN ? AND ?", f.Box.South, f.Box.North, f.Box.West, f.Box.East)
	}
	if words := strings.Fields(strings.ReplaceAll(f.Search, ",", " ")); len(words) > 0 {
		condition, values := matchWords(words, userID)
		add("("+condition+" OR id IN (SELECT value FROM json_each(?)))", append(values, cmp.Or(f.showing, "[]"))...)
	}
	return strings.Join(conditions, " AND "), args
}

func matchWords(words []string, userID int64) (string, []any) {
	conditions, args := []string{}, []any{}
	for _, word := range words {
		condition, values := matchWord(strings.ToLower(word), userID)
		conditions, args = append(conditions, condition), append(args, values...)
	}
	return "(" + strings.Join(conditions, " AND ") + ")", args
}

// matchWord finds one search word in the date, the kind of file, the people or any text.
func matchWord(word string, userID int64) (string, []any) {
	if yearOrMonth.MatchString(word) {
		return "taken_at LIKE ?", []any{word + "%"}
	}

	pattern := "%" + likeEscaper.Replace(word) + "%"
	condition := searchable + ` LIKE ? ESCAPE '\' OR id IN (SELECT asset_id FROM album_assets
		JOIN albums ON albums.id = album_id WHERE albums.name LIKE ? ESCAPE '\')
		OR id IN (SELECT asset_id FROM faces JOIN face_people ON face_people.id = person_id WHERE owner_id = ? AND name LIKE ? ESCAPE '\')`
	args := []any{pattern, pattern, userID, likeEscaper.Replace(word) + "%"}
	if len(word) > 2 {
		condition += ` OR id IN (SELECT asset_id FROM texts WHERE value LIKE ? ESCAPE '\')`
		args = append(args, pattern)
	}

	if kind := kinds[strings.TrimSuffix(word, "s")]; kind != "" {
		condition += " OR " + kind
	}
	if month := monthNumber(word); month != "" {
		condition += " OR substr(taken_at, 6, 2) = ?"
		args = append(args, month)
	}
	return "(" + condition + ")", args
}

func monthNumber(word string) string {
	for _, layout := range []string{"January", "Jan"} {
		if month, err := time.Parse(layout, word); err == nil {
			return month.Format("01")
		}
	}
	return ""
}

type Suggestion struct {
	Text  string `json:"text"`
	Count int    `json:"count"`
}

type Suggestions struct {
	Places  []Suggestion `json:"places"`
	Cameras []Suggestion `json:"cameras"`
}

func (a Account) Suggestions() (Suggestions, error) {
	places, placesErr := a.mostCommon("place")
	cameras, camerasErr := a.mostCommon("camera")
	return Suggestions{places, cameras}, errors.Join(placesErr, camerasErr)
}

func (a Account) mostCommon(column string) ([]Suggestion, error) {
	rows, err := a.db.Query(`SELECT `+column+`, count(*) FROM items
		WHERE owner_id = ? AND trashed = 0 AND is_hidden = 0 AND is_motion = 0 AND `+column+` != ''
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 12`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (found Suggestion, err error) {
		err = row.Scan(&found.Text, &found.Count)
		return found, err
	})
}
