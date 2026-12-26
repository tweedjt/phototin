package main

import (
	"encoding/json"
	"image"
	"log"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	lookSize      = 224
	lookSleep     = time.Minute
	minLikeness   = 0.02 // how much better than "a photo" a description has to fit
	maxLooksFound = 300
)

var (
	// What the model expects: the average and spread of the colours it learned from.
	usualColor  = [3]float32{0.48145466, 0.4578275, 0.40821073}
	colorSpread = [3]float32{0.26862954, 0.26130258, 0.27577711}

	// Every photo fits these a little. What is searched for has to fit better.
	plainWords = []string{"a photo", "a photo of something", "a picture", "an image of a scene",
		"a photo of a thing", "a photo of a place", "a photo of a person", "a photo of an object"}

	fileName = regexp.MustCompile(`^\S*[_.\d]\S*$`)
)

// Looker knows what is in pictures. Pictures and words become points, which are close when they belong together.
type Looker struct {
	pictures, words        Model
	finder, reader         Model // of faces
	textFinder, textReader Model
	mutex                  sync.Mutex
	plain                  []float32
	recent                 map[string][]float32
}

func newLooker() *Looker {
	return &Looker{pictures: Model{name: "clip-vision.onnx"}, words: Model{name: "clip-text.onnx"},
		finder: Model{name: "face-finder.onnx"}, reader: Model{name: "face-reader.onnx"},
		textFinder: Model{name: "text-finder.onnx"}, textReader: Model{name: "text-reader.onnx"}, recent: map[string][]float32{}}
}

func (l *Looker) picture(picture image.Image) ([]float32, error) {
	answers, err := l.pictures.Run(Tensor{Shape: []int64{1, 3, lookSize, lookSize}, Numbers: colorsOf(picture)})
	if err != nil {
		return nil, err
	}
	return unit(answers[0].Numbers), nil
}

func (l *Looker) text(text string) ([]float32, error) {
	vocabulary, err := loadVocabulary()
	if err != nil {
		return nil, err
	}
	tokens := vocabulary.tokens(text)
	answers, err := l.words.Run(Tensor{Shape: []int64{1, int64(len(tokens))}, Tokens: tokens})
	if err != nil {
		return nil, err
	}
	return unit(answers[0].Numbers), nil
}

// phrase returns what sets a description apart from any photo.
func (l *Looker) phrase(text string) ([]float32, error) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if known := l.recent[text]; known != nil {
		return known, nil
	}
	if l.plain == nil {
		plain := make([]float32, 512)
		for _, words := range plainWords {
			point, err := l.text(words)
			if err != nil {
				return nil, err
			}
			for i := range plain {
				plain[i] += point[i] / float32(len(plainWords))
			}
		}
		l.plain = plain
	}
	point, err := l.text("a photo of " + text)
	if err != nil {
		return nil, err
	}
	for i := range point {
		point[i] -= l.plain[i]
	}
	if len(l.recent) > 100 {
		clear(l.recent)
	}
	l.recent[text] = point
	return point, nil
}

// colorsOf takes the middle square of a picture, as the model wants it: all red, all green, then all blue.
func colorsOf(picture image.Image) []float32 {
	bounds := picture.Bounds()
	side := min(bounds.Dx(), bounds.Dy())
	left, top := bounds.Min.X+(bounds.Dx()-side)/2, bounds.Min.Y+(bounds.Dy()-side)/2
	square := cropped{picture, image.Rect(left, top, left+side, top+side)}
	numbers := make([]float32, 3*lookSize*lookSize)
	for i := range lookSize * lookSize {
		color := averageColor(square, i%lookSize, i/lookSize, lookSize, lookSize)
		for channel := range 3 {
			numbers[channel*lookSize*lookSize+i] = (float32(color[channel])/255 - usualColor[channel]) / colorSpread[channel]
		}
	}
	return numbers
}

type cropped struct {
	image.Image
	area image.Rectangle
}

func (c cropped) Bounds() image.Rectangle { return c.area }

func unit(point []float32) []float32 {
	var sum float64
	for _, value := range point {
		sum += float64(value) * float64(value)
	}
	length := float32(math.Sqrt(sum))
	for i := range point {
		point[i] /= length
	}
	return point
}

// pack keeps a point in 512 bytes. That is precise enough to compare.
func pack(point []float32) []byte {
	packed := make([]byte, len(point))
	for i, value := range point {
		packed[i] = byte(int8(max(-127, min(127, math.Round(float64(value)*254)))))
	}
	return packed
}

