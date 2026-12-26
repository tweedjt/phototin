package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
)

const (
	surelySame = 0.36 // two groups this alike on average are one person
	maybeSame  = 0.26 // and these are worth asking about
	joinEvery  = 100  // photos
)

// faceGroup is everything about one person that tells whether another group is the same one.
type faceGroup struct {
	FacePerson
	middle []float32
	photos map[string]bool
}

type pair struct{ one, other int64 }

func (l *Library) allGroups(ownerID int64) (map[int64]*faceGroup, error) {
	rows, err := l.db.Query(`SELECT person_id, name, hidden, asset_id, value FROM faces JOIN face_people ON face_people.id = person_id
		WHERE owner_id = ?`, ownerID)
	if err != nil {
		return nil, err
	}
	groups := map[int64]*faceGroup{}
	_, err = collect(rows, func(row scanner) (person FacePerson, err error) {
		var asset string
		var value []byte
		if err := row.Scan(&person.ID, &person.Name, &person.Hidden, &asset, &value); err != nil {
			return person, err
		}
		group := groups[person.ID]
		if group == nil {
			group = &faceGroup{FacePerson: person, middle: make([]float32, len(value)), photos: map[string]bool{}}
			groups[person.ID] = group
		}
		group.add(unpack(value), 1)
		group.photos[asset] = true
		return person, nil
	})
	return groups, err
}

func unpack(value []byte) []float32 {
	point := make([]float32, len(value))
	for i := range value {
		point[i] = float32(int8(value[i])) / 254
	}
	return point
}

func (g *faceGroup) add(point []float32, count int) {
	total := float32(g.Count + count)
	for i := range g.middle {
		g.middle[i] = (g.middle[i]*float32(g.Count) + point[i]*float32(count)) / total
	}
	g.Count += count
}

// alike is the average likeness between the faces of two groups.
func (g *faceGroup) alike(other *faceGroup) (sum float32) {
	for i := range g.middle {
		sum += g.middle[i] * other.middle[i]
	}
	return sum
}

// canBe is false for people who were in a photo together, who have different names, or whom someone told apart.
func (g *faceGroup) canBe(other *faceGroup, apart map[pair]bool) bool {
	if g.Name != "" && other.Name != "" || apart[pair{g.ID, other.ID}] || apart[pair{other.ID, g.ID}] {
		return false
	}
	for photo := range g.photos {
		if other.photos[photo] {
			return false
		}
	}
	return true
}

func (l *Library) toldApart() (map[pair]bool, error) {
	rows, err := l.db.Query(`SELECT one, other FROM face_differences`)
	if err != nil {
		return nil, err
	}
	apart := map[pair]bool{}
	_, err = collect(rows, func(row scanner) (p pair, err error) {
		err = row.Scan(&p.one, &p.other)
		apart[p] = true
		return p, err
	})
	return apart, err
}

// mostAlike finds the two groups that are most likely one person, if any are alike enough.
func mostAlike(groups map[int64]*faceGroup, apart map[pair]bool, atLeast float32) (one, other *faceGroup) {
	for _, a := range groups {
		for _, b := range groups {
			if a.ID >= b.ID {
				continue
			}
			if alike := a.alike(b); alike > atLeast && a.canBe(b, apart) {
				one, other, atLeast = a, b, alike
			}
		}
	}
	return one, other
}

// joinGroups puts together what the first look split up.
func (l *Library) joinGroups(ownerID int64) error {
	groups, err := l.allGroups(ownerID)
	if err != nil {
		return err
	}
	apart, err := l.toldApart()
	if err != nil {
		return err
	}
	for {
		keep, gone := mostAlike(groups, apart, surelySame)
		if keep == nil {
			return nil
		}
		if gone.Name != "" || keep.Name == "" && gone.Count > keep.Count {
			keep, gone = gone, keep
		}
		if err := l.join(ownerID, keep.ID, gone.ID); err != nil {
			return err
		}
		keep.add(gone.middle, gone.Count)
		for photo := range gone.photos {
			keep.photos[photo] = true
		}
		for p := range apart {
			if p.one == gone.ID {
				apart[pair{keep.ID, p.other}] = true
			}
			if p.other == gone.ID {
				apart[pair{p.one, keep.ID}] = true
			}
		}
		delete(groups, gone.ID)
	}
}

func (l *Library) join(ownerID, keep, gone int64) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, change := range []string{
		`UPDATE faces SET person_id = ? WHERE person_id = ?`,
		`UPDATE OR IGNORE face_differences SET one = ? WHERE one = ?`,
		`UPDATE OR IGNORE face_differences SET other = ? WHERE other = ?`,
	} {
		if _, err := tx.Exec(change, keep, gone); err != nil {
			return err
		}
	}
	if err := changedOne(tx.Exec(`DELETE FROM face_people WHERE id = ? AND owner_id = ?`, gone, ownerID)); err != nil {
		return err
	}
	return tx.Commit()
}

// SamePerson returns two people to ask about, or none.
func (a Account) SamePerson() ([]FacePerson, error) {
	shown, err := a.FacePeople()
	if err != nil {
		return nil, err
	}
	groups, err := a.allGroups(a.User.ID)
	if err != nil {
		return nil, err
	}
	apart, err := a.toldApart()
	if err != nil {
		return nil, err
	}
	known := map[int64]*faceGroup{}
	for _, person := range shown {
		if group := groups[person.ID]; group != nil && !person.Hidden {
			known[person.ID] = group
		}
	}
	one, other := mostAlike(known, apart, maybeSame)
	if one == nil {
		return []FacePerson{}, nil
	}
	return []FacePerson{one.FacePerson, other.FacePerson}, nil
}

func (a Account) AnswerSamePerson(one, other int64, isSame bool) error {
	var names [2]string
	for i, id := range []int64{one, other} {
		err := a.db.QueryRow(`SELECT name FROM face_people WHERE id = ? AND owner_id = ?`, id, a.User.ID).Scan(&names[i])
		if errors.Is(err, sql.ErrNoRows) || one == other {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
	}
	if !isSame {
		return a.tellApart(one, other)
	}
	if names[0] == "" && names[1] != "" {
		one, other = other, one
	}
	return a.join(a.User.ID, one, other)
}

func (l *Library) tellApart(one, other int64) error {
	_, err := l.db.Exec(`INSERT INTO face_differences (one, other) VALUES (?, ?) ON CONFLICT DO NOTHING`, one, other)
	return err
}

func (a API) samePerson(w http.ResponseWriter, r *http.Request) {
	people, err := me(r).SamePerson()
	respond(w, http.StatusOK, people, err)
}

func (a API) answerSamePerson(w http.ResponseWriter, r *http.Request) {
	one, oneErr := strconv.ParseInt(r.PostFormValue("one"), 10, 64)
	other, otherErr := strconv.ParseInt(r.PostFormValue("other"), 10, 64)
	if errors.Join(oneErr, otherErr) != nil {
		fail(w, ErrNotFound)
		return
	}
	finish(w, me(r).AnswerSamePerson(one, other, r.PostFormValue("same") == "true"))
}
