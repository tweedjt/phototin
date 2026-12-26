package main

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"log"
	"math/bits"
	"net/http"
	"os"
	"slices"
	"time"
)

const (
	shapeGrid        = 16
	colorGrid        = 4
	maxShapeChanges  = 24 // of 256
	maxColorChange   = 16 // of 255
	fingerprintSleep = time.Minute
)

// fingerprint describes how a photo looks: whether each point of a 16x16 grid is
// brighter than its neighbour, and the red, green and blue of a 4x4 grid.
type fingerprint struct {
	Shape [4]uint64
	Color [colorGrid * colorGrid * 3]uint8
}

func (f fingerprint) similar(other fingerprint) bool {
	changes := 0
	for i := range f.Shape {
		changes += bits.OnesCount64(f.Shape[i] ^ other.Shape[i])
	}
	return changes <= maxShapeChanges && f.colorDistance(other) <= maxColorChange
}

func (f fingerprint) colorDistance(other fingerprint) (furthest uint8) {
	for i := range f.Color {
		a, b := f.Color[i], other.Color[i]
		furthest = max(furthest, max(a, b)-min(a, b))
	}
	return furthest
}

func newFingerprint(picture image.Image) (f fingerprint) {
	const columns = shapeGrid + 1
	var brightness [columns * shapeGrid]int
	for i := range brightness {
		color := averageColor(picture, i%columns, i/columns, columns, shapeGrid)
		brightness[i] = 299*color[0] + 587*color[1] + 114*color[2]
	}
	for i := range shapeGrid * shapeGrid {
		at := i/shapeGrid*columns + i%shapeGrid
		if brightness[at] > brightness[at+1] {
			f.Shape[i/64] |= 1 << (i % 64)
		}
	}
	for i := range f.Color {
		cell := i / 3
		f.Color[i] = uint8(averageColor(picture, cell%colorGrid, cell/colorGrid, colorGrid, colorGrid)[i%3])
	}
	return f
}

func averageColor(picture image.Image, column, row, columns, rows int) (average [3]int) {
	size := picture.Bounds().Size()
	left, right := column*size.X/columns, max((column+1)*size.X/columns, column*size.X/columns+1)
	top, bottom := row*size.Y/rows, max((row+1)*size.Y/rows, row*size.Y/rows+1)
	count := (right - left) * (bottom - top)
	for i := range count {
		x, y := left+i%(right-left), top+i/(right-left)
		red, green, blue, _ := picture.At(picture.Bounds().Min.X+x, picture.Bounds().Min.Y+y).RGBA()
		average[0] += int(red >> 8)
		average[1] += int(green >> 8)
		average[2] += int(blue >> 8)
	}
	return [3]int{average[0] / count, average[1] / count, average[2] / count}
}

func (l *Library) FingerprintNewPhotos() {
	for {
		if err := l.fingerprintAll(); err != nil {
			log.Printf("finding similar photos: %v", err)
		}
		time.Sleep(fingerprintSleep)
	}
}

func (l *Library) fingerprintAll() error {
	rows, err := l.db.Query(`SELECT ` + columns + ` FROM items
		WHERE mime LIKE 'image/%' AND id NOT IN (SELECT asset_id FROM fingerprints)`)
	if err != nil {
		return err
	}
	assets, err := collect(rows, scanAsset)
	if err != nil {
		return err
	}
	for _, asset := range assets {
		if err := l.saveFingerprint(asset); err != nil {
			return err
		}
	}
	return nil
}

// saveFingerprint stores an empty value for photos it cannot read, so they are not retried.
func (l *Library) saveFingerprint(asset Asset) error {
	value := []byte{}
	picture, err := l.openThumbnail(asset)
	if err != nil {
		log.Printf("no fingerprint for %s: %v", asset.Path, err)
	}
	if err == nil {
		value, _ = binary.Append(value, binary.BigEndian, newFingerprint(picture))
	}
	_, err = l.db.Exec(`INSERT INTO fingerprints (asset_id, value) SELECT id, ? FROM assets WHERE id = ?
		ON CONFLICT DO NOTHING`, value, asset.ID)
	return err
}

func (l *Library) openThumbnail(asset Asset) (image.Image, error) {
	path, err := l.Preview(asset, "thumb")
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return jpeg.Decode(file)
}

type lookalike struct {
	Asset
	fingerprint fingerprint
	reviewed    bool
}

// Similar groups photos that look alike, largest file first. Groups the user
// chose to keep stay hidden until something new joins them.
func (a Account) Similar() ([][]Asset, error) {
	photos, err := a.lookalikes()
	if err != nil {
		return nil, err
	}

	groups := [][]lookalike{}
	for _, photo := range photos {
		index := slices.IndexFunc(groups, func(group []lookalike) bool {
			return group[0].fingerprint.similar(photo.fingerprint)
		})
		if index < 0 {
			groups = append(groups, []lookalike{photo})
			continue
		}
		groups[index] = append(groups[index], photo)
	}

	similar := [][]Asset{}
	for _, group := range groups {
		isNew := slices.ContainsFunc(group, func(photo lookalike) bool { return !photo.reviewed })
		if len(group) > 1 && isNew {
			similar = append(similar, assetsOf(group))
		}
	}
	return similar, nil
}

func assetsOf(group []lookalike) []Asset {
	assets := make([]Asset, len(group))
	for i, photo := range group {
		assets[i] = photo.Asset
	}
	return assets
}

func (a Account) lookalikes() ([]lookalike, error) {
	rows, err := a.db.Query(`SELECT id, name, size, taken_at, owner_id, latitude, longitude, value, reviewed FROM items
		JOIN fingerprints ON asset_id = id WHERE owner_id = ? AND trashed = 0 AND is_hidden = 0 AND value != x'' ORDER BY size DESC, id`, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (photo lookalike, err error) {
		var value []byte
		if err := row.Scan(&photo.ID, &photo.Name, &photo.Size, &photo.TakenAt,
			&photo.OwnerID, &photo.Latitude, &photo.Longitude, &value, &photo.reviewed); err != nil {
			return photo, err
		}
		_, err = binary.Decode(value, binary.BigEndian, &photo.fingerprint)
		return photo, err
	})
}

func (a Account) MarkReviewed(ids []string) error {
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = a.db.Exec(`UPDATE fingerprints SET reviewed = 1
		WHERE asset_id IN (SELECT value FROM json_each(?))
		AND asset_id IN (SELECT id FROM assets WHERE owner_id = ?)`, string(list), a.User.ID)
	return err
}

func (a API) similar(w http.ResponseWriter, r *http.Request) {
	groups, err := me(r).Similar()
	respond(w, http.StatusOK, groups, err)
}

func (a API) reviewed(w http.ResponseWriter, r *http.Request) {
	var body struct{ IDs []string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	finish(w, me(r).MarkReviewed(body.IDs))
}
