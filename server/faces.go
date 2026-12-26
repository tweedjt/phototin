package main

import (
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	facePicture = 1280 // the size faces are looked for in
	finderSize  = 640  // what the face finder takes
	faceSize    = 112  // what the face reader takes
	faceSurety  = 0.8
	smallFace   = 32   // narrower ones cannot be told apart
	samePerson  = 0.45 // measured on 60 people: nobody mixed up, and everyone in one group
	fewFaces    = 3    // groups smaller than this are mostly passers-by
)

// Where the eyes, nose and corners of the mouth belong, for the face reader.
var faceTemplate = [5][2]float64{{38.2946, 51.6963}, {73.5318, 51.5014}, {56.0252, 71.7366}, {41.5493, 92.3655}, {70.7299, 92.2041}}

// Face is where a face is in a picture, and what sets it apart.
type Face struct {
	Left, Top, Right, Bottom float64 // from 0 to 1
	Points                   [5][2]float64
	Surety                   float64
	Value                    []float32
}

// Person is a group of faces that are alike. People give them names themselves.
type FacePerson struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Hidden bool   `json:"hidden"`
}

func (l *Looker) facesIn(picture image.Image) ([]Face, error) {
	found, err := l.findFaces(picture)
	if err != nil {
		return nil, err
	}
	for i := range found {
		answers, err := l.reader.Run(Tensor{Shape: []int64{1, 3, faceSize, faceSize}, Numbers: straighten(picture, found[i].Points)})
		if err != nil {
			return nil, err
		}
		found[i].Value = unit(answers[0].Numbers)
	}
	return found, nil
}

func (l *Looker) findFaces(picture image.Image) ([]Face, error) {
	size := picture.Bounds().Size()
	scale := finderSize / float64(max(size.X, size.Y))
	width, height := int(float64(size.X)*scale), int(float64(size.Y)*scale)
	numbers := make([]float32, 3*finderSize*finderSize)
	for i := range width * height {
		x, y := i%width, i/width
		color := averageColor(picture, x, y, width, height)
		for channel := range 3 { // blue comes first here
			numbers[channel*finderSize*finderSize+y*finderSize+x] = float32(color[2-channel])
		}
	}
	answers, err := l.finder.Run(Tensor{Shape: []int64{1, 3, finderSize, finderSize}, Numbers: numbers})
	if err != nil {
		return nil, err
	}
	if len(answers) != 12 {
		return nil, fmt.Errorf("the face finder gave %d answers", len(answers))
	}
	var faces []Face
	for i, step := range []int{8, 16, 32} {
		faces = append(faces, readFaces(answers[i], answers[i+3], answers[i+6], answers[i+9], step, scale)...)
	}
	return largestOf(faces, size), nil
}

// readFaces goes over a grid with a possible face in every cell.
func readFaces(isFace, isObject, boxes, points Tensor, step int, scale float64) (faces []Face) {
	columns := finderSize / step
	for i := range isFace.Numbers {
		surety := math.Sqrt(float64(isFace.Numbers[i]) * float64(isObject.Numbers[i]))
		if surety < faceSurety {
			continue
		}
		column, row, unit := float64(i%columns), float64(i/columns), float64(step)/scale
		box := boxes.Numbers[i*4 : i*4+4]
		x, y := (column+float64(box[0]))*unit, (row+float64(box[1]))*unit
		width, height := math.Exp(float64(box[2]))*unit, math.Exp(float64(box[3]))*unit
		face := Face{Left: x - width/2, Top: y - height/2, Right: x + width/2, Bottom: y + height/2, Surety: surety}
		for p := range face.Points {
			face.Points[p] = [2]float64{(column + float64(points.Numbers[i*10+p*2])) * unit, (row + float64(points.Numbers[i*10+p*2+1])) * unit}
		}
		faces = append(faces, face)
	}
	return faces
}

