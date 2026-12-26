package main

import "net/http"

type Memory struct {
	Day   string `json:"day"`
	Count int    `json:"count"`
	Cover string `json:"cover"`
}

// Memories finds the same calendar day in earlier years, latest first.
func (a Account) Memories(today string) ([]Memory, error) {
	rows, err := a.db.Query(`SELECT substr(taken_at, 1, 10) AS day, count(*),
			(SELECT id FROM items cover WHERE cover.owner_id = items.owner_id AND cover.trashed = 0 AND cover.is_hidden = 0 AND cover.is_motion = 0
			AND substr(cover.taken_at, 1, 10) = substr(items.taken_at, 1, 10)
			ORDER BY cover.favorite DESC, cover.taken_at LIMIT 1)
		FROM items WHERE owner_id = ? AND trashed = 0 AND is_hidden = 0 AND is_motion = 0
			AND substr(taken_at, 6, 5) = substr(?, 6, 5) AND substr(taken_at, 1, 10) < ?
		GROUP BY day ORDER BY day DESC`, a.User.ID, today, today)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (m Memory, err error) {
		err = row.Scan(&m.Day, &m.Count, &m.Cover)
		return m, err
	})
}

func (a API) memories(w http.ResponseWriter, r *http.Request) {
	memories, err := me(r).Memories(r.FormValue("today"))
	respond(w, http.StatusOK, memories, err)
}

// WidgetPhoto is one to show on the Home Screen.
type WidgetPhoto struct {
	ID       string `json:"id"`
	Day      string `json:"day"`
	IsMemory bool   `json:"isMemory"` // from this day in an earlier year
}

const widgetPhotos = 4

// WidgetPhotos picks a few for today: memories first, and otherwise good ones from any time. They stay the same all day.
func (a Account) WidgetPhotos(today string) ([]WidgetPhoto, error) {
	rows, err := a.db.Query(`WITH shown AS (SELECT id, substr(taken_at, 1, 10) AS day, favorite,
			substr(taken_at, 6, 5) = substr(?, 6, 5) AS is_memory,
			row_number() OVER (PARTITION BY substr(taken_at, 1, 10) ORDER BY`+bestFirst+`, id) AS of_day
			FROM items WHERE owner_id = ? AND trashed = 0 AND is_hidden = 0 AND is_motion = 0 AND substr(taken_at, 1, 10) < date(?, '-30 days')`+worthShowing+`)
		SELECT id, day, is_memory FROM shown WHERE of_day = 1 OR is_memory AND of_day <= 2
		ORDER BY is_memory DESC, favorite DESC, (unicode(substr(id, 1 + strftime('%j', ?) % 40, 1)) * 31 + unicode(substr(id, 2 + strftime('%j', ?) % 40, 1))), id LIMIT ?`,
		today, a.User.ID, today, today, today, widgetPhotos)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (p WidgetPhoto, err error) {
		err = row.Scan(&p.ID, &p.Day, &p.IsMemory)
		return p, err
	})
}

func (a API) widgetPhotos(w http.ResponseWriter, r *http.Request) {
	photos, err := me(r).WidgetPhotos(r.FormValue("today"))
	respond(w, http.StatusOK, photos, err)
}
