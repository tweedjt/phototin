package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// pretendCloud answers like PhotoTin Cloud. The real one is tested in its own repository.
type pretendCloud struct {
	sync.Mutex
	files     map[string][]byte
	keptUntil string
	limit     int
	phone     string
}

func (c *pretendCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.Lock()
	defer c.Unlock()
	name := strings.TrimPrefix(r.URL.Path, "/vault/files/")
	used := 0
	for _, file := range c.files {
		used += len(file)
	}
	phone := r.Header.Get("PhotoTin-Phone")
	isOther := c.phone != "" && c.phone != phone
	switch {
	case r.Header.Get("Authorization") != "Bearer SECRET":
		w.WriteHeader(http.StatusUnauthorized)
	case r.URL.Path == "/vault/phone" && r.Method == "DELETE":
		if !isOther {
			c.phone = ""
		}
	case isOther && r.Method != "GET" && r.URL.RawQuery != "replace=yes":
		w.WriteHeader(http.StatusConflict)
	case r.URL.Path == "/vault/phone":
		c.phone = phone
	case r.URL.Path == "/vault":
		json.NewEncoder(w).Encode(CloudPlan{int64(c.limit), int64(used), len(c.files), c.keptUntil, isOther})
	case r.URL.Path == "/vault/files":
		json.NewEncoder(w).Encode(slices.Sorted(maps.Keys(c.files)))
	case r.Method == "PUT" && c.keptUntil != "":
		w.WriteHeader(http.StatusPaymentRequired)
	case r.Method == "PUT":
		content, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		if used+len(content) > c.limit {
			w.WriteHeader(http.StatusInsufficientStorage)
			return
		}
		c.files[name] = content
		sum := sha256.Sum256(content)
		json.NewEncoder(w).Encode(map[string]string{"hash": hex.EncodeToString(sum[:])})
	case r.Method == "DELETE":
		delete(c.files, name)
	case c.files[name] == nil:
		w.WriteHeader(http.StatusNotFound)
	default:
		w.Write(c.files[name])
	}
}

