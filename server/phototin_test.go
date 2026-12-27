package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

const (
	testPassword = "correct horse battery"
	testKey      = "test-key"
)

// alex is the first account of every test library.
func alex(library *Library) Account {
	return Account{Library: library, User: User{ID: 1, Name: "Alex", IsAdmin: true}}
}

func newServer(t *testing.T) (*Library, http.Handler) {
	t.Helper()
	library, err := OpenLibrary(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	user, err := library.SetUp("Alex", testPassword)
	if err := errors.Join(err, library.saveSession(testKey, user.ID, "test", true)); err != nil {
		t.Fatal(err)
	}
	return library, NewHandler(library, NewChecker(library))
}

func makeMedia(t *testing.T, name string, tags ...string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	mustRun(t, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=s=640x480:d=1", "-frames:v", "10", "-update", "1", path)
	if len(tags) > 0 {
		mustRun(t, "exiftool", append(tags, "-q", "-overwrite_original", path)...)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustRun(t *testing.T, name string, args ...string) {
	t.Helper()
	if output, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v: %s", name, err, output)
	}
}

func call(handler http.Handler, method, path string, body io.Reader) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, body)
	request.Header.Set("Authorization", "Bearer "+testKey)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func expect(t *testing.T, response *httptest.ResponseRecorder, status int) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("got %d, want %d: %s", response.Code, status, response.Body)
	}
}

func uploadAsset(t *testing.T, handler http.Handler, data []byte) Asset {
	t.Helper()
	response := call(handler, "POST", "/api/assets?name=test", bytes.NewReader(data))
	expect(t, response, http.StatusCreated)
	var asset Asset
	if err := json.Unmarshal(response.Body.Bytes(), &asset); err != nil {
		t.Fatal(err)
	}
	return asset
}

func TestPhotoRoundTrip(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	data := makeMedia(t, "photo.jpg", "-DateTimeOriginal=2024:06:01 23:30:00", "-OffsetTimeOriginal=-10:00",
		"-GPSLatitude=33.5", "-GPSLatitudeRef=S", "-GPSLongitude=70.25", "-GPSLongitudeRef=W", "-Model=iPhone")
	asset := uploadAsset(t, handler, data)

	if asset.TakenAt != "2024-06-01T23:30:00" || asset.Camera != "iPhone" {
		t.Errorf("wrong metadata: %+v", asset)
	}
	if asset.Latitude == nil || *asset.Latitude != -33.5 || *asset.Longitude != -70.25 {
		t.Errorf("wrong location: %+v", asset)
	}
	if files, _ := filepath.Glob(filepath.Join(library.photos, "2024/20240601-233000_*.jpg")); len(files) != 1 {
		t.Errorf("not filed under its year: %v", files)
	}
	original := call(handler, "GET", "/api/assets/"+asset.ID+"/original", nil)
	if !bytes.Equal(original.Body.Bytes(), data) {
		t.Error("the stored original differs from the upload")
	}
	expect(t, call(handler, "GET", "/api/assets/"+asset.ID+"/preview/view", nil), http.StatusOK)
	expect(t, call(handler, "POST", "/api/assets", bytes.NewReader(data)), http.StatusOK)
}

func TestVideo(t *testing.T) {
	t.Parallel()
	_, handler := newServer(t)
	data := makeMedia(t, "clip.mov", "-Keys:CreationDate=2023:12:31 23:59:00-10:00")
	asset := uploadAsset(t, handler, data)
	if asset.TakenAt != "2023-12-31T23:59:00" || asset.Duration == 0 {
		t.Errorf("wrong metadata: %+v", asset)
	}
	expect(t, call(handler, "GET", "/api/assets/"+asset.ID+"/preview/thumb", nil), http.StatusOK)
}