func likeness(packed []byte, phrase []float32) (sum float32) {
	for i, value := range packed {
		sum += float32(int8(value)) / 254 * phrase[i]
	}
	return sum
}

func (l *Library) LookAtNewPhotos() {
	if !hasModels() {
		return
	}
	for {
		if err := l.lookAndRead(); err != nil {
			log.Printf("looking at photos: %v", err)
		}
		time.Sleep(lookSleep)
	}
}

const unseen = ` FROM items WHERE is_motion = 0 AND id NOT IN (SELECT asset_id FROM looks)`

func (l *Library) lookAtAll() error {
	rows, err := l.db.Query(`SELECT ` + columns + unseen + ` ORDER BY taken_at DESC`)
	if err != nil {
		return err
	}
	assets, err := collect(rows, scanAsset)
	if err != nil {
		return err
	}
	for _, asset := range assets {
		if err := l.lookAt(asset); err != nil {
			return err
		}
	}
	return nil
}

// lookAt stores an empty value for files without a picture, so they are not tried again.
func (l *Library) lookAt(asset Asset) error {
	packed := []byte{}
	picture, err := l.openThumbnail(asset)
	if err == nil {
		point, err := l.looker.picture(picture)
		if err != nil {
			return err
		}
		packed = pack(point)
	}
	_, err = l.db.Exec(`INSERT INTO looks (asset_id, value) SELECT id, ? FROM assets WHERE id = ?
		ON CONFLICT DO NOTHING`, packed, asset.ID)
	return err
}

func (l *Library) countUnseen() (count int, err error) {
	if !hasModels() {
		return 0, nil
	}
	err = l.db.QueryRow(`SELECT count(*)` + unseen).Scan(&count)
	return count, err
}

type look struct {
	id       string
	likeness float32
}

// showing finds photos of what the words describe, best first, as a list in JSON.
func (a Account) showing(text string) (string, error) {
	text = strings.ToLower(strings.Join(strings.Fields(text), " "))
	if text == "" || !hasModels() || fileName.MatchString(text) {
		return "[]", nil
	}
	isName, err := a.isName(text)
	if err != nil || isName {
		return "[]", err
	}
	phrase, err := a.looker.phrase(text)
	if err != nil {
		return "[]", err
	}
	rows, err := a.db.Query(`SELECT asset_id, value FROM looks JOIN assets ON id = asset_id
		WHERE value != x'' AND (owner_id = ? OR id IN (SELECT asset_id FROM album_assets JOIN album_people USING (album_id) WHERE user_id = ?))`,
		a.User.ID, a.User.ID)
	if err != nil {
		return "[]", err
	}
	looks, err := collect(rows, func(row scanner) (found look, err error) {
		var packed []byte
		err = row.Scan(&found.id, &packed)
		found.likeness = likeness(packed, phrase)
		return found, err
	})
	if err != nil {
		return "[]", err
	}
	looks = slices.DeleteFunc(looks, func(found look) bool { return found.likeness < minLikeness })
	slices.SortFunc(looks, func(a, b look) int {
		if a.likeness > b.likeness {
			return -1
		}
		return 1
	})
	ids := []string{}
	for _, found := range looks[:min(len(looks), maxLooksFound)] {
		ids = append(ids, found.id)
	}
	list, err := json.Marshal(ids)
	return string(list), err
}

// withShowing adds what is in the pictures to a search. Without it the search still works.
func (a Account) withShowing(f Filter) (Filter, error) {
	if f.Search == "" {
		return f, nil
	}
	showing, err := a.showing(f.Search)
	if err != nil {
		log.Printf("searching in pictures: %v", err)
	}
	f.showing = showing
	return f, nil
}

// isName tells places, months and kinds of file from things in a picture: a search for a town should
// not add photos that only look like it.
func (a Account) isName(text string) (isName bool, err error) {
	if monthNumber(text) != "" || kinds[strings.TrimSuffix(text, "s")] != "" {
		return true, nil
	}
	err = a.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM assets WHERE owner_id = ? AND ', ' || lower(place) || ',' LIKE ? ESCAPE '\')
		OR EXISTS (SELECT 1 FROM assets WHERE owner_id = ? AND lower(camera) LIKE ? ESCAPE '\')
		OR EXISTS (SELECT 1 FROM face_people WHERE owner_id = ? AND name = ? COLLATE NOCASE)`,
		a.User.ID, "%, "+likeEscaper.Replace(text)+",%", a.User.ID, likeEscaper.Replace(text)+"%", a.User.ID, text).Scan(&isName)
	return isName, err
}