func connectCloud(t *testing.T, library *Library) (*pretendCloud, func()) {
	t.Helper()
	cloud := &pretendCloud{files: map[string][]byte{}, limit: 1e8}
	server := httptest.NewServer(cloud)
	t.Cleanup(server.Close)
	if err := library.ConnectCloud(server.URL + "/#SECRET"); err != nil {
		t.Fatal(err)
	}
	return cloud, func() {
		t.Helper()
		if err := library.copyAllToCloud(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCloudCopyAndRestore(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	photo := makeMedia(t, "a.jpg", "-Model=SecretCamera")
	first := uploadAsset(t, handler, photo)
	uploadAsset(t, handler, makeMedia(t, "b.jpg", "-Model=B"))
	cloud, copyAll := connectCloud(t, library)
	copyAll()

	status, err := library.CloudStatus()
	if err != nil || status.State != cloudOn || status.Copied != 2 || status.Total != 2 || status.Used == 0 {
		t.Errorf("got %+v (%v)", status, err)
	}
	if len(cloud.files) != 3 {
		t.Errorf("got %d files, want two photos and the database", len(cloud.files))
	}
	if status.PhotoBytes == 0 || status.VideoBytes != 0 || status.TrashBytes != 0 || status.PhotoBytes >= status.Used {
		t.Errorf("wrong idea of what is in the cloud: %+v", status)
	}
	moved := httptest.NewServer(cloud)
	defer moved.Close()
	if err := library.ConnectCloud(moved.URL + "/#SECRET"); err != nil {
		t.Fatal(err)
	}
	if status, _ := library.CloudStatus(); status.Copied != 2 {
		t.Errorf("everything would be sent again to a new address: %+v", status)
	}
	found, _ := library.find(first.ID)
	for name, content := range cloud.files {
		if bytes.Contains(content, []byte("SecretCamera")) || strings.Contains(name, found.Hash) || bytes.Contains(content, []byte("SQLite")) {
			t.Errorf("%s can be read in the cloud", name)
		}
	}

	list := func() string {
		cloud.Lock()
		defer cloud.Unlock()
		return string(cloud.files[cloudBackup+time.Now().UTC().Format(time.DateOnly)])
	}
	before := list()
	copyAll()
	if list() != before {
		t.Error("the list was sent again without news")
	}
	library.db.Exec(`UPDATE cloud_copies SET checked_at = datetime('now', '-3 minutes')`)
	library.set("cloud_database_at", time.Now().UTC().Add(-4*time.Minute).Format(time.DateTime))
	copyAll()
	if list() == before {
		t.Error("a restore would not know about the newest photos")
	}

	os.Remove(library.OriginalPath(found))
	if !library.repairFromCloud(found) {
		t.Error("a missing photo was not repaired from the cloud")
	}

	if !status.NeedsRecoveryFile {
		t.Error("nobody was told to save the recovery file")
	}
	saved := httptest.NewRecorder()
	API{library: library}.recoveryFile(saved, nil)
	recovery := saved.Body.String()
	if status, _ := library.CloudStatus(); status.NeedsRecoveryFile {
		t.Error("the recovery file was saved already")
	}
	link, _ := library.setting("cloud_link")
	if strings.Contains(recovery, "127.0.0.1") || !strings.Contains(recovery, "Connection: ") {
		t.Errorf("the recovery file should have a code, and no address: %s", recovery)
	}
	key, _ := library.setting("cloud_key")
	if old, err := readRecoveryFile(strings.NewReader("Connection: " + link + "\nKey: " + key)); err != nil || old.link() != link {
		t.Errorf("files from before do not work anymore: %v", err)
	}
	photos, data := t.TempDir(), t.TempDir()
	for range 2 { // a second time changes nothing
		if err := restoreCommand(photos, data, strings.NewReader(recovery)); err != nil {
			t.Fatal(err)
		}
	}
	if back, _ := os.ReadFile(filepath.Join(photos, found.Path)); !bytes.Equal(back, photo) {
		t.Error("the restored photo is not the same")
	}
	restored, err := OpenLibrary(photos, data)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := restored.RecoveryFile(); err != nil || again != recovery {
		t.Errorf("the restored PhotoTin is not connected: %v", err)
	}

	newer, _ := newServer(t)
	if err := newer.ConnectCloud(link); !errors.Is(err, errOtherServer) {
		t.Errorf("a new server took over the cloud of the old one: %v", err)
	}
	other, _ := newServer(t)
	if err := restoreCommand(other.photos, other.data, strings.NewReader(recovery)); err == nil {
		t.Error("restored over someone else's PhotoTin")
	}
}

func TestBringingEverythingBack(t *testing.T) {
	library, handler := newServer(t)
	photo := makeMedia(t, "a.jpg", "-Model=A")
	first := uploadAsset(t, handler, photo)
	uploadAsset(t, handler, makeMedia(t, "b.jpg", "-Model=B"))
	_, copyAll := connectCloud(t, library)
	copyAll()
	link, _ := library.setting("cloud_link")
	key, _ := library.setting("cloud_key")

	hasRestarted := make(chan bool, 1)
	normal := startAgain
	startAgain = func() { hasRestarted <- true }
	defer func() { startAgain = normal }()
	photos, data := t.TempDir(), t.TempDir()
	newer, err := OpenLibrary(photos, data)
	if err != nil {
		t.Fatal(err)
	}
	setupCode, _ := newer.SetupCode()
	ask := func(library *Library, code, key string, want int) string {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"code": code, "link": link, "key": key})
		recorder := httptest.NewRecorder()
		NewHandler(library, NewChecker(library)).ServeHTTP(recorder, httptest.NewRequest("POST", "/api/bring-back", bytes.NewReader(body)))
		if recorder.Code != want {
			t.Fatalf("got %d %s, want %d", recorder.Code, recorder.Body, want)
		}
		var answer struct{ Code string }
		json.Unmarshal(recorder.Body.Bytes(), &answer)
		return answer.Code
	}
	ask(newer, "WRONG", key, http.StatusForbidden)
	ask(newer, setupCode, newKey(), http.StatusUnprocessableEntity)
	ask(library, setupCode, key, http.StatusConflict) // it has an owner
	ticket := ask(newer, setupCode, key, http.StatusOK)
	<-hasRestarted

	newer.db.Close()
	if err := useReturnedDatabase(data); err != nil {
		t.Fatal(err)
	}
	if newer, err = OpenLibrary(photos, data); err != nil {
		t.Fatal(err)
	}
	if used, err := newer.useTicket(ticket, phoneTicket); err != nil || used.From != "Alex" {
		t.Errorf("the phone can't sign in: %+v %v", used, err)
	}
	if _, err := newer.LogIn("Alex", testPassword, ""); err != nil {
		t.Errorf("the old password should work: %v", err)
	}
	asset, err := newer.find(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewChecker(newer).checkAll(); err != nil {
		t.Fatal(err)
	}
	if problem, _ := newer.Problem(first.ID); problem != "" {
		t.Errorf("a photo that is on its way counts as %s", problem)
	}
	if path, err := newer.original(asset); err != nil || !exists(path) {
		t.Errorf("someone who looks at a photo should not have to wait for it: %v", err)
	}
	newer.FinishReturning()
	status, err := alex(newer).Status()
	if err != nil || status.Returning != nil || status.Photos != 2 || len(status.Problems) != 0 || status.Cloud.State == cloudOff {
		t.Errorf("got %+v (%v)", status, err)
	}
	if !exists(newer.importsFolder(User{ID: 1, Name: "Alex", IsAdmin: true})) {
		t.Error("there is no folder to import from")
	}
	if back, _ := os.ReadFile(newer.OriginalPath(asset)); !bytes.Equal(back, photo) {
		t.Error("the photo is not the same")
	}
}

func TestCloudKeepsDeletedPhotosForAWhile(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	asset := uploadAsset(t, handler, makeMedia(t, "a.jpg", "-Model=A"))
	cloud, copyAll := connectCloud(t, library)
	copyAll()
	key, _ := library.cloud()
	found, _ := library.find(asset.ID)
	name := key.nameFor(found.Hash)

	cloud.files[name] = []byte("damaged")
	library.db.Exec(`UPDATE cloud_copies SET checked_at = '2020-01-01'`)
	copyAll()
	copyAll()
	if string(cloud.files[name]) == "damaged" {
		t.Error("a damaged file was not sent again")
	}

	clear(cloud.files) // the plan ended for good, and was bought again
	copyAll()
	if cloud.files[name] == nil {
		t.Error("an emptied cloud was not filled again")
	}

	library.db.Exec(`DELETE FROM assets`)
	copyAll()
	if cloud.files[name] == nil {
		t.Error("deleted right away")
	}
	library.db.Exec(`UPDATE cloud_copies SET deleted_at = '2020-01-01'`)
	copyAll()
	if cloud.files[name] != nil {
		t.Error("never deleted")
	}
}

func TestCloudTrouble(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	cloud, copyAll := connectCloud(t, library)
	expectState := func(want string) {
		t.Helper()
		if status, err := library.CloudStatus(); err != nil || status.State != want {
			t.Errorf("got %+v (%v), want %s", status, err, want)
		}
	}
	uploadAsset(t, handler, makeMedia(t, "a.jpg", "-Model=A"))
	cloud.limit = 10
	library.copyAllToCloud()
	expectState(cloudFull)
	cloud.limit = 1e8
	copyAll()
	expectState(cloudOn)
	cloud.keptUntil = "2027-01-31"
	uploadAsset(t, handler, makeMedia(t, "b.jpg", "-Model=B"))
	copyAll()
	expectState(cloudEnded)
	library.db.Exec(`UPDATE settings SET value = replace(value, 'SECRET', 'OLD') WHERE key = 'cloud_link'`)
	library.copyAllToCloud()
	expectState(cloudRefused)
	library.DisconnectCloud()
	expectState(cloudOff)

	for _, link := range []string{"", "https://cloud.example.com", "http://cloud.example.com/#SECRET", "ftp://10.0.0.1/#SECRET"} {
		if err := library.ConnectCloud(link); err == nil {
			t.Errorf("accepted %q", link)
		}
	}
}

func TestCloudThatStopsAnswering(t *testing.T) {
	patience := cloudPatience
	cloudPatience = 300 * time.Millisecond
	defer func() { cloudPatience = patience }()
	isSlow := true
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isSlow {
			<-release
			return
		}
		io.Copy(io.Discard, r.Body)
		for range 6 { // longer than the patience, but always moving
			w.Write([]byte(" "))
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
		w.Write([]byte("{}"))
	}))
	defer server.Close()
	defer close(release)
	cloud, err := newCloud(server.URL+"/#SECRET", newKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.plan(); err != nil {
		t.Errorf("a slow answer is fine: %v", err)
	}
	isSlow = false
	if _, err := cloud.plan(); !errors.Is(offline(err), errCloudOffline) {
		t.Errorf("got %v", err)
	}
}