// largestOf keeps one of every few that are really the same face, and leaves out tiny ones.
func largestOf(faces []Face, size image.Point) (kept []Face) {
	slices.SortFunc(faces, func(a, b Face) int { return int(math.Copysign(1, b.Surety-a.Surety)) })
	for _, face := range faces {
		isTaken := slices.ContainsFunc(kept, func(other Face) bool { return overlap(face, other) > 0.3 })
		if !isTaken && face.Right-face.Left >= smallFace {
			kept = append(kept, face)
		}
	}
	for i := range kept {
		face, width, height := &kept[i], float64(size.X), float64(size.Y)
		face.Left, face.Right = max(0, face.Left/width), min(1, face.Right/width)
		face.Top, face.Bottom = max(0, face.Top/height), min(1, face.Bottom/height)
	}
	return kept
}

func overlap(a, b Face) float64 {
	width := min(a.Right, b.Right) - max(a.Left, b.Left)
	height := min(a.Bottom, b.Bottom) - max(a.Top, b.Top)
	if width <= 0 || height <= 0 {
		return 0
	}
	both := width * height
	return both / ((a.Right-a.Left)*(a.Bottom-a.Top) + (b.Right-b.Left)*(b.Bottom-b.Top) - both)
}

// straighten turns and scales a face so that its eyes, nose and mouth are where the reader expects them.
func straighten(picture image.Image, points [5][2]float64) []float32 {
	var fromX, fromY, toX, toY float64
	for i := range points {
		fromX, fromY = fromX+faceTemplate[i][0]/5, fromY+faceTemplate[i][1]/5
		toX, toY = toX+points[i][0]/5, toY+points[i][1]/5
	}
	var along, across, length float64
	for i := range points {
		x, y := faceTemplate[i][0]-fromX, faceTemplate[i][1]-fromY
		u, v := points[i][0]-toX, points[i][1]-toY
		along, across, length = along+x*u+y*v, across+x*v-y*u, length+x*x+y*y
	}
	along, across = along/length, across/length

	numbers := make([]float32, 3*faceSize*faceSize)
	for i := range faceSize * faceSize {
		x, y := float64(i%faceSize)-fromX, float64(i/faceSize)-fromY
		color := colorAt(picture, toX+along*x-across*y, toY+across*x+along*y)
		for channel := range 3 {
			numbers[channel*faceSize*faceSize+i] = float32(color[channel])
		}
	}
	return numbers
}

// colorAt mixes the four pixels around a point. Outside the picture it is black.
func colorAt(picture image.Image, x, y float64) (mixed [3]float64) {
	left, top := math.Floor(x), math.Floor(y)
	for corner := range 4 {
		column, row := left+float64(corner%2), top+float64(corner/2)
		share := (1 - math.Abs(x-column)) * (1 - math.Abs(y-row))
		red, green, blue, _ := picture.At(picture.Bounds().Min.X+int(column), picture.Bounds().Min.Y+int(row)).RGBA()
		mixed[0] += share * float64(red>>8)
		mixed[1] += share * float64(green>>8)
		mixed[2] += share * float64(blue>>8)
	}
	return mixed
}

func (l *Library) FindFacesInNewPhotos() {
	if !hasModels() {
		return
	}
	if err := l.joinAllGroups(); err != nil {
		log.Printf("joining faces: %v", err)
	}
	for {
		if err := l.findAllFaces(); err != nil {
			log.Printf("finding faces: %v", err)
		}
		select {
		case <-l.wakeFaces:
		case <-time.After(lookSleep):
		}
	}
}

// Only for accounts that turned it on.
const withoutFaces = ` FROM items WHERE is_motion = 0 AND mime LIKE 'image/%' AND id NOT IN (SELECT asset_id FROM face_scans)
	AND owner_id IN (SELECT id FROM users WHERE finds_faces)`

