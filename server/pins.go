package main

type Pin struct {
	ID        string  `json:"id"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Place     string  `json:"place"`
}

// Pins returns everything with a location, newest first.
func (a Account) Pins() ([]Pin, error) {
	rows, err := a.db.Query(`SELECT id, latitude, longitude, place FROM items
		WHERE owner_id = ? AND trashed = 0 AND is_hidden = 0 AND is_motion = 0 AND latitude IS NOT NULL AND longitude IS NOT NULL
		ORDER BY taken_at DESC`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (p Pin, err error) {
		err = row.Scan(&p.ID, &p.Latitude, &p.Longitude, &p.Place)
		return p, err
	})
}
