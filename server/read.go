package main

import (
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	textPicture  = 1920 // letters are read from this size
	textFinder   = 960  // and found in this one
	lineHeight   = 48   // what the reader takes
	maxLineWidth = 1600
	inkSurety    = 0.3 // whether a point belongs to text
	areaSurety   = 0.6 // whether an area does, on average
	wordSurety   = 0.8 // whether a line was read well
	maxLines     = 200
)

var (
	finderMean   = [3]float32{0.485, 0.456, 0.406}
	finderSpread = [3]float32{0.229, 0.224, 0.225}
)

var loadLetters = sync.OnceValues(func() ([]string, error) {
	data, err := os.ReadFile(modelFile("letters.txt"))
	if err != nil {
		return nil, err
	}
	letters := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	return slices.Concat([]string{""}, letters, []string{" "}), nil // the first stands for no letter
})

// line is a piece of text in a picture, which may be tilted.
type line struct {
	centerX, centerY, width, height, angle float64
}

// textIn reads what is written in a picture, from top to bottom.
func (l *Looker) textIn(picture image.Image) (string, error) {
	lines, err := l.findLines(picture)
	if err != nil {
		return "", err
	}
	var texts []string
	for _, line := range lines[:min(len(lines), maxLines)] {
		text, err := l.readLine(picture, line)
		if err != nil {
			return "", err
		}
		if utf8.RuneCountInString(text) > 1 {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, "\n"), nil
}

func (l *Looker) findLines(picture image.Image) ([]line, error) {
	size := picture.Bounds().Size()
	scale := min(1, textFinder/float64(max(size.X, size.Y)))
	width := max(32, int(math.Round(float64(size.X)*scale/32))*32) // the finder wants multiples of 32
	height := max(32, int(math.Round(float64(size.Y)*scale/32))*32)
	numbers := make([]float32, 3*width*height)
	for i := range width * height {
		color := averageColor(picture, i%width, i/width, width, height)
		for channel := range 3 { // blue comes first here
			numbers[channel*width*height+i] = (float32(color[2-channel])/255 - finderMean[channel]) / finderSpread[channel]
		}
	}
	answers, err := l.textFinder.Run(Tensor{Shape: []int64{1, 3, int64(height), int64(width)}, Numbers: numbers})
	if err != nil {
		return nil, err
	}
	if len(answers[0].Numbers) != width*height {
		return nil, fmt.Errorf("the text finder gave %v", answers[0].Shape)
	}
	lines := linesFrom(answers[0].Numbers, width)
	scaleX, scaleY := float64(size.X)/float64(width), float64(size.Y)/float64(height)
	for i := range lines {
		lines[i].centerX *= scaleX
		lines[i].centerY *= scaleY
		lines[i].width *= scaleX
		lines[i].height *= scaleY
	}
	slices.SortFunc(lines, func(a, b line) int { return int(a.centerY - b.centerY) })
	return lines, nil
}

// linesFrom turns the points that belong to text into areas, each with its own tilt.
func linesFrom(ink []float32, width int) (lines []line) {
	seen := make([]bool, len(ink))
	for start := range ink {
		if seen[start] || ink[start] < inkSurety {
			continue
		}
		area := connected(ink, seen, width, start)
		if line, isText := measure(area, ink, width); isText {
			lines = append(lines, line)
		}
	}
	return lines
}

func connected(ink []float32, seen []bool, width, start int) []int {
	area := []int{start}
	seen[start] = true
	for i := 0; i < len(area); i++ {
		at := area[i]
		for _, next := range []int{at - 1, at + 1, at - width, at + width} {
			isBeside := next >= 0 && next < len(ink) && (next/width == at/width || next%width == at%width)
			if isBeside && !seen[next] && ink[next] >= inkSurety {
				seen[next] = true
				area = append(area, next)
			}
		}
	}
	return area
}

// measure finds the direction in which an area is longest, and its size that way.
func measure(area []int, ink []float32, width int) (found line, isText bool) {
	var sureness float32
	var middleX, middleY float64
	count := float64(len(area))
	for _, at := range area {
		sureness += ink[at]
		middleX += float64(at%width) / count
		middleY += float64(at/width) / count
	}
	if len(area) < 12 || float64(sureness)/count < areaSurety {
		return found, false
	}
	var xx, yy, xy float64
	for _, at := range area {
		x, y := float64(at%width)-middleX, float64(at/width)-middleY
		xx, yy, xy = xx+x*x, yy+y*y, xy+x*y
	}
	angle := math.Atan2(2*xy, xx-yy) / 2
	if math.Abs(angle) > math.Pi/3 && max(xx, yy) < 3*min(xx, yy) {
		angle = 0 // nearly square, such as a single letter
	}
	sin, cos := math.Sincos(angle)
	left, right, top, bottom := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, at := range area {
		x, y := float64(at%width)-middleX, float64(at/width)-middleY
		along, across := x*cos+y*sin, y*cos-x*sin
		left, right, top, bottom = min(left, along), max(right, along), min(top, across), max(bottom, across)
	}
	long, tall := right-left+1, bottom-top+1
	edge := 1.5 * long * tall / (2 * (long + tall)) // the finder marks only the heart of a line
	middle, center := (left+right)/2, (top+bottom)/2
	return line{
		centerX: middleX + middle*cos - center*sin + 0.5, centerY: middleY + middle*sin + center*cos + 0.5,
		width: long + 2*edge, height: tall + 2*edge, angle: angle,
	}, true
}

func (l *Looker) readLine(picture image.Image, line line) (string, error) {
	width := int(math.Ceil(line.width / line.height * lineHeight))
	width = max(lineHeight, min(maxLineWidth, width))
	sin, cos := math.Sincos(line.angle)
	numbers := make([]float32, 3*lineHeight*width)
	for i := range lineHeight * width {
		along := (float64(i%width)/float64(width) - 0.5) * line.width
		across := (float64(i/width)/lineHeight - 0.5) * line.height
		color := colorAt(picture, line.centerX+along*cos-across*sin, line.centerY+along*sin+across*cos)
		for channel := range 3 {
			numbers[channel*lineHeight*width+i] = float32(color[2-channel])/127.5 - 1
		}
	}
	answers, err := l.textReader.Run(Tensor{Shape: []int64{1, 3, lineHeight, int64(width)}, Numbers: numbers})
	if err != nil {
		return "", err
	}
	letters, err := loadLetters()
	if err != nil {
		return "", err
	}
	if answers[0].Shape[2] != int64(len(letters)) {
		return "", fmt.Errorf("the text reader knows %d letters, not %d", answers[0].Shape[2], len(letters))
	}
	return spell(answers[0].Numbers, letters), nil
}

// spell picks the likeliest letter at every step. Repeats are the same letter seen twice.
func spell(sureness []float32, letters []string) string {
	var text strings.Builder
	var sum float32
	count, last := 0, 0
	for step := range slices.Chunk(sureness, len(letters)) {
		best := 0
		for i, value := range step {
			if value > step[best] {
				best = i
			}
		}
		if best != 0 && best != last {
			text.WriteString(letters[best])
			sum += step[best]
			count++
		}
		last = best
	}
	if count == 0 || sum/float32(count) < wordSurety {
		return ""
	}
	return strings.TrimSpace(text.String())
}

const unread = ` FROM items WHERE is_motion = 0 AND mime LIKE 'image/%' AND id NOT IN (SELECT asset_id FROM texts)`

func (l *Library) readAll() error {
	rows, err := l.db.Query(`SELECT ` + columns + unread + ` ORDER BY taken_at DESC`)
	if err != nil {
		return err
	}
	assets, err := collect(rows, scanAsset)
	if err != nil {
		return err
	}
	for _, asset := range assets {
		if err := l.read(asset); err != nil {
			return err
		}
	}
	return nil
}

func (l *Library) read(asset Asset) error {
	text := ""
	picture, err := l.openPicture(asset, textPicture)
	if err != nil {
		log.Printf("cannot read %s: %v", asset.Path, err)
	} else if text, err = l.looker.textIn(picture); err != nil {
		return err
	}
	_, err = l.db.Exec(`INSERT INTO texts (asset_id, value) SELECT id, ? FROM assets WHERE id = ? ON CONFLICT DO NOTHING`, text, asset.ID)
	return err
}

func (l *Library) countUnread() (count int, err error) {
	if !hasModels() {
		return 0, nil
	}
	err = l.db.QueryRow(`SELECT count(*)` + unread).Scan(&count)
	return count, err
}

// NamesIn lists the people this user named in a photo.
func (a Account) NamesIn(assetID string) ([]FacePerson, error) {
	rows, err := a.db.Query(`SELECT face_people.id, name FROM faces JOIN face_people ON face_people.id = person_id
		WHERE asset_id = ? AND owner_id = ? AND name != '' GROUP BY face_people.id ORDER BY min(faces.left)`, assetID, a.User.ID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (p FacePerson, err error) {
		err = row.Scan(&p.ID, &p.Name)
		return p, err
	})
}

func (a Account) TextIn(assetID string) (text string, err error) {
	asset, err := a.Get(assetID)
	if err != nil {
		return "", err
	}
	err = a.db.QueryRow(`SELECT COALESCE((SELECT value FROM texts WHERE asset_id = ?), '')`, asset.ID).Scan(&text)
	return text, err
}

func (a API) textIn(w http.ResponseWriter, r *http.Request) {
	text, textErr := me(r).TextIn(r.PathValue("id"))
	people, peopleErr := me(r).NamesIn(r.PathValue("id"))
	respond(w, http.StatusOK, map[string]any{"text": text, "people": people}, errors.Join(textErr, peopleErr))
}

func (l *Library) lookAndRead() error {
	return errors.Join(l.lookAtAll(), l.readAll())
}