func (l *Library) findAllFaces() error {
	rows, err := l.db.Query(`SELECT ` + columns + withoutFaces + ` ORDER BY owner_id, taken_at DESC`)
	if err != nil {
		return err
	}
	assets, err := collect(rows, scanAsset)
	if err != nil {
		return err
	}
	for len(assets) > 0 {
		ownerID, count := assets[0].OwnerID, 0
		for count < min(len(assets), joinEvery) && assets[count].OwnerID == ownerID {
			count++
		}
		if err := l.findFacesOf(ownerID, assets[:count]); err != nil {
			return err
		}
		assets = assets[count:]
	}
	return nil
}

func (l *Library) findFacesOf(ownerID int64, assets []Asset) error {
	groups, err := l.faceGroups(ownerID)
	if err != nil {
		return err
	}
	for _, asset := range assets {
		if err := l.findFacesIn(asset, groups); err != nil {
			return err
		}
	}
	return l.joinGroups(ownerID)
}

// joinAllGroups is for groups that were made before PhotoTin could join them.
func (l *Library) joinAllGroups() error {
	rows, err := l.db.Query(`SELECT id FROM users WHERE finds_faces`)
	if err != nil {
		return err
	}
	ids, err := collect(rows, func(row scanner) (id int64, err error) { return id, row.Scan(&id) })
	for _, id := range ids {
		err = errors.Join(err, l.joinGroups(id))
	}
	return err
}

