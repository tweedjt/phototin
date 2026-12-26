package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var previewSizes = map[string]int{
	"thumb": 480,
	"view":  2048,
}

// mediaTools understands photos and videos. The server runs programs for that, and a phone uses what is built in.
type mediaTools interface {
	read(path string) (metadata, error)
	picture(from, mime string, size int, to string) error // a JPEG of a photo, or of a video's first frame
}

var tools mediaTools = programs{}

type programs struct{}

// toSDR keeps HDR iPhone videos from getting washed-out thumbnails.
const toSDR = "scale=out_primaries=bt709:out_transfer=bt709:out_color_matrix=bt709,format=rgb24"

type metadata struct {
	MIMEType          string
	FileTypeExtension string
	Model             text
	DateTimeOriginal  text
	CreationDate      text
	CreateDate        text
	Duration          float64
	ContentIdentifier text
	GPSLatitude       *float64
	GPSLongitude      *float64
}

// text is also read when it happens to be a number, which exiftool writes without quotes.
type text string

func (t *text) UnmarshalJSON(data []byte) error {
	var value string
	if json.Unmarshal(data, &value) != nil {
		value = string(data)
	}
	*t = text(value)
	return nil
}

func readMetadata(path string) (metadata, error) { return tools.read(path) }

func (programs) read(path string) (metadata, error) {
	output, err := exec.Command("exiftool", "-json", "-api", "QuickTimeUTC", "-d", "%Y-%m-%dT%H:%M:%S",
		"-MIMEType", "-FileTypeExtension", "-Model#", "-DateTimeOriginal", "-CreationDate", "-CreateDate",
		"-Duration#", "-ContentIdentifier", "-Composite:GPSLatitude#", "-Composite:GPSLongitude#", path).Output()

	// exiftool exits non-zero for unknown file types but still prints what it found.
	var found []metadata
	if json.Unmarshal(output, &found) != nil || len(found) == 0 {
		return metadata{}, fmt.Errorf("exiftool: %w", err)
	}
	return found[0], nil
}

func (m metadata) supported() bool {
	if m.MIMEType == "image/svg+xml" {
		return false
	}
	return strings.HasPrefix(m.MIMEType, "image/") || strings.HasPrefix(m.MIMEType, "video/")
}

// takenAt also returns whether the file knows its own date.
func (m metadata) takenAt(fallback time.Time) (time.Time, bool) {
	for _, value := range []text{m.DateTimeOriginal, m.CreationDate, m.CreateDate} {
		if taken, err := time.Parse(timeLayout, string(value)); err == nil {
			return taken, true
		}
	}
	return fallback, false
}

func (l *Library) previewPath(a Asset, size string) string {
	return filepath.Join(l.data, "cache", size, a.ID+".jpg")
}

// Preview returns the path of a JPEG preview, creating it on first use.
func (l *Library) Preview(a Asset, size string) (string, error) {
	preview := l.previewPath(a, size)
	if _, err := os.Stat(preview); err == nil {
		return preview, nil
	}

	if l.isPhone && l.previewFromCloud(a, size, preview) {
		return preview, nil
	}
	return preview, l.render(a, previewSizes[size], preview)
}

// openPicture is for a size that is not worth keeping.
func (l *Library) openPicture(a Asset, size int) (image.Image, error) {
	work, err := os.MkdirTemp(filepath.Join(l.data, "tmp"), "picture-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	path := filepath.Join(work, "picture.jpg")
	if err := l.render(a, size, path); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return jpeg.Decode(file)
}

// render makes a JPEG of a photo, or of the first frame of a video.
func (l *Library) render(a Asset, size int, target string) error {
	source, err := l.original(a)
	if err != nil {
		return err
	}
	l.media <- struct{}{}
	defer func() { <-l.media }()

	work, err := os.MkdirTemp(filepath.Join(l.data, "tmp"), "preview-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	result := filepath.Join(work, "preview.jpg")
	if err := tools.picture(source, a.Mime, size, result); err != nil {
		return err
	}
	return os.Rename(result, target)
}

func (programs) picture(from, mime string, size int, to string) error {
	if strings.HasPrefix(mime, "video/") {
		frame := to + ".frame.png"
		defer os.Remove(frame)
		if err := run("ffmpeg", "-v", "error", "-i", from, "-vf", toSDR, "-frames:v", "1", frame); err != nil {
			return err
		}
		from = frame
	}
	return run("vipsthumbnail", from, "--size", fmt.Sprintf("%dx%d>", size, size), "--output-profile", "srgb", "-o", to+"[Q=82,keep=none]")
}

func run(name string, args ...string) error {
	output, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, output)
	}
	return nil
}