func TestRejectsOtherFiles(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	expect(t, call(handler, "POST", "/api/assets", strings.NewReader("just text")), http.StatusUnsupportedMediaType)
	expect(t, call(handler, "POST", "/api/assets", strings.NewReader("")), http.StatusUnsupportedMediaType)
	expect(t, call(handler, "POST", "/api/assets", strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg"/>`)), http.StatusUnsupportedMediaType)
	assertNoTempFiles(t, library)
}

func TestInterruptedUploadLeavesNothing(t *testing.T) {
	t.Parallel()
	library, _ := newServer(t)
	half := io.MultiReader(strings.NewReader("half a photo"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, _, err := alex(library).Upload(half, "", time.Now()); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("unexpected error: %v", err)
	}
	assertNoTempFiles(t, library)
}

func TestTrash(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	asset := uploadAsset(t, handler, makeMedia(t, "photo.jpg"))
	path := "/api/assets/" + asset.ID

	expect(t, call(handler, "DELETE", "/api/trash", nil), http.StatusNoContent)
	expect(t, call(handler, "GET", path, nil), http.StatusOK)

	expect(t, call(handler, "PATCH", path, strings.NewReader(`{"trashed":true}`)), http.StatusOK)
	months := call(handler, "GET", "/api/months", nil)
	if strings.TrimSpace(months.Body.String()) != "[]" {
		t.Errorf("trashed photo still in library: %s", months.Body)
	}

	expect(t, call(handler, "DELETE", "/api/trash", nil), http.StatusNoContent)
	expect(t, call(handler, "GET", path, nil), http.StatusNotFound)
	files, _ := filepath.Glob(filepath.Join(library.photos, "[0-9]*/*"))
	if len(files) != 0 {
		t.Errorf("files left behind: %v", files)
	}
}

func TestImports(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	importer := NewImporter(library)
	folder := filepath.Join(library.photos, imports)
	scan := func(times int) {
		for range times {
			if err := importer.scan(); err != nil {
				t.Fatal(err)
			}
		}
	}
	drop := func(name string, data []byte) string {
		path := filepath.Join(folder, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, 0o644)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	photo := makeMedia(t, "photo.jpg", "-DateTimeOriginal=2019:05:04 10:00:00")
	existing := filepath.Join(library.photos, "Holiday", "keep.jpg")
	if err := errors.Join(os.Mkdir(filepath.Dir(existing), 0o755), os.WriteFile(existing, photo, 0o644)); err != nil {
		t.Fatal(err)
	}

	dropped := drop("old/IMG_1.jpg", photo[:len(photo)/2])
	scan(1)
	drop("old/IMG_1.jpg", photo)
	scan(1)
	if !exists(dropped) {
		t.Fatal("imported a file that was still being copied")
	}
	notes := drop("notes.txt", []byte("just text"))
	hidden := drop(".partial.jpg", photo)
	scan(2)

	assets, _ := alex(library).List(Filter{View: "library"})
	if len(assets) != 1 || assets[0].Name != "IMG_1.jpg" || !strings.HasPrefix(assets[0].Path, "2019/") {
		t.Fatalf("wrong import: %+v", assets)
	}
	albums, _ := alex(library).Albums()
	if len(albums) != 1 || albums[0].Name != "old" || albums[0].Count != 1 {
		t.Errorf("import folder did not become an album: %+v", albums)
	}
	if exists(dropped) || !exists(notes) || !exists(hidden) || !exists(existing) {
		t.Error("moved the wrong files")
	}

	expect(t, call(handler, "PATCH", "/api/assets/"+assets[0].ID, strings.NewReader(`{"trashed":true}`)), http.StatusOK)
	drop("again.jpg", photo)
	scan(2)
	if again, _ := alex(library).List(Filter{View: "library"}); len(again) != 1 || exists(filepath.Join(folder, "again.jpg")) {
		t.Error("importing a trashed photo should restore it")
	}

	original := library.OriginalPath(assets[0])
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	drop("heal.jpg", photo)
	scan(2)
	if !exists(original) {
		t.Error("a missing original was not replaced")
	}
}

func TestAlbumFor(t *testing.T) {
	t.Parallel()
	folders := map[string]string{
		"Hawaii": "Hawaii", "Hawaii 2024": "Hawaii 2024", "Été": "Été",
		imports: "", "2024": "", "2024-05": "", "100APPLE": "",
	}
	for folder, want := range folders {
		if got := albumFor(folder); got != want {
			t.Errorf("albumFor(%q) = %q, want %q", folder, got, want)
		}
	}
}

func TestAlbums(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	asset := uploadAsset(t, handler, makeMedia(t, "photo.jpg"))
	name := func(name string) io.Reader { return strings.NewReader(`{"name":"` + name + `"}`) }

	expect(t, call(handler, "POST", "/api/albums", name(" ")), http.StatusBadRequest)
	expect(t, call(handler, "POST", "/api/albums", name("Trip")), http.StatusCreated)
	expect(t, call(handler, "POST", "/api/albums", name("Other")), http.StatusCreated)
	expect(t, call(handler, "PATCH", "/api/albums/2", name("Trip")), http.StatusConflict)
	expect(t, call(handler, "PUT", "/api/albums/9/assets/"+asset.ID, nil), http.StatusNotFound)
	for range 2 {
		expect(t, call(handler, "PUT", "/api/albums/1/assets/"+asset.ID, nil), http.StatusNoContent)
	}

	if inside, _ := alex(library).List(Filter{View: "library", Album: 1}); len(inside) != 1 {
		t.Errorf("album holds %d photos", len(inside))
	}
	if inside, _ := alex(library).List(Filter{View: "library", Album: 2}); len(inside) != 0 {
		t.Error("photo is in the wrong album")
	}
	expect(t, call(handler, "DELETE", "/api/albums/1", nil), http.StatusNoContent)
	expect(t, call(handler, "GET", "/api/assets/"+asset.ID, nil), http.StatusOK)
}

func TestFileCheck(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	checker := NewChecker(library)
	data := makeMedia(t, "photo.jpg")
	asset, _ := alex(library).Get(uploadAsset(t, handler, data).ID)
	check := func() Status {
		if _, err := library.db.Exec(`DELETE FROM checks; UPDATE assets SET created_at = '2020-01-01 00:00:00'`); err != nil {
			t.Fatal(err)
		}
		if err := checker.checkAll(); err != nil {
			t.Fatal(err)
		}
		status, err := alex(library).Status()
		if err != nil {
			t.Fatal(err)
		}
		return status
	}

	status := check()
	if len(status.Problems) != 0 || status.Unchecked != 0 || status.Photos != 1 || status.LastUpload == nil || status.Free == 0 {
		t.Errorf("unexpected status: %+v", status)
	}
	if err := os.WriteFile(library.OriginalPath(asset), data[:100], 0o644); err != nil {
		t.Fatal(err)
	}
	if status := check(); len(status.Problems) != 1 || status.Problems[0].Problem != "damaged" {
		t.Errorf("damage not found: %+v", status)
	}
	expect(t, call(handler, "POST", "/api/assets", bytes.NewReader(data)), http.StatusOK)
	if status := check(); len(status.Problems) != 0 {
		t.Errorf("uploading again did not repair it: %+v", status)
	}
}

const liveID = "3F2504E0-4F89-11D3-9A0C-0305E82C3301"

// makeLivePhoto adds the Apple maker note that links a still to its video.
func makeLivePhoto(t *testing.T, tags ...string) (still, video []byte) {
	t.Helper()
	note := "Apple iOS\x00\x00\x01MM\x00\x01" + "\x00\x11\x00\x02\x00\x00\x00\x25\x00\x00\x00\x20" + "\x00\x00\x00\x00" + liveID + "\x00"
	exif := "Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08" +
		"\x00\x01\x87\x69\x00\x04\x00\x00\x00\x01\x00\x00\x00\x1a\x00\x00\x00\x00" +
		"\x00\x01\x92\x7c\x00\x07\x00\x00\x00" + string(rune(len(note))) + "\x00\x00\x00\x2c\x00\x00\x00\x00" + note
	header := []byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}
	still = slices.Concat(header, []byte(exif), makeMedia(t, "photo.jpg", tags...)[2:])
	return still, makeMedia(t, "clip.mov", "-Keys:ContentIdentifier="+liveID)
}

func TestLivePhoto(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	still, video := makeLivePhoto(t)
	motion := uploadAsset(t, handler, video)
	count := func(view string) int {
		assets, err := alex(library).List(Filter{View: view})
		if err != nil {
			t.Fatal(err)
		}
		return len(assets)
	}
	if count("library") != 1 {
		t.Fatal("a video without its photo should be listed")
	}

	photo := uploadAsset(t, handler, still)
	edited := uploadAsset(t, handler, append(still, 0))
	paired, _ := alex(library).Get(photo.ID)
	if paired.Motion == nil || *paired.Motion != motion.ID || count("library") != 2 || count("videos") != 0 {
		t.Fatalf("not paired: %+v", paired)
	}

	trash := func(asset Asset) {
		expect(t, call(handler, "PATCH", "/api/assets/"+asset.ID, strings.NewReader(`{"trashed":true}`)), http.StatusOK)
	}
	trash(photo)
	expect(t, call(handler, "DELETE", "/api/trash", nil), http.StatusNoContent)
	expect(t, call(handler, "GET", "/api/assets/"+motion.ID+"/original", nil), http.StatusOK)

	trash(edited)
	if count("trash") != 1 || count("library") != 0 {
		t.Error("the video should follow its photo into the trash")
	}
	expect(t, call(handler, "DELETE", "/api/trash", nil), http.StatusNoContent)
	expect(t, call(handler, "GET", "/api/assets/"+motion.ID, nil), http.StatusNotFound)
}

func TestSearchAndMap(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	honolulu := uploadAsset(t, handler, makeMedia(t, "photo.jpg", "-DateTimeOriginal=2024:06:01 12:00:00", "-Model=iPhone 15 Pro",
		"-GPSLatitude=21.307", "-GPSLatitudeRef=N", "-GPSLongitude=157.858", "-GPSLongitudeRef=W"))
	uploadAsset(t, handler, makeMedia(t, "clip.mov", "-Keys:CreationDate=2023:12:31 23:59:00-10:00"))
	if honolulu.Place != "Honolulu, Hawaii, United States" {
		t.Errorf("wrong place: %q", honolulu.Place)
	}

	counts := map[string]int{
		"": 2, "hawaii": 1, "Honolulu, Hawaii": 1, "iphone": 1, "june": 1, "Jun 2024": 1, "2023": 1, "2024-06": 1,
		"video": 1, "photos": 1, "hawaii video": 0, "%": 0, "_": 0, "live": 0, "trip": 0,
	}
	for search, want := range counts {
		found, err := alex(library).List(Filter{View: "library", Search: search})
		if err != nil || len(found) != want {
			t.Errorf("%q found %d, want %d (%v)", search, len(found), want, err)
		}
	}

	pins, _ := alex(library).Pins()
	if len(pins) != 1 || pins[0].ID != honolulu.ID {
		t.Errorf("wrong pins: %+v", pins)
	}
	inside := call(handler, "GET", "/api/assets?box=21.307,-157.858,21.307,-157.858", nil)
	outside := call(handler, "GET", "/api/assets?box=0,0,10,10", nil)
	if !strings.Contains(inside.Body.String(), honolulu.ID) || strings.TrimSpace(outside.Body.String()) != "[]" {
		t.Error("map area does not match")
	}
	expect(t, call(handler, "GET", "/api/assets?box=nope", nil), http.StatusBadRequest)
}

func TestFillsMetadataForOlderAssets(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	still, video := makeLivePhoto(t, "-GPSLatitude=48.85", "-GPSLatitudeRef=N", "-GPSLongitude=2.35", "-GPSLongitudeRef=E")
	uploadAsset(t, handler, video)
	photo := uploadAsset(t, handler, still)
	if _, err := library.db.Exec(`UPDATE assets SET live_id = NULL, place = ''`); err != nil {
		t.Fatal(err)
	}
	if err := library.FillMetadata(); err != nil {
		t.Fatal(err)
	}
	if photo, _ := alex(library).Get(photo.ID); photo.Motion == nil {
		t.Errorf("not paired: %+v", photo)
	}
}

func TestSharing(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	video := uploadAsset(t, handler, makeMedia(t, "clip.mov", "-Keys:GPSCoordinates=21.3, -157.8, 0", "-Keys:Model=iPhone"))
	photo := uploadAsset(t, handler, makeMedia(t, "photo.jpg", "-GPSLatitude=21.3", "-GPSLatitudeRef=N", "-GPSLongitude=157.8", "-GPSLongitudeRef=W"))
	private := uploadAsset(t, handler, makeMedia(t, "other.jpg", "-Model=Other"))
	if video.Latitude == nil || photo.Latitude == nil {
		t.Fatal("samples need a location")
	}

	share, err := alex(library).CreateShare("Trip", []string{video.ID, photo.ID}, 7)
	if err != nil {
		t.Fatal(err)
	}
	visit := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("GET", path, nil))
		return recorder
	}
	base := "/shared/" + share.Token
	expect(t, visit("/s/"+share.Token), http.StatusOK)
	expect(t, visit(base), http.StatusOK)
	expect(t, visit(base+"/"+private.ID+"/view"), http.StatusNotFound)
	expect(t, visit(base+"/"+photo.ID+"/original"), http.StatusNotFound)
	expect(t, visit("/shared/guess/"+photo.ID+"/view"), http.StatusNotFound)
	expect(t, visit("/api/assets/"+photo.ID+"/original"), http.StatusUnauthorized)

	for _, path := range []string{"/" + video.ID + "/video", "/" + photo.ID + "/view"} {
		response := visit(base + path)
		expect(t, response, http.StatusOK)
		file := filepath.Join(t.TempDir(), "shared")
		if err := os.WriteFile(file, response.Body.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		meta, err := readMetadata(file)
		if err != nil || meta.GPSLatitude != nil || meta.Model != "" {
			t.Errorf("%s gives away metadata: %+v (%v)", path, meta, err)
		}
	}

	expect(t, call(handler, "PATCH", "/api/assets/"+photo.ID, strings.NewReader(`{"trashed":true}`)), http.StatusOK)
	expect(t, visit(base+"/"+photo.ID+"/view"), http.StatusNotFound)
	if _, err := library.db.Exec(`UPDATE shares SET expires_at = '2020-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	expect(t, visit(base), http.StatusNotFound)
	expect(t, visit(base+"/"+video.ID+"/video"), http.StatusNotFound)
}

func TestDownloadZip(t *testing.T) {
	t.Parallel()
	_, handler := newServer(t)
	still, motion := makeLivePhoto(t)
	uploadAsset(t, handler, motion)
	live := uploadAsset(t, handler, still)
	other := uploadAsset(t, handler, makeMedia(t, "photo.jpg"))

	request := httptest.NewRequest("POST", "/api/download", strings.NewReader("ids="+live.ID+","+other.ID))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Authorization", "Bearer "+testKey)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	expect(t, response, http.StatusOK)

	archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, file := range archive.File {
		names[file.Name] = true
	}
	if len(names) != 3 {
		t.Errorf("want the photo, its video and the other photo: %v", names)
	}
}

func TestMemories(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	uploadAsset(t, handler, makeMedia(t, "a.jpg", "-DateTimeOriginal=2023:12:22 09:00:00"))
	uploadAsset(t, handler, makeMedia(t, "b.jpg", "-DateTimeOriginal=2023:12:23 09:00:00"))
	uploadAsset(t, handler, makeMedia(t, "c.jpg", "-DateTimeOriginal=2026:12:22 09:00:00"))
	memories, err := alex(library).Memories("2026-12-22")
	if err != nil || len(memories) != 1 || memories[0].Day != "2023-12-22" || memories[0].Count != 1 {
		t.Errorf("wrong memories: %+v (%v)", memories, err)
	}
	if found, _ := alex(library).List(Filter{View: "library", Day: "2023-12-22"}); len(found) != 1 {
		t.Errorf("wrong day: %+v", found)
	}
}

func TestSimilar(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	resize := func(filter string) []byte {
		path := filepath.Join(t.TempDir(), "photo.jpg")
		mustRun(t, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=s=1200x900:d=1", "-vf", filter, "-frames:v", "1", path)
		data, _ := os.ReadFile(path)
		return data
	}
	large := uploadAsset(t, handler, resize("null"))
	small := uploadAsset(t, handler, resize("scale=600:450"))
	uploadAsset(t, handler, resize("hflip"))
	uploadAsset(t, handler, resize("hue=h=90"))
	groups := func() [][]Asset {
		if err := library.fingerprintAll(); err != nil {
			t.Fatal(err)
		}
		found, err := alex(library).Similar()
		if err != nil {
			t.Fatal(err)
		}
		return found
	}

	found := groups()
	if len(found) != 1 || len(found[0]) != 2 || found[0][0].ID != large.ID || found[0][1].ID != small.ID {
		t.Fatalf("wrong groups: %+v", found)
	}
	if err := alex(library).MarkReviewed([]string{large.ID, small.ID}); err != nil {
		t.Fatal(err)
	}
	if found := groups(); len(found) != 0 {
		t.Error("a reviewed group should stay hidden")
	}
	uploadAsset(t, handler, resize("scale=800:600"))
	if found := groups(); len(found) != 1 || len(found[0]) != 3 {
		t.Errorf("a new copy should bring the group back: %+v", found)
	}
}

func TestEdit(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	first := uploadAsset(t, handler, makeMedia(t, "a.jpg", "-DateTimeOriginal=2020:01:01 10:00:00"))
	second := uploadAsset(t, handler, makeMedia(t, "b.jpg", "-DateTimeOriginal=2020:01:01 10:05:00"))
	edit := func(body string) {
		t.Helper()
		ids := `{"ids":["` + second.ID + `","` + first.ID + `"],`
		expect(t, call(handler, "POST", "/api/edit", strings.NewReader(ids+body+"}")), http.StatusNoContent)
	}
	verify := func(id, takenAt, place string, edited bool) {
		t.Helper()
		asset, err := alex(library).Get(id)
		if err != nil || asset.TakenAt != takenAt || asset.Place != place || asset.Edited != edited {
			t.Errorf("got %s %q edited=%v, want %s %q (%v)", asset.TakenAt, asset.Place, asset.Edited, takenAt, place, err)
		}
		if !strings.HasPrefix(asset.Path, takenAt[:4]+"/") || library.findProblem(asset) != "" {
			t.Errorf("wrong or changed file: %s", asset.Path)
		}
	}
	const honolulu = "Honolulu, Hawaii, United States"

	edit(`"takenAt":"1985-07-04T12:00:00","keepSpacing":true`)
	verify(first.ID, "1985-07-04T12:00:00", "", true)
	verify(second.ID, "1985-07-04T12:05:00", "", true)

	edit(`"latitude":21.307,"longitude":-157.858`)
	verify(second.ID, "1985-07-04T12:05:00", honolulu, true)
	edit(`"takenAt":"1990-01-01T00:00:00"`)
	verify(first.ID, "1990-01-01T00:00:00", honolulu, true)
	verify(second.ID, "1990-01-01T00:00:00", honolulu, true)
	edit(`"clearLocation":true`)
	verify(first.ID, "1990-01-01T00:00:00", "", true)

	for range 2 {
		edit(`"revert":true`)
		verify(first.ID, "2020-01-01T10:00:00", "", false)
		verify(second.ID, "2020-01-01T10:05:00", "", false)
	}
	for _, bad := range []string{`"takenAt":"yesterday"`, `"takenAt":"0001-01-01T00:00:00"`, `"latitude":91,"longitude":0`, `"latitude":5`} {
		body := strings.NewReader(`{"ids":["` + first.ID + `"],` + bad + "}")
		expect(t, call(handler, "POST", "/api/edit", body), http.StatusBadRequest)
	}
}

func TestEditIgnoresLiveVideoTime(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	still, video := makeLivePhoto(t, "-DateTimeOriginal=2024:06:01 12:00:03")
	motion := uploadAsset(t, handler, video)
	photo := uploadAsset(t, handler, still)
	set := Edit{IDs: []string{motion.ID}, TakenAt: "2024-06-01T12:00:00"}
	if err := errors.Join(alex(library).Edit(set), alex(library).Edit(Edit{IDs: []string{photo.ID}, TakenAt: "2000-01-01T00:00:00", KeepSpacing: true})); err != nil {
		t.Fatal(err)
	}
	if photo, _ := alex(library).Get(photo.ID); photo.TakenAt != "2000-01-01T00:00:00" {
		t.Errorf("shifted by its video: %s", photo.TakenAt)
	}
}

func TestFindPlaces(t *testing.T) {
	t.Parallel()
	first := map[string]string{
		"paris": "Paris, Ile-de-France, France", "paris texas": "Paris, Texas, United States",
		"Portland, Maine": "Portland, Maine, United States", "honol": "Honolulu, Hawaii, United States",
	}
	for search, want := range first {
		if found := findPlaces(search); len(found) == 0 || found[0].Label != want {
			t.Errorf("%q found %+v", search, found)
		}
	}
	if len(findPlaces("")) != 0 || len(findPlaces("zzzzz")) != 0 {
		t.Error("found places for nothing")
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestAuth(t *testing.T) {
	t.Parallel()
	_, handler := newServer(t)
	send := func(method, path, form string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(form))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	const good = "name=alex&password=correct+horse+battery"
	expect(t, send("GET", "/api/months", ""), http.StatusUnauthorized)
	expect(t, send("OPTIONS", "/api/assets", ""), http.StatusNotImplemented)
	expect(t, send("POST", "/api/login", "name=alex&password=wrong"), http.StatusForbidden)
	expect(t, send("POST", "/api/login", "name=nobody&password=wrong"), http.StatusForbidden)
	expect(t, send("POST", "/api/login?"+good, ""), http.StatusForbidden)
	expect(t, send("POST", "/api/setup", "name=mallory&password=correct+horse+battery&code=x"), http.StatusConflict)

	expect(t, send("POST", "/api/login", "name=alex&password=wrong&device=iPhone"), http.StatusForbidden)
	app := send("POST", "/api/login", good+"&device=iPhone")
	expect(t, app, http.StatusCreated)
	if len(app.Result().Cookies()) != 0 || !strings.Contains(app.Body.String(), `"session"`) {
		t.Errorf("an app should get a key, not a cookie: %s", app.Body)
	}

	response := send("POST", "/api/login", good)
	expect(t, response, http.StatusNoContent)
	cookie := response.Result().Cookies()[0]
	expect(t, send("GET", "/api/months", "", cookie), http.StatusOK)

	expect(t, send("PUT", "/api/password", "current=wrong&password=a+brand+new+password", cookie), http.StatusForbidden)
	expect(t, send("PUT", "/api/password", "current=correct+horse+battery&password=short", cookie), http.StatusBadRequest)
	response = send("PUT", "/api/password", "current=correct+horse+battery&password=a+brand+new+password", cookie)
	expect(t, response, http.StatusNoContent)
	expect(t, send("GET", "/api/months", "", cookie), http.StatusUnauthorized)
	expect(t, send("POST", "/api/login", good), http.StatusForbidden)

	cookie = response.Result().Cookies()[0]
	expect(t, call(handler, "GET", "/api/months", nil), http.StatusOK) // upload keys survive
	expect(t, send("POST", "/api/logout", "", cookie), http.StatusNoContent)
	expect(t, send("GET", "/api/months", "", cookie), http.StatusUnauthorized)
}

func TestCodeMatchesStandard(t *testing.T) {
	secret := base32Secret.EncodeToString([]byte("12345678901234567890")) // from RFC 6238
	for seconds, want := range map[int64]string{59: "287082", 1111111109: "081804", 20000000000: "353130"} {
		if got := totpCode(secret, seconds/codePeriod); got != want {
			t.Errorf("at %d got %s, want %s", seconds, got, want)
		}
	}
}

func TestCodes(t *testing.T) {
	t.Parallel()
	library, _ := newServer(t)
	account := alex(library)
	logIn := func(code string) error {
		_, err := library.LogIn("alex", testPassword, code)
		return err
	}
	wants := func(got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	setup, err := account.StartCodes()
	if err != nil {
		t.Fatal(err)
	}
	wants(logIn(""), nil) // not in force until confirmed
	_, err = account.ConfirmCodes("000000")
	wants(err, ErrWrongCode)
	step := time.Now().Unix() / codePeriod
	recovery, err := account.ConfirmCodes(totpCode(setup.Secret, step))
	if err != nil || len(recovery) != recoveryCodeCount {
		t.Fatalf("not confirmed: %v %v", recovery, err)
	}

	wants(logIn(""), ErrNeedsCode)
	wants(logIn(totpCode(setup.Secret, step)), ErrWrongCode) // already used to confirm
	wants(logIn(totpCode(setup.Secret, step+1)), nil)
	wants(logIn(strings.ToLower(recovery[0])), nil)
	wants(logIn(recovery[0]), ErrWrongCode)
	_, err = library.LogIn("alex", "wrong password", recovery[1])
	wants(err, ErrBadLogin)
	for range maxWrongCodes - 1 {
		wants(logIn("000000"), ErrWrongCode)
	}
	wants(logIn(recovery[1]), ErrTooManyCodes)

	if err := library.ResetSignIn(1, "a brand new password"); err != nil {
		t.Fatal(err)
	}
	_, err = library.LogIn("alex", "a brand new password", "")
	wants(err, nil)
}

func TestUploadKeysCannotChangeSignIn(t *testing.T) {
	t.Parallel()
	_, handler := newServer(t)
	for _, route := range []string{"GET /api/devices", "DELETE /api/devices/1", "DELETE /api/other-devices", "POST /api/keys", "PUT /api/password", "PUT /api/name", "POST /api/codes/start", "POST /api/codes/confirm",
		"POST /api/codes/remove", "POST /api/passkeys/start", "POST /api/passkeys/finish", "DELETE /api/passkeys/1", "POST /api/people", "PUT /api/people/1/password"} {
		method, path, _ := strings.Cut(route, " ")
		if response := call(handler, method, path, nil); response.Code != http.StatusForbidden {
			t.Errorf("%s returned %d", route, response.Code)
		}
	}
}

func TestDatabaseBackup(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	photo := uploadAsset(t, handler, makeMedia(t, "photo.jpg"))
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	keep := filepath.Join(library.photos, backupFolder, "my-own-copy.db")
	for day := range backupsToKeep + 3 {
		if err := library.backUp(start.AddDate(0, 0, day)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keep, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	backups, _ := library.backups()
	if len(backups) != backupsToKeep || !strings.HasSuffix(backups[0], "phototin-2026-01-04.db") || !exists(keep) {
		t.Errorf("kept the wrong copies: %v", backups)
	}

	copied, err := os.ReadFile(backups[len(backups)-1])
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "phototin.db"), copied, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenLibrary(library.photos, data)
	if err != nil {
		t.Fatal(err)
	}
	asset, err := alex(restored).Get(photo.ID)
	if err != nil || restored.findProblem(asset) != "" {
		t.Errorf("restore lost the photo: %v", err)
	}
	if _, err := restored.LogIn("Alex", testPassword, ""); err != nil {
		t.Errorf("restore lost the account: %v", err)
	}
}

func TestStorageLimit(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	sam, asSam := family(t, library, handler)
	first, second := makeMedia(t, "a.jpg", "-Model=A"), makeMedia(t, "b.jpg", "-Model=B")
	account := Account{Library: library, User: sam}
	limit := func(size int) {
		t.Helper()
		bytes := int64(size)
		if err := library.SetLimit(sam.ID, &bytes); err != nil {
			t.Fatal(err)
		}
	}
	upload := func(data []byte, status int) {
		t.Helper()
		expect(t, asSam("POST", "/api/assets", string(data)), status)
	}

	limit(len(first) - 1)
	upload(first, http.StatusInsufficientStorage)
	limit(len(first) + len(second) - 1)
	upload(first, http.StatusCreated)
	upload(second, http.StatusInsufficientStorage)
	upload(first, http.StatusOK) // already stored, so the Shortcut still succeeds
	assertNoTempFiles(t, library)
	if status, _ := account.Status(); status.Free != int64(len(second)-1) || status.Limit == nil {
		t.Errorf("wrong room left: %+v", status)
	}

	if status, _ := account.Status(); status.Total != int64(len(first)+len(second)-1) || status.PhotoBytes != int64(len(first)) {
		t.Errorf("wrong parts: %+v", status)
	}

	importer := NewImporter(library)
	dropped := filepath.Join(library.importsFolder(sam), "b.jpg")
	if err := os.WriteFile(dropped, second, 0o644); err != nil {
		t.Fatal(err)
	}
	scanTwice := func() {
		if err := errors.Join(importer.scan(), importer.scan()); err != nil {
			t.Fatal(err)
		}
	}
	scanTwice()
	if !exists(dropped) {
		t.Fatal("an import that does not fit must stay where it is")
	}

	mine, _ := account.List(Filter{View: "library"})
	expect(t, asSam("PATCH", "/api/assets/"+mine[0].ID, `{"trashed":true}`), http.StatusOK)
	if status, _ := account.Status(); status.TrashBytes != int64(len(first)) || status.PhotoBytes != 0 {
		t.Errorf("trash not counted apart: %+v", status)
	}
	scanTwice()
	if !exists(dropped) {
		t.Fatal("the trash still takes up room")
	}
	expect(t, asSam("DELETE", "/api/trash", ""), http.StatusNoContent)
	scanTwice()
	if exists(dropped) {
		t.Error("imported nothing after making room")
	}

	limit(1) // below what is stored: nothing is removed
	if mine, _ := account.List(Filter{View: "library"}); len(mine) != 1 {
		t.Error("lowering a limit removed a photo")
	}
	if err := library.SetLimit(sam.ID, nil); err != nil {
		t.Fatal(err)
	}
	upload(first, http.StatusCreated)

	if err := library.SetLimit(1, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("admins have no limit: %v", err)
	}
	expect(t, asSam("PUT", "/api/people/2/limit", ""), http.StatusForbidden)
	if body := asSam("GET", "/api/people", "").Body.String(); strings.Contains(body, "used") {
		t.Errorf("Sam can see what others store: %s", body)
	}
	for text, valid := range map[string]bool{"": true, "50": true, "0.5": true, "0": false, "-1": false, "lots": false, "NaN": false, "1e99": false} {
		if _, err := parseLimit(text); (err == nil) != valid {
			t.Errorf("%q: %v", text, err)
		}
	}
}

// browser returns form requests signed in as Alex, or as nobody.
func browser(t *testing.T, library *Library, handler http.Handler) func(method, path, form string, signedIn bool) *httptest.ResponseRecorder {
	t.Helper()
	if err := library.saveSession("browser", 1, "", false); err != nil {
		t.Fatal(err)
	}
	return func(method, path, form string, signedIn bool) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(form))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("Origin", "http://photos.home:8080")
		if signedIn {
			request.AddCookie(&http.Cookie{Name: cookieName, Value: "browser"})
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
}

func codeFrom(t *testing.T, response *httptest.ResponseRecorder, page string) string {
	t.Helper()
	expect(t, response, http.StatusCreated)
	var link TicketLink
	if err := json.Unmarshal(response.Body.Bytes(), &link); err != nil {
		t.Fatal(err)
	}
	_, code, found := strings.Cut(link.Link, "/#"+page+"/")
	if !found || !strings.HasPrefix(link.QR, "data:image/png") {
		t.Fatalf("wrong link: %s", link.Link)
	}
	return code
}

func TestSecondCopy(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	first := uploadAsset(t, handler, makeMedia(t, "a.jpg", "-Model=A"))
	second := uploadAsset(t, handler, makeMedia(t, "b.jpg", "-Model=B"))
	state := func(want string, copied int) {
		t.Helper()
		if err := library.copyAll(); err != nil {
			t.Fatal(err)
		}
		status, err := library.CopyStatus()
		if err != nil || status.State != want || status.Copied != copied {
			t.Errorf("got %+v, want %s with %d copied (%v)", status, want, copied, err)
		}
	}
	find := func(asset Asset) Asset {
		t.Helper()
		found, err := library.find(asset.ID)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	copyOf := func(asset Asset) string { return filepath.Join(library.copyFolder, find(asset).Path) }
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	library.copyFolder = "/dev/null"
	state(copyUnavailable, 0)
	if err := library.StartCopy(); !errors.Is(err, errNoCopyFolder) {
		t.Errorf("started without a drive: %v", err)
	}
	library.copyFolder = t.TempDir()
	state(copyReady, 0)
	if left, _ := os.ReadDir(library.copyFolder); len(left) != 0 {
		t.Errorf("wrote before being asked: %v", left)
	}
	if err := errors.Join(library.backUp(time.Now()), library.StartCopy()); err != nil {
		t.Fatal(err)
	}
	state(copyOn, 2)
	for _, asset := range []Asset{first, second} {
		if found, err := inspect(copyOf(asset)); err != nil || found.hash != asset.Hash {
			t.Errorf("bad copy: %v", err)
		}
	}
	if copied, _ := backupsIn(library.copyFolder); len(copied) != 1 {
		t.Errorf("database copy is missing: %v", copied)
	}

	// The original is damaged: the check repairs it, and the damage does not spread.
	write(library.OriginalPath(find(first)), "damaged")
	if _, err := library.db.Exec(`UPDATE assets SET created_at = '2020-01-01 00:00:00'; DELETE FROM copies WHERE path = ?`, find(first).Path); err != nil {
		t.Fatal(err)
	}
	write(copyOf(second), "damaged copy")
	if _, err := library.db.Exec(`UPDATE copies SET checked_at = '2020-01-01 00:00:00'`); err != nil {
		t.Fatal(err)
	}
	if err := NewChecker(library).checkAll(); err != nil {
		t.Fatal(err)
	}
	if problems, _ := alex(library).Problems(); len(problems) != 0 || library.findProblem(find(first)) != "" {
		t.Errorf("not repaired: %+v", problems)
	}
	state(copyOn, 1) // notices the damaged copy
	state(copyOn, 2) // and replaces it
	if found, _ := inspect(copyOf(second)); found.hash != second.Hash {
		t.Error("the damaged copy was not replaced")
	}

	// Deleted photos stay on the copy for a while.
	kept := copyOf(second)
	if _, err := alex(library).Update(second.ID, Changes{Trashed: new(true)}); err != nil {
		t.Fatal(err)
	}
	if err := alex(library).EmptyTrash(); err != nil {
		t.Fatal(err)
	}
	state(copyOn, 1)
	if !exists(kept) {
		t.Error("deleted from the copy too early")
	}
	if _, err := library.db.Exec(`UPDATE copies SET deleted_at = '2020-01-01 00:00:00' WHERE deleted_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	state(copyOn, 1)
	if exists(kept) {
		t.Error("never deleted from the copy")
	}

	// Unplugged: nothing is written into the empty folder that is left.
	drive := library.copyFolder
	library.copyFolder = t.TempDir()
	third := uploadAsset(t, handler, makeMedia(t, "c.jpg", "-Model=C"))
	state(copyDisconnected, 1)
	if left, _ := os.ReadDir(library.copyFolder); len(left) != 0 {
		t.Errorf("wrote without the drive: %v", left)
	}
	write(filepath.Join(library.copyFolder, copyMarker), "someone else's")
	state(copyDifferent, 1)
	library.copyFolder = drive
	state(copyOn, 2)
	if !exists(copyOf(third)) {
		t.Error("did not catch up")
	}
}

func makeZip(t *testing.T, files map[string][]byte) []byte {
	return makeOrderedZip(t, files, slices.Sorted(maps.Keys(files)))
}

func makeOrderedZip(t *testing.T, files map[string][]byte, order []string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for _, name := range order {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		entry.Write(files[name])
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func googleJSON(title string, taken time.Time, extra string) []byte {
	return fmt.Appendf(nil, `{"title":%q,"photoTakenTime":{"timestamp":"%d"},"geoData":{"latitude":0.0,"longitude":0.0}%s}`, title, taken.Unix(), extra)
}

// importZip uploads a zip and runs the importer the way the server does.
func importZip(t *testing.T, library *Library, handler http.Handler, importer *Importer, name string, data []byte) ArchiveProgress {
	t.Helper()
	expect(t, call(handler, "POST", "/api/archives?name="+name, bytes.NewReader(data)), http.StatusAccepted)
	importer.trust(<-library.arrived)
	if err := importer.scan(); err != nil {
		t.Fatal(err)
	}
	return library.archives.read(1)
}

func TestGoogleTakeout(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	importer := NewImporter(library)
	noDate, live := makeMedia(t, "scan.jpg", "-Model=Scan"), makeMedia(t, "clip.mp4")
	withDate := makeMedia(t, "phone.jpg", "-DateTimeOriginal=2019:05:03 18:00:00")
	edited, late := makeMedia(t, "edited.jpg", "-Model=Edited"), makeMedia(t, "late.jpg", "-Model=Late")
	const year = "Takeout/Google Photos/Photos from 2004/"
	taken := time.Date(2004, 7, 4, 12, 30, 0, 0, time.Local)

	progress := importZip(t, library, handler, importer, "takeout-001.zip", makeZip(t, map[string][]byte{
		year + "scan.jpg":                           noDate,
		year + "scan.jpg.supplemental-metada.json":  googleJSON("scan.jpg", taken, `,"favorited":true`),
		year + "scan-edited.jpg":                    edited,
		year + "scan.MP4":                           live,
		year + "late(1).jpg":                        late,
		year + "phone.jpg":                          withDate,
		year + "phone.jpg.json":                     googleJSON("phone.jpg", taken.AddDate(1, 0, 0), ""),
		year + "metadata.json":                      []byte(`{"title":"Photos from 2004"}`),
		"Takeout/Google Photos/Beach/metadata.json": []byte(`{"title":"Beach: 2004"}`),
		"Takeout/Google Photos/Beach/scan.jpg":      noDate,
		"Takeout/Google Photos/Trash/old.jpg":       makeMedia(t, "old.jpg", "-Model=Old"),
		"Takeout/archive_browser.html":              []byte("<html></html>"),
	}))
	if progress.Saved != 5 || progress.Duplicate != 1 || progress.Failed != 0 || progress.IsRunning || progress.Done != progress.Total {
		t.Errorf("wrong first count: %+v", progress)
	}
	find := func(name string) Asset {
		t.Helper()
		assets, _ := alex(library).List(Filter{View: "library", Search: name})
		index := slices.IndexFunc(assets, func(asset Asset) bool { return asset.Name == name })
		if index < 0 {
			t.Fatalf("%s is missing: %+v", name, assets)
		}
		return assets[index]
	}
	for _, name := range []string{"scan.jpg", "scan-edited.jpg", "scan.MP4"} {
		if asset := find(name); asset.TakenAt != "2004-07-04T12:30:00" || !strings.HasPrefix(asset.Path, "2004/") || asset.Edited || library.findProblem(asset) != "" {
			t.Errorf("%s has the wrong date: %+v", name, asset)
		}
	}
	if asset := find("scan.jpg"); !asset.Favorite {
		t.Error("lost a favorite")
	}
	if asset := find("phone.jpg"); asset.TakenAt != "2019-05-03T18:00:00" {
		t.Errorf("the photo's own date should win: %s", asset.TakenAt)
	}
	albums, _ := alex(library).Albums()
	if len(albums) != 1 || albums[0].Name != "Beach: 2004" || albums[0].Count != 1 {
		t.Errorf("wrong albums: %+v", albums)
	}

	// The note for a photo from the first zip only arrives in the second.
	if asset := find("late(1).jpg"); strings.HasPrefix(asset.TakenAt, "2004") {
		t.Fatal("knew the date too early")
	}
	importZip(t, library, handler, importer, "takeout-002.zip", makeZip(t, map[string][]byte{
		year + "late.jpg.supplemental-metadata(1).json": []byte(fmt.Sprintf(`{"title":"late.jpg","photoTakenTime":{"timestamp":"%d"},"geoData":{"latitude":21.307,"longitude":-157.858}}`, taken.Unix())),
	}))
	if asset := find("late(1).jpg"); asset.TakenAt != "2004-07-04T12:30:00" || asset.Place != "Honolulu, Hawaii, United States" {
		t.Errorf("late note was not used: %+v", asset)
	}
	if left, _ := os.ReadDir(filepath.Join(library.photos, imports)); len(left) != 0 {
		t.Errorf("zips left behind: %v", left)
	}
	assertNoTempFiles(t, library)
}

func TestTakeoutInAnyOrder(t *testing.T) {
	t.Parallel()
	const year, album = "Takeout/Google Photos/Photos from 2004/", "Takeout/Google Photos/Beach/"
	files := map[string][]byte{
		year + "a.jpg": makeMedia(t, "a.jpg"), year + "a.jpg.json": googleJSON("a.jpg", time.Date(2004, 7, 4, 12, 0, 0, 0, time.Local), ""),
		album + "metadata.json": []byte(`{"title":"Beach"}`),
	}
	files[album+"a.jpg"] = files[year+"a.jpg"]
	order := slices.Sorted(maps.Keys(files))
	for range 2 {
		library, handler := newServer(t)
		importZip(t, library, handler, NewImporter(library), "a.zip", makeOrderedZip(t, files, order))
		assets, _ := alex(library).List(Filter{View: "library"})
		albums, _ := alex(library).Albums()
		if len(assets) != 1 || assets[0].TakenAt != "2004-07-04T12:00:00" || len(albums) != 1 || albums[0].Count != 1 {
			t.Errorf("wrong for order %v: %+v %+v", order, assets, albums)
		}
		slices.Reverse(order)
	}
}

func TestAppleExport(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	importer := NewImporter(library)
	details := "imgName,fileChecksum,favorite,hidden,deleted,originalCreationDate,viewCount,importDate\n" +
		`scan.jpg,abc,yes,no,no,"Friday May 3,2019 10:22 AM GMT",1,"Friday May 3,2019 10:22 AM GMT"` + "\n"
	progress := importZip(t, library, handler, importer, "icloud.zip", makeZip(t, map[string][]byte{
		"iCloud Photos Part 1 of 1/Photos/scan.jpg":          makeMedia(t, "scan.jpg"),
		"iCloud Photos Part 1 of 1/Photos/Photo Details.csv": []byte(details),
		"iCloud Photos Part 1 of 1/Albums/Summer.csv":        []byte("Images\nscan.jpg\n"),
		"iCloud Photos Part 1 of 1/Recently Deleted/x.jpg":   makeMedia(t, "x.jpg", "-Model=Deleted"),
	}))
	assets, _ := alex(library).List(Filter{View: "library"})
	want := time.Date(2019, 5, 3, 10, 22, 0, 0, time.UTC).Local().Format(timeLayout)
	if progress.Saved != 1 || len(assets) != 1 || assets[0].TakenAt != want || !assets[0].Favorite {
		t.Errorf("wrong import: %+v %+v", progress, assets)
	}
	albums, _ := alex(library).Albums()
	if len(albums) != 1 || albums[0].Name != "Summer" || albums[0].Count != 1 {
		t.Errorf("wrong albums: %+v", albums)
	}
}

func TestOtherZips(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	importer := NewImporter(library)
	_, asSam := family(t, library, handler)
	photo := makeMedia(t, "a.jpg", "-Model=A")
	importZip(t, library, handler, importer, "mine.zip", makeZip(t, map[string][]byte{
		"Hawaii/a.jpg": photo, "../../evil.jpg": makeMedia(t, "b.jpg", "-Model=B"), "__MACOSX/Hawaii/._a.jpg": []byte("x"),
	}))
	albums, _ := alex(library).Albums()
	if len(albums) != 1 || albums[0].Name != "Hawaii" {
		t.Errorf("wrong albums: %+v", albums)
	}
	if assets, _ := alex(library).List(Filter{View: "library"}); len(assets) != 2 || !strings.HasPrefix(assets[0].Path, "20") {
		t.Errorf("wrong files: %+v", assets)
	}
	broken := makeZip(t, map[string][]byte{"a.jpg": photo})
	expect(t, call(handler, "POST", "/api/archives?name=x.zip", bytes.NewReader(broken[:len(broken)/2])), http.StatusBadRequest)
	expect(t, call(handler, "POST", "/api/archives?name=../../../x", strings.NewReader("no zip")), http.StatusBadRequest)
	assertNoTempFiles(t, library)
	if body := asSam("GET", "/api/archives", "").Body.String(); !strings.Contains(body, `"total":0`) {
		t.Errorf("Sam sees Alex's import: %s", body)
	}
	for _, method := range []string{"GET", "POST", "DELETE"} {
		expect(t, asSam(method, "/api/copy", ""), http.StatusForbidden)
	}
}

func TestPhotoNameForNote(t *testing.T) {
	t.Parallel()
	for note, want := range map[string]string{
		"IMG_1.jpg.json": "IMG_1.jpg", "IMG_1.jpg(2).json": "IMG_1(2).jpg", "IMG_1.jpg.supplemental-metadata.json": "IMG_1.jpg",
		"IMG_1.jpg.supplemental-metadata(2).json": "IMG_1(2).jpg", "IMG_1.jpg.suppl.json": "IMG_1.jpg", "IMG_1(2).jpg.json": "IMG_1(2).jpg",
	} {
		if got := photoNameFor(note); got != want {
			t.Errorf("%s: got %s, want %s", note, got, want)
		}
	}
}

func TestPasswordGuessing(t *testing.T) {
	t.Parallel()
	_, handler := newServer(t)
	logIn := func(password, from, forwarded string) int {
		form := url.Values{"name": {"Alex"}, "password": {password}}
		request := httptest.NewRequest("POST", "/api/login", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("X-Forwarded-For", forwarded)
		request.RemoteAddr = from + ":1234"
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Code
	}
	const proxy, attacker = "172.18.0.1", "203.0.113.5"
	for i := range maxWrongPasswords {
		if logIn(testPassword, proxy, attacker) != http.StatusNoContent {
			t.Fatal("the right password should not count")
		}
		if code := logIn("wrong", proxy, fmt.Sprintf("10.0.0.%d, %s", i, attacker)); code != http.StatusForbidden {
			t.Fatalf("guess %d gave %d", i, code)
		}
	}
	if code := logIn(testPassword, proxy, attacker); code != http.StatusTooManyRequests {
		t.Errorf("guessing went on: %d", code)
	}
	if code := logIn(testPassword, proxy, "198.51.100.7"); code != http.StatusNoContent {
		t.Errorf("someone else was locked out: %d", code)
	}
	if code := logIn(testPassword, attacker, "198.51.100.8"); code != http.StatusTooManyRequests {
		t.Errorf("a visitor could pretend to be someone else: %d", code)
	}
}

func TestPlan(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	_, asSam := family(t, library, handler)
	photo := func(name string) string { return string(makeMedia(t, name, "-Model="+name)) }
	first := uploadAsset(t, handler, []byte(photo("first.jpg")))

	if err := library.SetPlan(Plan{Limit: first.Size + 100}); err != nil {
		t.Fatal(err)
	}
	expect(t, call(handler, "POST", "/api/assets", strings.NewReader(photo("second.jpg"))), http.StatusInsufficientStorage)
	expect(t, asSam("POST", "/api/assets", photo("sam.jpg")), http.StatusInsufficientStorage) // everyone shares the plan
	status, _ := alex(library).Status()
	if status.Total != first.Size+100 || status.Free != 100 || *status.Limit != first.Size+100 {
		t.Errorf("wrong storage: %+v", status)
	}

	if err := runCommand(library, []string{"plan", "200"}); err != nil {
		t.Fatal(err)
	}
	expect(t, call(handler, "POST", "/api/assets", strings.NewReader(photo("second.jpg"))), http.StatusCreated)
	if err := runCommand(library, []string{"plan", "200", "2027-01-31"}); err != nil {
		t.Fatal(err)
	}
	expect(t, call(handler, "POST", "/api/assets", strings.NewReader(photo("third.jpg"))), http.StatusPaymentRequired)
	expect(t, call(handler, "GET", "/api/assets/"+first.ID+"/original", nil), http.StatusOK)
	expect(t, call(handler, "GET", "/api/export", nil), http.StatusOK)
	if body := call(handler, "GET", "/api/session", nil).Body.String(); !strings.Contains(body, "2027-01-31") {
		t.Errorf("the pages should know: %s", body)
	}
	if err := runCommand(library, []string{"plan", "200"}); err != nil {
		t.Fatal(err)
	}
	expect(t, call(handler, "POST", "/api/assets", strings.NewReader(photo("third.jpg"))), http.StatusCreated)
}

func TestPictureSearch(t *testing.T) {
	t.Parallel()
	if !hasModels() {
		t.Skip("needs the recognition models")
	}
	vocabulary, err := loadVocabulary()
	if err != nil {
		t.Fatal(err)
	}
	if got := vocabulary.tokens("A photo of a dog"); !slices.Equal(got, []int64{49406, 320, 1125, 539, 320, 1929, 49407}) {
		t.Errorf("wrong tokens: %v", got)
	}
	if got := vocabulary.tokens(strings.Repeat("crème brûlée 🎂 ", 60)); len(got) != maxTokens {
		t.Errorf("long text should be cut: %d", len(got))
	}

	library, handler := newServer(t)
	_, asSam := family(t, library, handler)
	draw := func(name, color string) []byte { // ffmpeg's plain colours are easy to tell apart
		path := filepath.Join(t.TempDir(), name)
		if output, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color="+color+":s=640x480", "-frames:v", "1", path).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, output)
		}
		content, _ := os.ReadFile(path)
		return content
	}
	red, blue := uploadAsset(t, handler, draw("a.jpg", "red")), uploadAsset(t, handler, draw("b.jpg", "blue"))
	expect(t, asSam("POST", "/api/assets", string(draw("c.jpg", "0xFF1010"))), http.StatusCreated)
	if count, _ := library.countUnseen(); count != 3 {
		t.Errorf("%d unseen, want 3", count)
	}
	if err := library.lookAtAll(); err != nil {
		t.Fatal(err)
	}
	if count, _ := library.countUnseen(); count != 0 {
		t.Errorf("%d still unseen", count)
	}
	search := func(text string) (ids []string) {
		var found []Asset
		response := call(handler, "GET", "/api/assets?search="+url.QueryEscape(text), nil)
		expect(t, response, http.StatusOK)
		json.Unmarshal(response.Body.Bytes(), &found)
		for _, asset := range found {
			ids = append(ids, asset.ID)
		}
		return ids
	}
	if got := search("the color red"); !slices.Equal(got, []string{red.ID}) {
		t.Errorf("red: %v", got) // and not Sam's
	}
	if got := search("the color blue"); !slices.Equal(got, []string{blue.ID}) {
		t.Errorf("blue: %v", got)
	}
	for _, text := range []string{"golden retriever", "videos", "IMG_1234.jpg", "2019"} {
		if got := search(text); len(got) != 0 {
			t.Errorf("%s: %v", text, got)
		}
	}
	months, err := alex(library).Months(Filter{View: "library", Search: "the color red"})
	if err != nil || len(months) != 1 || months[0].Count != 1 {
		t.Errorf("months should agree: %v %v", months, err)
	}
}

func TestSetupCheck(t *testing.T) {
	t.Parallel()
	random := "/var/lib/docker/volumes/" + strings.Repeat("ab", 32) + "/_data"
	mounts := "1 2 0:1 /srv/photos /photos rw - ext4\n1 2 0:1 " + random + " /data rw - ext4\n"
	if isTemporary(mounts, "/photos") || !isTemporary(mounts, "/data") {
		t.Error("only folders that Docker made up are temporary")
	}
	library, handler := newServer(t)
	_, asSam := family(t, library, handler)
	response := call(handler, "GET", "/api/setup-check", nil)
	expect(t, response, http.StatusForbidden) // an upload key
	expect(t, asSam("GET", "/api/setup-check", ""), http.StatusForbidden)
	library.photos = filepath.Join(library.photos, "gone")
	findings := library.SetupCheck(httptest.NewRequest("GET", "/", nil))
	if findings[0].Good || !strings.Contains(findings[0].Text, "chown") {
		t.Errorf("a missing photo folder should be explained: %+v", findings[0])
	}
}

// The portraits are by NASA, and free to use.
func TestPeople(t *testing.T) {
	t.Parallel()
	if !hasModels() {
		t.Skip("needs the recognition models")
	}
	library, handler := newServer(t)
	_, asSam := family(t, library, handler)
	account := alex(library)
	add := func(name string) Asset {
		content, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return uploadAsset(t, handler, content)
	}
	glenn1, glenn2, jemison1 := add("glenn1.jpg"), add("glenn2.jpg"), add("jemison1.jpg")
	jemison2 := add("jemison2.jpg")

	try := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	try(library.findAllFaces())
	var faces int
	library.db.QueryRow(`SELECT count(*) FROM face_scans`).Scan(&faces)
	if faces != 0 {
		t.Fatal("nobody asked for this yet")
	}
	try(account.SetFaces(true))
	if status, _ := account.FaceStatus(); !status.On || status.Waiting != 4 {
		t.Errorf("wrong status: %+v", status)
	}
	try(library.findAllFaces())

	personIn := func(asset Asset) (id int64) {
		t.Helper()
		try(library.db.QueryRow(`SELECT person_id FROM faces WHERE asset_id = ?`, asset.ID).Scan(&id)) // exactly the one face
		return id
	}
	glenn, jemison := personIn(glenn1), personIn(jemison1)
	if personIn(glenn2) != glenn || personIn(jemison2) != jemison || glenn == jemison {
		t.Fatalf("wrong groups: %d %d, %d %d", glenn, personIn(glenn2), jemison, personIn(jemison2))
	}
	if people, _ := account.FacePeople(); len(people) != 0 {
		t.Errorf("groups of two have no name yet, so they stay out of sight: %+v", people)
	}

	name := func(id int64, name string) int {
		request := httptest.NewRequest("PATCH", fmt.Sprintf("/api/faces/people/%d", id), strings.NewReader(url.Values{"name": {name}}.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("Authorization", "Bearer "+testKey)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if name(glenn, "John") != http.StatusOK || name(jemison, "Mae") != http.StatusOK || name(999, "Nobody") != http.StatusNotFound {
		t.Error("naming should work, but only for people who are there")
	}
	picture := fmt.Sprintf("/api/faces/people/%d/picture", glenn)
	response := call(handler, "GET", picture, nil)
	expect(t, response, http.StatusOK)
	if face, err := jpeg.Decode(response.Body); err != nil || face.Bounds().Dx() != 240 {
		t.Errorf("wrong picture: %v", err)
	}
	expect(t, asSam("GET", picture, ""), http.StatusNotFound)
	if body := asSam("GET", fmt.Sprintf("/api/assets?person=%d", glenn), "").Body.String(); strings.TrimSpace(body) != "[]" {
		t.Errorf("Sam can see %s", body)
	}
	for _, query := range []string{fmt.Sprintf("person=%d", glenn), "search=john"} {
		var found []Asset
		json.Unmarshal(call(handler, "GET", "/api/assets?"+query, nil).Body.Bytes(), &found)
		if len(found) != 2 || found[0].Name == found[1].Name && found[0].ID == found[1].ID {
			t.Errorf("%s found %d", query, len(found))
		}
	}

	expect(t, call(handler, "DELETE", fmt.Sprintf("/api/faces/people/%d/assets/%s", glenn, glenn2.ID), nil), http.StatusNoContent)
	alone := personIn(glenn2)
	if alone == glenn {
		t.Error("the photo should be out of the group")
	}
	if joined, err := account.NamePerson(alone, " john "); err != nil || joined != glenn || personIn(glenn2) != glenn {
		t.Errorf("the same name should join groups: %d %v", joined, err)
	}

	try(account.SetFaces(false))
	for _, table := range []string{"faces", "face_people", "face_scans"} {
		var left int
		library.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&left)
		if left != 0 {
			t.Errorf("%d left in %s", left, table)
		}
	}
}

func TestReadingText(t *testing.T) {
	t.Parallel()
	if !hasModels() {
		t.Skip("needs the recognition models")
	}
	library, handler := newServer(t)
	_, asSam := family(t, library, handler)
	for _, name := range []string{"sign.jpg", "tilted.jpg"} {
		content, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		asset := uploadAsset(t, handler, content)
		if err := library.readAll(); err != nil {
			t.Fatal(err)
		}
		text, err := alex(library).TextIn(asset.ID)
		if err != nil || strings.Join(strings.Fields(text), " ") != "Café Zürich Open until 9:30 PM Invoice 4711-A" {
			t.Errorf("%s says %q: %v", name, text, err)
		}
		expect(t, asSam("GET", "/api/assets/"+asset.ID+"/text", ""), http.StatusNotFound)
	}
	for search, want := range map[string]int{"zürich": 2, "invoice 4711": 2, "invoice 2019": 0, "pm": 0} {
		found, err := alex(library).List(Filter{View: "library", Search: search})
		if err != nil || len(found) != want {
			t.Errorf("%q found %d, want %d: %v", search, len(found), want, err)
		}
	}
	plain := uploadAsset(t, handler, makeMedia(t, "plain.jpg"))
	if err := library.readAll(); err != nil {
		t.Fatal(err)
	}
	if text, err := alex(library).TextIn(plain.ID); text != "" || err != nil {
		t.Errorf("nothing is written there: %q %v", text, err)
	}
	if left, _ := library.countUnread(); left != 0 {
		t.Errorf("%d not read", left)
	}
}

func TestNumberAsCamera(t *testing.T) {
	t.Parallel()
	_, handler := newServer(t)
	if asset := uploadAsset(t, handler, makeMedia(t, "a.jpg", "-Model=4100")); asset.Camera != "4100" {
		t.Errorf("wrong camera: %q", asset.Camera)
	}
}

func TestJoiningFaces(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	account := alex(library)
	photos := []Asset{}
	for i := range 12 {
		photos = append(photos, uploadAsset(t, handler, makeMedia(t, "p.jpg", fmt.Sprintf("-Model=%d", i))))
	}
	// Faces are directions here: the smaller the angle between two, the more alike.
	group := func(name string, degrees float64, photos ...Asset) (id int64) {
		result, err := library.db.Exec(`INSERT INTO face_people (owner_id, name) VALUES (1, ?)`, name)
		if err != nil {
			t.Fatal(err)
		}
		id, _ = result.LastInsertId()
		for _, photo := range photos {
			sin, cos := math.Sincos(degrees * math.Pi / 180)
			c, s := float32(cos/2), float32(sin/2)
			point := []float32{c, s, c, s, c, s, c, s}
			if _, err := library.db.Exec(`INSERT INTO faces (asset_id, person_id, left, top, right, bottom, value) VALUES (?, ?, 0, 0, 1, 1, ?)`, photo.ID, id, pack(point)); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	left := func() (ids []int64) {
		people, err := account.FacePeople()
		if err != nil {
			t.Fatal(err)
		}
		for _, person := range people {
			ids = append(ids, person.ID)
		}
		slices.Sort(ids)
		return ids
	}
	mom := group("Mom", 0, photos[0:3]...)
	group("", 30, photos[3:7]...)            // clearly Mom, although it is larger
	aunt := group("", -40, photos[0:3]...)   // alike, but in the same photos
	maybe := group("", 89, photos[7:10]...)  // perhaps Mom
	other := group("", 170, photos[9:12]...) // someone else
	if err := library.joinGroups(1); err != nil {
		t.Fatal(err)
	}
	if got := left(); !slices.Equal(got, []int64{mom, aunt, maybe, other}) {
		t.Fatalf("left: %v", got)
	}

	asked, err := account.SamePerson()
	if err != nil || len(asked) != 2 {
		t.Fatalf("should ask: %+v %v", asked, err)
	}
	if err := account.AnswerSamePerson(asked[0].ID, asked[1].ID, false); err != nil {
		t.Fatal(err)
	}
	again, _ := account.SamePerson()
	if len(again) == 2 && again[0].ID == asked[0].ID && again[1].ID == asked[1].ID {
		t.Error("asked the same thing twice")
	}
	if err := account.AnswerSamePerson(maybe, mom, true); err != nil {
		t.Fatal(err)
	}
	if got := left(); !slices.Equal(got, []int64{mom, aunt, other}) {
		t.Errorf("the one with a name should stay: %v", got)
	}
	if err := (Account{Library: library, User: User{ID: 2}}).AnswerSamePerson(mom, other, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else joined them: %v", err)
	}

	if err := account.NotThisPerson(mom, photos[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := library.joinGroups(1); err != nil {
		t.Fatal(err)
	}
	var count int
	library.db.QueryRow(`SELECT count(*) FROM faces WHERE person_id = ? AND asset_id = ?`, mom, photos[0].ID).Scan(&count)
	if count != 0 {
		t.Error("a face that was taken out came back")
	}
}

func TestRecap(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	_, asSam := family(t, library, handler)
	expect(t, call(handler, "GET", "/api/recaps/2025", nil), http.StatusNotFound)
	expect(t, call(handler, "GET", "/api/recaps/abcd", nil), http.StatusNotFound)

	base := uploadAsset(t, handler, makeMedia(t, "a.jpg", "-Model=Camera", "-DateTimeOriginal=2024:05:05 10:00:00"))
	add := func(id int, day, mime, camera, place string, latitude, longitude float64, favorite bool) string {
		name := fmt.Sprintf("%064x", id*7919+1)
		_, err := library.db.Exec(`INSERT INTO assets (id, hash, owner_id, name, path, mime, size, taken_at, duration, camera, place, latitude, longitude, favorite)
			VALUES (?, ?, 1, 'x', ?, ?, 1, ?, 90, ?, ?, ?, ?, ?)`, name, name, name, mime, day+"T10:00:00", camera, place, latitude, longitude, favorite)
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	for i := range 24 { // two a month at home
		add(i, fmt.Sprintf("2025-%02d-%02d", i%12+1, i/12+1), "image/jpeg", "Camera", "Denver, Colorado, United States", 39.74, -104.98, false)
	}
	for i := range 5 {
		add(100+i, "2025-07-04", "image/jpeg", "Camera", "Honolulu, Hawaii, United States", 21.31, -157.86, i == 0)
	}
	add(200, "2025-08-01", "video/mp4", "Camera", "Paris, Ile-de-France, France", 48.86, 2.35, false)
	screenshot := add(300, "2025-09-09", "image/png", "", "", 0, 0, true)

	recap, err := alex(library).Recap("2025")
	if err != nil {
		t.Fatal(err)
	}
	if recap.Photos != 30 || recap.Videos != 1 || recap.Seconds != 90 || recap.Months[6] != 7 || recap.Months[0] != 2 {
		t.Errorf("wrong counts: %+v", recap)
	}
	if recap.BusiestDay.Day != "2025-07-04" || recap.BusiestDay.Count != 5 || len(recap.BusiestDay.Photos) != 3 {
		t.Errorf("wrong day: %+v", recap.BusiestDay)
	}
	if recap.PlaceCount != 3 || recap.Countries != 2 || recap.Places[0] != (RecapPlace{"Denver", 24}) {
		t.Errorf("wrong places: %+v", recap)
	}
	if recap.Farthest == nil || recap.Farthest.Place != "Paris, Ile-de-France, France" || math.Abs(recap.Farthest.Kilometers-7860) > 60 {
		t.Errorf("wrong distance: %+v", recap.Farthest)
	}
	if len(recap.Highlights) != 9 || slices.Contains(recap.Highlights, screenshot) || !slices.Contains(recap.Highlights, fmt.Sprintf("%064x", 100*7919+1)) {
		t.Errorf("nine from all over the year, with the favorite and without screenshots: %v", recap.Highlights)
	}
	years, err := alex(library).RecapYears()
	if err != nil || len(years) != 1 || years[0].Year != "2025" || years[0].Count != 31 {
		t.Errorf("2024 has too little (%s): %+v %v", base.TakenAt, years, err)
	}
	expect(t, asSam("GET", "/api/recaps/2025", ""), http.StatusNotFound)

	photos, err := alex(library).WidgetPhotos("2027-07-04")
	if err != nil || len(photos) != widgetPhotos || !photos[0].IsMemory || !photos[1].IsMemory || photos[2].IsMemory || photos[0].Day != "2025-07-04" {
		t.Errorf("memories should come first, with at most two of a day: %+v %v", photos, err)
	}
	again, _ := alex(library).WidgetPhotos("2027-07-04")
	if !slices.Equal(photos, again) {
		t.Error("they should stay the same all day")
	}
	tomorrow, _ := alex(library).WidgetPhotos("2027-07-20")
	if len(tomorrow) != widgetPhotos || slices.Equal(tomorrow, photos) {
		t.Errorf("another day should bring others: %+v", tomorrow)
	}
	if none, err := (Account{Library: library, User: User{ID: 2}}).WidgetPhotos("2027-07-04"); len(none) != 0 || err != nil {
		t.Errorf("Sam sees %+v %v", none, err)
	}
}

func TestExport(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	_, asSam := family(t, library, handler)
	still, video := makeLivePhoto(t, "-DateTimeOriginal=2020:01:02 10:00:00")
	uploadAsset(t, handler, video)
	live := uploadAsset(t, handler, still)
	old := uploadAsset(t, handler, makeMedia(t, "old.jpg", "-DateTimeOriginal=1999:01:01 00:00:00"))
	trashed := uploadAsset(t, handler, makeMedia(t, "gone.jpg", "-Model=Gone"))
	expect(t, call(handler, "PATCH", "/api/assets/"+trashed.ID, strings.NewReader(`{"trashed":true}`)), http.StatusOK)
	expect(t, asSam("POST", "/api/assets", string(makeMedia(t, "sam.jpg", "-Model=Sam", "-DateTimeOriginal=2001:01:01 00:00:00"))), http.StatusCreated)
	if err := alex(library).AddToAlbumNamed("Trip; and more", live.ID); err != nil {
		t.Fatal(err)
	}

	open := func(response *httptest.ResponseRecorder) map[string][]byte {
		t.Helper()
		expect(t, response, http.StatusOK)
		archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		files := map[string][]byte{}
		for _, file := range archive.File {
			content, _ := file.Open()
			files[file.Name], _ = io.ReadAll(content)
		}
		return files
	}
	files := open(call(handler, "GET", "/api/export", nil))
	list := string(files["PhotoTin/photos.csv"])
	if len(files) != 4 || strings.Count(list, "\n") != 4 || !strings.Contains(list, "Trip; and more") || !strings.Contains(list, "1999/") {
		t.Errorf("wrong export: %d files, list:\n%s", len(files), list)
	}
	if year := open(call(handler, "GET", "/api/export?year=1999", nil)); len(year) != 2 {
		t.Errorf("wrong year: %d files", len(year))
	}
	if sams := open(asSam("GET", "/api/export", "")); len(sams) != 2 || strings.Contains(string(sams["PhotoTin/photos.csv"]), "users") {
		t.Errorf("wrong export for Sam: %s", sams["PhotoTin/photos.csv"])
	}

	var listed []ExportFile
	json.Unmarshal(call(handler, "GET", "/api/export/files", nil).Body.Bytes(), &listed)
	if len(listed) != 3 || listed[2].ID != old.ID || !strings.HasPrefix(listed[2].Path, "1999/") {
		t.Errorf("wrong list: %+v", listed)
	}
	for _, file := range listed {
		if sum := sha256.Sum256(files["PhotoTin/"+file.Path]); hex.EncodeToString(sum[:]) != file.Hash {
			t.Errorf("%s differs from the original", file.Path)
		}
	}
	years, _ := alex(library).ExportYears()
	if len(years) != 3 || years[2].Year != "1999" || years[2].Count != 1 {
		t.Errorf("wrong years: %+v", years)
	}
}

func TestAddPhone(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	send := browser(t, library, handler)
	expect(t, send("POST", "/api/phones", "", false), http.StatusUnauthorized)
	expect(t, call(handler, "POST", "/api/phones", nil), http.StatusForbidden)
	expect(t, send("POST", "/api/phones", "address=javascript:alert(1)", true), http.StatusBadRequest)

	code := codeFrom(t, send("POST", "/api/phones", "", true), "phone")
	if body := send("POST", "/api/tickets/look", "code="+code, false).Body.String(); !strings.Contains(body, `"from":"Alex"`) {
		t.Errorf("does not say whose it is: %s", body)
	}
	expect(t, send("POST", "/api/tickets/invite", "name=Eve&password=correct+horse+battery&code="+code, false), http.StatusGone)
	if body := send("GET", "/api/phones/1", "", true).Body.String(); !strings.Contains(body, "false") {
		t.Errorf("added too early: %s", body)
	}
	response := send("POST", "/api/tickets/phone", "code="+code, false)
	expect(t, response, http.StatusNoContent)
	if account, err := library.accountFor(response.Result().Cookies()[0].Value); err != nil || account.User.ID != 1 || account.ViaKey {
		t.Errorf("phone is not signed in as Alex: %+v (%v)", account.User, err)
	}
	if body := send("GET", "/api/phones/1", "", true).Body.String(); !strings.Contains(body, "true") {
		t.Errorf("not noticed: %s", body)
	}
	expect(t, send("POST", "/api/tickets/phone", "code="+code, false), http.StatusGone)

	code = codeFrom(t, send("POST", "/api/phones", "address=https://photos.example.com/x", true), "phone")
	response = send("POST", "/api/tickets/phone", "device=Alex's+iPhone&code="+code, false)
	expect(t, response, http.StatusCreated)
	var app struct{ Key, Session, Name string }
	json.Unmarshal(response.Body.Bytes(), &app)
	if account, err := library.accountFor(app.Key); err != nil || !account.ViaKey || app.Name != "Alex" {
		t.Errorf("app did not get a key: %s (%v)", response.Body, err)
	}
	if account, err := library.accountFor(app.Session); err != nil || account.ViaKey {
		t.Errorf("app cannot browse: %v", err)
	}
	for secret, cookies := range map[string]int{app.Session: 1, app.Key: 0, "guess": 0} {
		enter := httptest.NewRequest("GET", "/api/enter", nil)
		enter.Header.Set("X-PhotoTin-Session", secret)
		entered := httptest.NewRecorder()
		handler.ServeHTTP(entered, enter)
		expect(t, entered, http.StatusSeeOther)
		if got := entered.Result().Cookies(); len(got) != cookies || cookies == 1 && got[0].Value != app.Session {
			t.Errorf("%d cookies, want %d", len(got), cookies)
		}
	}
	leave := httptest.NewRequest("DELETE", "/api/phone", nil)
	leave.Header.Set("Authorization", "Bearer "+app.Key)
	left := httptest.NewRecorder()
	handler.ServeHTTP(left, leave)
	expect(t, left, http.StatusNoContent)
	for _, secret := range []string{app.Key, app.Session} {
		if _, err := library.accountFor(secret); !errors.Is(err, ErrNotFound) {
			t.Errorf("phone still has access: %v", err)
		}
	}

	code = codeFrom(t, send("POST", "/api/phones", "", true), "phone")
	if _, err := library.db.Exec(`UPDATE tickets SET expires_at = '2020-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	expect(t, send("POST", "/api/tickets/look", "code="+code, false), http.StatusGone)
	expect(t, send("POST", "/api/tickets/phone", "code="+code, false), http.StatusGone)
}

func TestDevices(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	send := browser(t, library, handler)
	sam, _ := family(t, library, handler)
	key, session, err := library.startPhone(1, "Alex's iPhone")
	if err != nil {
		t.Fatal(err)
	}
	list := func(secret string) []Device {
		t.Helper()
		devices, err := alex(library).Devices(secret)
		if err != nil {
			t.Fatal(err)
		}
		return devices
	}

	devices := list("browser") // the test key, the browser and the phone
	kinds := map[string]string{}
	for _, device := range devices {
		kinds[device.Name] = device.Kind
	}
	if len(devices) != 3 || !devices[0].IsThis || devices[1].IsThis || kinds["Alex's iPhone"] != "app" || kinds["test"] != "shortcut" {
		t.Errorf("wrong list: %+v", devices)
	}
	for _, secret := range []string{key, session} {
		if first := list(secret)[0]; !first.IsThis || first.Name != "Alex's iPhone" {
			t.Errorf("the phone does not recognise itself: %+v", first)
		}
	}

	if err := (Account{Library: library, User: sam}).SignOutDevice(devices[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Sam signed out Alex: %v", err)
	}
	phone := list(key)[0].ID
	expect(t, send("DELETE", fmt.Sprintf("/api/devices/%d", phone), "", true), http.StatusNoContent)
	for _, secret := range []string{key, session} {
		if _, err := library.accountFor(secret); !errors.Is(err, ErrNotFound) {
			t.Errorf("the phone is still signed in: %v", err)
		}
	}

	if _, _, err := library.startPhone(1, "Stranger"); err != nil {
		t.Fatal(err)
	}
	expect(t, send("DELETE", "/api/other-devices", "", true), http.StatusNoContent)
	if left := list("browser"); len(left) != 1 || !left[0].IsThis {
		t.Errorf("others are still signed in: %+v", left)
	}
	if _, err := library.accountFor("sam-key"); err != nil {
		t.Errorf("Sam was signed out as well: %v", err)
	}
}

func TestDeviceNames(t *testing.T) {
	t.Parallel()
	const webkit = "AppleWebKit/605.1.15 (KHTML, like Gecko) "
	names := map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) " + webkit + "Version/27.0 Mobile/15E148 Safari/604.1": "Safari on iPhone",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) " + webkit + "CriOS/140.0 Mobile/15E148 Safari/604.1":  "Chrome on iPhone",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) " + webkit + "Version/27.0 Safari/605.1.15":                   "Safari on Mac",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0":    "Edge on Windows",
		"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36":  "Chrome on Android",
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":                                       "Firefox on Linux",
		"curl/8.7.1": "Browser",
	}
	for userAgent, want := range names {
		if got := deviceName(userAgent); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestPublicAddress(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	send := browser(t, library, handler)
	_, asSam := family(t, library, handler)
	linkFor := func(form string) string {
		t.Helper()
		response := send("POST", "/api/phones", form, true)
		expect(t, response, http.StatusCreated)
		var link TicketLink
		json.Unmarshal(response.Body.Bytes(), &link)
		return strings.Split(link.Link, "/#")[0]
	}
	if got := linkFor(""); got != "http://photos.home:8080" {
		t.Errorf("without a public address: %s", got)
	}
	expect(t, asSam("PUT", "/api/address", ""), http.StatusForbidden)
	expect(t, send("PUT", "/api/address", "", true), http.StatusBadRequest)
	for _, bad := range []string{"ftp://a", "https://", "javascript:alert(1)//x"} {
		expect(t, send("PUT", "/api/address", "address="+bad, true), http.StatusBadRequest)
	}
	expect(t, send("PUT", "/api/address", "address=photos.example.com/ignored", true), http.StatusNoContent)
	if got := linkFor(""); got != "https://photos.example.com" {
		t.Errorf("links do not use the public address: %s", got)
	}
	if got := linkFor("address=http://10.0.0.2:8080"); got != "http://10.0.0.2:8080" {
		t.Errorf("a chosen address should win: %s", got)
	}
	if body := send("GET", "/api/session", "", true).Body.String(); !strings.Contains(body, `"address":"https://photos.example.com"`) {
		t.Errorf("phones do not learn it: %s", body)
	}
	if body := send("GET", "/api/session", "", false).Body.String(); strings.Contains(body, "example.com") {
		t.Errorf("strangers learn it: %s", body)
	}
	expect(t, send("PUT", "/api/address", "address=", true), http.StatusNoContent)
	if got := linkFor(""); got != "http://photos.home:8080" {
		t.Errorf("not removed: %s", got)
	}
}

func TestInvite(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	send := browser(t, library, handler)
	_, asSam := family(t, library, handler)
	expect(t, asSam("POST", "/api/invites", ""), http.StatusForbidden)
	expect(t, asSam("GET", "/api/invites", ""), http.StatusForbidden)

	code := codeFrom(t, send("POST", "/api/invites", "limit=20", true), "invite")
	expect(t, send("POST", "/api/tickets/phone", "code="+code, false), http.StatusGone)
	accept := func(form string, status int) {
		t.Helper()
		expect(t, send("POST", "/api/tickets/invite", form+"&code="+code, false), status)
	}
	accept("name=Sam&password=correct+horse+battery", http.StatusConflict) // taken, but the invite survives
	accept("name=Kim&password=short", http.StatusBadRequest)
	accept("name=Kim&password=correct+horse+battery", http.StatusNoContent)
	accept("name=Eve&password=correct+horse+battery", http.StatusGone)
	people, _ := library.People()
	kim := people[len(people)-1]
	if len(people) != 3 || kim.Name != "Kim" || kim.IsAdmin || kim.Limit == nil || *kim.Limit != 20*gigabyte {
		t.Errorf("wrong new person: %+v", people)
	}

	code = codeFrom(t, send("POST", "/api/invites", "", true), "invite")
	if invites, _ := alex(library).Invites(); len(invites) != 1 {
		t.Errorf("wrong open invites: %+v", invites)
	}
	expect(t, send("DELETE", "/api/invites/2", "", true), http.StatusNoContent)
	accept("name=Eve&password=correct+horse+battery", http.StatusGone)
}

func TestDefaultLimit(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	_, asSam := family(t, library, handler)
	if err := library.saveSession("browser", 1, "", false); err != nil {
		t.Fatal(err)
	}
	send := func(method, path, form string, status int) {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(form))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.AddCookie(&http.Cookie{Name: cookieName, Value: "browser"})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		expect(t, response, status)
	}
	add := func(name, extra string) *int64 {
		t.Helper()
		send("POST", "/api/people", "name="+name+"&password=correct+horse+battery"+extra, http.StatusCreated)
		people, err := library.People()
		if err != nil {
			t.Fatal(err)
		}
		return people[len(people)-1].Limit
	}

	if limit := add("Before", ""); limit != nil {
		t.Errorf("limited without a default: %d", *limit)
	}
	send("PUT", "/api/default-limit", "limit=50", http.StatusNoContent)
	if limit := add("Default", ""); limit == nil || *limit != 50*gigabyte {
		t.Error("default not used")
	}
	if limit := add("Own", "&limit=10"); limit == nil || *limit != 10*gigabyte {
		t.Error("chosen limit not used")
	}
	if limit := add("Unlimited", "&limit="); limit != nil {
		t.Error("no limit not respected")
	}
	if people, _ := library.People(); people[1].Limit != nil {
		t.Error("the default changed an existing account")
	}
	send("PUT", "/api/default-limit", "limit=0", http.StatusBadRequest)
	send("PUT", "/api/default-limit", "limit=", http.StatusNoContent)
	if limit := add("After", ""); limit != nil {
		t.Error("default not removed")
	}
	expect(t, asSam("GET", "/api/default-limit", ""), http.StatusForbidden)
	expect(t, asSam("PUT", "/api/default-limit", ""), http.StatusForbidden)
}

func TestRename(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	family(t, library, handler)
	account := alex(library)
	for _, bad := range []string{" ", strings.Repeat("x", 41)} {
		if err := account.Rename(bad); !errors.Is(err, ErrBadName) {
			t.Errorf("accepted %q: %v", bad, err)
		}
	}
	if err := account.Rename("SAM"); !errors.Is(err, ErrUserExists) {
		t.Errorf("took Sam's name: %v", err)
	}
	if err := errors.Join(account.Rename("ALEX"), account.Rename(" Alexandra ")); err != nil {
		t.Fatal(err)
	}
	if user, err := library.LogIn("alexandra", testPassword, ""); err != nil || user.ID != 1 || user.Folder != "" {
		t.Errorf("cannot sign in with the new name: %+v (%v)", user, err)
	}
}

func TestFirstRun(t *testing.T) {
	t.Parallel()
	library, err := OpenLibrary(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if needed, _ := library.NeedsSetup(); !needed {
		t.Error("a new library should ask for setup")
	}
	if _, err := library.SetUp("Alex", "short"); !errors.Is(err, ErrBadAccount) {
		t.Errorf("accepted a short password: %v", err)
	}
	first, err := library.SetUp("Alex", testPassword)
	if err != nil || first.ID != 1 || !first.IsAdmin || first.Folder != "" {
		t.Errorf("wrong first account: %+v (%v)", first, err)
	}
	if _, err := library.SetUp("Mallory", testPassword); !errors.Is(err, ErrSetupDone) {
		t.Errorf("set up twice: %v", err)
	}
	if _, err := library.AddUser("ALEX", testPassword); !errors.Is(err, ErrUserExists) {
		t.Errorf("allowed a duplicate name: %v", err)
	}
	escape, err := library.AddUser("../../Zoë", testPassword)
	if err != nil || escape.Folder != "users/zo" || escape.IsAdmin {
		t.Errorf("wrong second account: %+v (%v)", escape, err)
	}
}

// family returns requests made by a second, ordinary user called Sam.
func family(t *testing.T, library *Library, handler http.Handler) (User, func(method, path, body string) *httptest.ResponseRecorder) {
	t.Helper()
	sam, err := library.AddUser("Sam", testPassword)
	if err := errors.Join(err, library.saveSession("sam-key", sam.ID, "", true)); err != nil {
		t.Fatal(err)
	}
	return sam, func(method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer sam-key")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
}

func TestLibrariesArePrivate(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	sam, asSam := family(t, library, handler)
	data := makeMedia(t, "photo.jpg", "-DateTimeOriginal=2023:12:22 09:00:00", "-Model=Secret",
		"-GPSLatitude=21.3", "-GPSLatitudeRef=N", "-GPSLongitude=157.8", "-GPSLongitudeRef=W")
	photo := uploadAsset(t, handler, data)
	expect(t, call(handler, "POST", "/api/albums", strings.NewReader(`{"name":"Private"}`)), http.StatusCreated)
	expect(t, call(handler, "PUT", "/api/albums/1/assets/"+photo.ID, nil), http.StatusNoContent)
	share, _ := alex(library).CreateShare("", []string{photo.ID}, 1)
	if err := library.fingerprintAll(); err != nil {
		t.Fatal(err)
	}

	asset := "/api/assets/" + photo.ID
	for _, path := range []string{asset, asset + "/original", asset + "/preview/thumb", "/api/assets/" + photo.Hash} {
		expect(t, asSam("GET", path, ""), http.StatusNotFound)
	}
	for _, path := range []string{
		"/api/assets", "/api/assets?album=1", "/api/assets?view=trash&album=1", "/api/assets?search=secret", "/api/assets?box=-90,-180,90,180",
		"/api/months", "/api/months?album=1", "/api/albums", "/api/map", "/api/shares", "/api/similar", "/api/memories?today=2026-12-22",
	} {
		if body := strings.TrimSpace(asSam("GET", path, "").Body.String()); body != "[]" {
			t.Errorf("%s shows another person's data: %s", path, body)
		}
	}
	if body := asSam("GET", "/api/suggestions", "").Body.String(); strings.Contains(body, "Secret") {
		t.Errorf("suggestions leak: %s", body)
	}
	if body := asSam("GET", "/api/status", "").Body.String(); !strings.Contains(body, `"photos":0`) {
		t.Errorf("status leaks: %s", body)
	}

	expect(t, asSam("PATCH", asset, `{"trashed":true}`), http.StatusNotFound)
	expect(t, asSam("POST", "/api/edit", `{"ids":["`+photo.ID+`"],"clearLocation":true}`), http.StatusNotFound)
	expect(t, asSam("PATCH", "/api/albums/1", `{"name":"Mine"}`), http.StatusNotFound)
	expect(t, asSam("DELETE", "/api/albums/1", ""), http.StatusNotFound)
	expect(t, asSam("PUT", "/api/albums/1/people", `{"ids":[2]}`), http.StatusNotFound)
	expect(t, asSam("PUT", "/api/albums/1/assets/"+photo.ID, ""), http.StatusNotFound)
	asSam("DELETE", "/api/albums/1/assets/"+photo.ID, "")
	asSam("DELETE", "/api/shares/"+share.Token, "")
	asSam("DELETE", "/api/trash", "")
	for _, path := range []string{"/api/people", "/api/check"} {
		expect(t, asSam("POST", path, ""), http.StatusForbidden)
	}
	expect(t, asSam("DELETE", "/api/people/1", ""), http.StatusForbidden)
	expect(t, asSam("PUT", "/api/people/1/password", ""), http.StatusForbidden)
	if inside, _ := alex(library).List(Filter{View: "library", Album: 1}); len(inside) != 1 {
		t.Error("Sam changed Alex's album")
	}
	if shares, _ := alex(library).Shares(); len(shares) != 1 {
		t.Error("Sam stopped Alex's link")
	}

	expect(t, asSam("POST", "/api/assets", string(data)), http.StatusCreated)
	mine, _ := Account{Library: library, User: sam}.List(Filter{View: "library"})
	if len(mine) != 1 || mine[0].ID == photo.ID || mine[0].Hash != photo.Hash || !strings.HasPrefix(mine[0].Path, "users/sam/2023/") {
		t.Fatalf("Sam should have a separate copy: %+v", mine)
	}
	expect(t, asSam("PATCH", "/api/assets/"+mine[0].ID, `{"trashed":true}`), http.StatusOK)
	expect(t, asSam("DELETE", "/api/trash", ""), http.StatusNoContent)
	expect(t, call(handler, "GET", asset+"/original", nil), http.StatusOK)
}

func TestSharedAlbum(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	sam, asSam := family(t, library, handler)
	still, video := makeLivePhoto(t)
	motion := uploadAsset(t, handler, video)
	photo := uploadAsset(t, handler, still)
	private := uploadAsset(t, handler, makeMedia(t, "private.jpg"))
	expect(t, call(handler, "PATCH", "/api/assets/"+photo.ID, strings.NewReader(`{"favorite":true}`)), http.StatusOK)
	expect(t, call(handler, "POST", "/api/albums", strings.NewReader(`{"name":"Trip"}`)), http.StatusCreated)
	expect(t, call(handler, "PUT", "/api/albums/1/assets/"+photo.ID, nil), http.StatusNoContent)
	expect(t, call(handler, "PUT", "/api/albums/1/people", strings.NewReader(`{"ids":[2]}`)), http.StatusNoContent)

	expect(t, asSam("GET", "/api/assets/"+photo.ID+"/original", ""), http.StatusOK)
	expect(t, asSam("GET", "/api/assets/"+motion.ID+"/original", ""), http.StatusOK)
	expect(t, asSam("GET", "/api/assets/"+private.ID, ""), http.StatusNotFound)
	seen, _ := Account{Library: library, User: sam}.List(Filter{View: "library", Album: 1})
	if len(seen) != 1 || seen[0].Owner != "Alex" || seen[0].Favorite {
		t.Errorf("wrong shared photo: %+v", seen)
	}
	expect(t, asSam("PATCH", "/api/assets/"+photo.ID, `{"trashed":true}`), http.StatusNotFound)
	expect(t, asSam("DELETE", "/api/albums/1", ""), http.StatusNotFound)
	asSam("DELETE", "/api/albums/1/assets/"+photo.ID, "")

	expect(t, asSam("POST", "/api/assets", string(makeMedia(t, "sams.jpg", "-Model=Sams"))), http.StatusCreated)
	sams, _ := Account{Library: library, User: sam}.List(Filter{View: "library"})
	expect(t, asSam("PUT", "/api/albums/1/assets/"+sams[0].ID, ""), http.StatusNoContent)
	if inside, _ := alex(library).List(Filter{View: "library", Album: 1}); len(inside) != 2 {
		t.Errorf("both photos should be in the album: %d", len(inside))
	}

	expect(t, asSam("DELETE", "/api/albums/1/people/me", ""), http.StatusNoContent)
	expect(t, asSam("GET", "/api/assets/"+photo.ID, ""), http.StatusNotFound)
	expect(t, call(handler, "GET", "/api/assets/"+sams[0].ID, nil), http.StatusNotFound)

	if err := alex(library).DeleteUser(1); !errors.Is(err, ErrOwnAccount) {
		t.Errorf("deleted own account: %v", err)
	}
	original := library.OriginalPath(sams[0])
	if err := alex(library).DeleteUser(2); err != nil {
		t.Fatal(err)
	}
	expect(t, asSam("GET", "/api/months", ""), http.StatusUnauthorized)
	if !exists(original) {
		t.Error("deleting an account must leave its files")
	}
	again, err := library.AddUser("Sam", testPassword)
	if err != nil || again.Folder != "users/sam-2" {
		t.Errorf("a new Sam must not get the old folder: %+v (%v)", again, err)
	}
}

func TestUpgradeKeepsAlbumsAndCopiesDatabase(t *testing.T) {
	t.Parallel()
	photos, data := t.TempDir(), t.TempDir()
	path := filepath.Join(data, "phototin.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Join(migrations[:4], ";") + `; PRAGMA user_version = 4;
		INSERT INTO assets (id, name, path, mime, size, taken_at, live_id) VALUES ('abc', 'a.jpg', '2020/a.jpg', 'image/jpeg', 1, '2020-01-01T00:00:00', '');
		INSERT INTO assets (id, name, path, mime, size, taken_at, live_id, trashed) VALUES ('old', 'b.jpg', '2020/b.jpg', 'image/jpeg', 1, '2020-01-01T00:00:00', '', 1);
		INSERT INTO albums VALUES (7, 'Trip'); INSERT INTO album_assets VALUES (7, 'abc')`
	if _, err := db.Exec(old); err != nil {
		t.Fatal(err)
	}
	db.Close()

	library, err := OpenLibrary(photos, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.SetUp("Alex", testPassword); err != nil {
		t.Fatal(err)
	}
	albums, _ := alex(library).Albums()
	if len(albums) != 1 || albums[0].ID != 7 || albums[0].Count != 1 || !albums[0].IsMine {
		t.Errorf("album lost in upgrade: %+v", albums)
	}
	if asset, err := alex(library).Get("abc"); err != nil || asset.Hash != "abc" {
		t.Errorf("photo lost in upgrade: %+v (%v)", asset, err)
	}
	if trash, _ := alex(library).Trashed(); len(trash) != 1 || trash[0].DaysLeft == nil || *trash[0].DaysLeft != 30 {
		t.Errorf("what was in the trash should get the full time: %+v", trash)
	}
	if !exists(path + ".before-upgrade-4") {
		t.Error("no copy of the old database")
	}
}

func assertNoTempFiles(t *testing.T, library *Library) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(library.photos, incoming, "*"))
	if len(left) != 0 {
		t.Errorf("temp files left behind: %v", left)
	}
}