func (l *Library) findFacesIn(asset Asset, groups *faceGroups) error {
	var faces []Face
	picture, err := l.openPicture(asset, facePicture)
	if err != nil {
		log.Printf("no faces in %s: %v", asset.Path, err)
	} else if faces, err = l.looker.facesIn(picture); err != nil {
		return err
	}

	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Turned off, or the photo deleted, in the meantime.
	result, err := tx.Exec(`INSERT INTO face_scans (asset_id) SELECT assets.id FROM assets JOIN users ON users.id = owner_id
		WHERE assets.id = ? AND finds_faces ON CONFLICT DO NOTHING`, asset.ID)
	if err != nil {
		return err
	}
	if added, _ := result.RowsAffected(); added == 0 {
		return nil
	}
	taken := map[int64]bool{} // nobody is in a photo twice
	for _, face := range faces {
		value := pack(face.Value)
		person := groups.closest(face.Value, taken)
		if person == 0 {
			result, err := tx.Exec(`INSERT INTO face_people (owner_id) VALUES (?)`, asset.OwnerID)
			if err != nil {
				return err
			}
			person, _ = result.LastInsertId()
		}
		_, err := tx.Exec(`INSERT INTO faces (asset_id, person_id, left, top, right, bottom, value) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			asset.ID, person, face.Left, face.Top, face.Right, face.Bottom, value)
		if err != nil {
			return err
		}
		groups.values[person] = append(groups.values[person], value)
		taken[person] = true
	}
	return tx.Commit()
}

// faceGroups holds the faces of everyone in one library while new ones are compared to them.
type faceGroups struct{ values map[int64][][]byte }

func (l *Library) faceGroups(ownerID int64) (*faceGroups, error) {
	groups := &faceGroups{map[int64][][]byte{}}
	rows, err := l.db.Query(`SELECT person_id, value FROM faces JOIN face_people ON face_people.id = person_id WHERE owner_id = ?`, ownerID)
	if err != nil {
		return nil, err
	}
	_, err = collect(rows, func(row scanner) (id int64, err error) {
		var value []byte
		err = row.Scan(&id, &value)
		groups.values[id] = append(groups.values[id], value)
		return id, err
	})
	return groups, err
}

// closest compares a face to the three most alike in every group.
func (g *faceGroups) closest(face []float32, except map[int64]bool) (person int64) {
	best := float32(samePerson)
	for id, values := range g.values {
		if except[id] {
			continue
		}
		var top [3]float32
		for i := range top {
			top[i] = -1
		}
		for _, value := range values {
			alike := likeness(value, face)
			if alike > top[2] {
				top[2] = alike
				slices.SortFunc(top[:], func(a, b float32) int { return int(math.Copysign(1, float64(b-a))) })
			}
		}
		count := min(len(values), len(top))
		var sum float32
		for _, alike := range top[:count] {
			sum += alike / float32(count)
		}
		if sum > best {
			person, best = id, sum
		}
	}
	return person
}

type FaceStatus struct {
	On        bool `json:"on"`
	Available bool `json:"available"`
	Waiting   int  `json:"waiting"` // photos still to look at
}

func (a Account) FaceStatus() (status FaceStatus, err error) {
	status.Available = hasModels()
	err = a.db.QueryRow(`SELECT finds_faces, (SELECT count(*)`+withoutFaces+` AND owner_id = users.id) FROM users WHERE id = ?`,
		a.User.ID).Scan(&status.On, &status.Waiting)
	return status, err
}

// SetFaces turns grouping by face on or off. Off also forgets every face and name.
func (a Account) SetFaces(isOn bool) error {
	if _, err := a.db.Exec(`UPDATE users SET finds_faces = ? WHERE id = ?`, isOn, a.User.ID); err != nil {
		return err
	}
	if isOn {
		select {
		case a.wakeFaces <- struct{}{}:
		default:
		}
		return nil
	}
	_, peopleErr := a.db.Exec(`DELETE FROM face_people WHERE owner_id = ?`, a.User.ID) // and their faces with them
	_, scansErr := a.db.Exec(`DELETE FROM face_scans WHERE asset_id IN (SELECT id FROM assets WHERE owner_id = ?)`, a.User.ID)
	return errors.Join(peopleErr, scansErr)
}

// FacePeople lists everyone with a name, and others who are in a few photos.
func (a Account) FacePeople() ([]FacePerson, error) {
	rows, err := a.db.Query(`SELECT face_people.id, face_people.name, count(DISTINCT asset_id) AS photos, hidden
		FROM face_people JOIN faces ON person_id = face_people.id JOIN assets ON assets.id = asset_id
		WHERE face_people.owner_id = ? AND trashed = 0 AND is_hidden = 0 GROUP BY 1 HAVING photos >= ? OR face_people.name != ''
		ORDER BY face_people.name = '', photos DESC, face_people.id`, a.User.ID, fewFaces)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (p FacePerson, err error) {
		err = row.Scan(&p.ID, &p.Name, &p.Count, &p.Hidden)
		return p, err
	})
}

// NamePerson gives a group a name. A name that is already there joins the two.
func (a Account) NamePerson(id int64, name string) (int64, error) {
	name = strings.TrimSpace(name)
	if name != "" && !isValidName(name) {
		return 0, ErrBadName
	}
	var other int64
	err := a.db.QueryRow(`SELECT id FROM face_people WHERE owner_id = ? AND name = ? COLLATE NOCASE AND name != '' AND id != ?`, a.User.ID, name, id).Scan(&other)
	if errors.Is(err, sql.ErrNoRows) {
		return id, changedOne(a.db.Exec(`UPDATE face_people SET name = ? WHERE id = ? AND owner_id = ?`, name, id, a.User.ID))
	}
	if err != nil {
		return 0, err
	}
	return other, a.AnswerSamePerson(other, id, true)
}

func (a Account) HidePerson(id int64, isHidden bool) error {
	return changedOne(a.db.Exec(`UPDATE face_people SET hidden = ? WHERE id = ? AND owner_id = ?`, isHidden, id, a.User.ID))
}

// NotThisPerson takes someone out of a photo. The face goes to a group of its own.
func (a Account) NotThisPerson(id int64, assetID string) error {
	var face int64
	err := a.db.QueryRow(`SELECT faces.id FROM faces JOIN face_people ON face_people.id = person_id
		WHERE person_id = ? AND owner_id = ? AND asset_id = ?`, id, a.User.ID, assetID).Scan(&face)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	result, err := a.db.Exec(`INSERT INTO face_people (owner_id) VALUES (?)`, a.User.ID)
	if err != nil {
		return err
	}
	alone, _ := result.LastInsertId()
	return errors.Join(a.tellApart(id, alone), changedOne(a.db.Exec(`UPDATE faces SET person_id = ? WHERE id = ?`, alone, face)))
}

// faceImage cuts out the largest face of a person, with some room around it.
func (a Account) faceImage(id int64) (string, error) {
	var assetID string
	var face Face
	err := a.db.QueryRow(`SELECT asset_id, left, top, right, bottom FROM faces JOIN face_people ON face_people.id = person_id JOIN assets ON assets.id = asset_id
		WHERE person_id = ? AND face_people.owner_id = ? AND trashed = 0 AND is_hidden = 0 ORDER BY (right - left) * (bottom - top) DESC, faces.id LIMIT 1`, id, a.User.ID).
		Scan(&assetID, &face.Left, &face.Top, &face.Right, &face.Bottom)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	path := filepath.Join(a.data, "cache", "faces", fmt.Sprintf("%d-%s-%.4f.jpg", id, assetID[:16], face.Left))
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	asset, err := a.Get(assetID)
	if err != nil {
		return "", err
	}
	picture, err := a.openPicture(asset, facePicture)
	if err != nil {
		return "", err
	}
	return path, saveFace(picture, face, path)
}

func saveFace(picture image.Image, face Face, path string) error {
	const size = 240
	bounds := picture.Bounds()
	centerX, centerY := (face.Left+face.Right)/2*float64(bounds.Dx()), (face.Top+face.Bottom)/2*float64(bounds.Dy())
	side := min(1.7*max((face.Right-face.Left)*float64(bounds.Dx()), (face.Bottom-face.Top)*float64(bounds.Dy())), float64(min(bounds.Dx(), bounds.Dy())))
	left := max(0, min(centerX-side/2, float64(bounds.Dx())-side))
	top := max(0, min(centerY-side/2, float64(bounds.Dy())-side))
	area := image.Rect(int(left), int(top), int(left+side), int(top+side)).Add(bounds.Min)
	small := image.NewRGBA(image.Rect(0, 0, size, size))
	for i := range size * size {
		mixed := averageColor(cropped{picture, area}, i%size, i/size, size, size)
		small.SetRGBA(i%size, i/size, color.RGBA{uint8(mixed[0]), uint8(mixed[1]), uint8(mixed[2]), 255})
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	return errors.Join(jpeg.Encode(file, small, &jpeg.Options{Quality: 85}), file.Close())
}

func (a API) faceStatus(w http.ResponseWriter, r *http.Request) {
	status, err := me(r).FaceStatus()
	respond(w, http.StatusOK, status, err)
}

func (a API) setFaces(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).SetFaces(r.PostFormValue("on") == "true"))
}

func (a API) facePeople(w http.ResponseWriter, r *http.Request) {
	people, err := me(r).FacePeople()
	respond(w, http.StatusOK, people, err)
}

// changeFacePerson takes a name, or whether to hide someone.
func (a API) changeFacePerson(w http.ResponseWriter, r *http.Request) {
	id := pathNumber(r)
	if hidden := r.PostFormValue("hidden"); hidden != "" {
		respond(w, http.StatusOK, map[string]int64{"id": id}, me(r).HidePerson(id, hidden == "true"))
		return
	}
	id, err := me(r).NamePerson(id, r.PostFormValue("name"))
	respond(w, http.StatusOK, map[string]int64{"id": id}, err)
}

func (a API) notThisPerson(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).NotThisPerson(pathNumber(r), r.PathValue("asset")))
}

func (a API) faceImage(w http.ResponseWriter, r *http.Request) {
	path, err := me(r).faceImage(pathNumber(r))
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, path)
}
