package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
)

// The cloud copy is encrypted here with age before it leaves. The key is made on this server and
// never sent, so the cloud can't look at photos, or help anyone who loses the recovery file.
const (
	cloudOff         = "off"
	cloudOn          = "on"
	cloudUnreachable = "unreachable"
	cloudRefused     = "refused" // the cloud no longer knows this PhotoTin
	cloudEnded       = "ended"
	cloudFull        = "full"

	cloudInterval = time.Minute
	cloudBackup   = "db-" // and the date
)

var (
	errCloudRefused = errors.New("PhotoTin Cloud does not know this connection")
	errCloudEnded   = errors.New("the plan has ended")
	errCloudFull    = errors.New("PhotoTin Cloud is full")
	errOtherServer  = errors.New("PhotoTin Cloud still has the photos of an earlier server")
	errOtherPhone   = errors.New("PhotoTin Cloud is used by another phone now")
	errWrongKey     = errors.New("this key does not open the photos in the cloud")
	errCloudOffline = errors.New("PhotoTin Cloud can't be reached")
	errNoList       = errors.New("there is no copy of the albums and accounts in the cloud yet")
	errBadCloudLink = errors.New("that is not a connection to PhotoTin Cloud")
	cloudClient     = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 5 * time.Second},
	}
	cloudPatience = 2 * time.Minute // a slow connection can take this long for the last part
)

// moving ends a transfer that stands still. A phone that changes networks leaves its old connections
// behind, and nothing else would ever notice.
type moving struct {
	io.ReadCloser
	timer *time.Timer
	stop  context.CancelFunc
}

func (m moving) Read(part []byte) (int, error) {
	m.timer.Reset(cloudPatience)
	return m.ReadCloser.Read(part)
}

func (m moving) Close() error {
	m.timer.Stop()
	defer m.stop()
	return m.ReadCloser.Close()
}

// Cloud is a connection to PhotoTin Cloud, with the key for what is stored there.
type Cloud struct {
	address string
	secret  string
	key     *age.X25519Identity
	phone   string // which phone this is, for people without a server. Only one at a time can change things
}

type CloudPlan struct {
	Limit     int64  `json:"limit"`
	Used      int64  `json:"used"`
	Files     int    `json:"files"`
	KeptUntil string `json:"keptUntil"`

	OtherPhone bool `json:"otherPhone"`
}

type CloudStatus struct {
	CloudPlan
	State  string `json:"state"`
	Total  int    `json:"total"`
	Copied int    `json:"copied"`

	PhotoBytes int64 `json:"photoBytes"`
	VideoBytes int64 `json:"videoBytes"`
	TrashBytes int64 `json:"trashBytes"`

	NeedsRecoveryFile bool `json:"needsRecoveryFile"` // the key is only on this server
}

// newCloud takes a link such as https://cloud.example.com/#SECRET. Without https the
// address must be private, because the secret would be readable on the way.
func newCloud(link, key string) (*Cloud, error) {
	if known, err := base64.RawURLEncoding.DecodeString(link); err == nil {
		link = string(known)
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host == "" || parsed.Fragment == "" {
		return nil, errBadCloudLink
	}
	ip := net.ParseIP(parsed.Hostname())
	isPrivate := ip != nil && (ip.IsPrivate() || ip.IsLoopback())
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isPrivate) {
		return nil, errBadCloudLink
	}
	identity, err := age.ParseX25519Identity(strings.TrimSpace(key))
	if err != nil {
		return nil, errWrongKey
	}
	return &Cloud{address: parsed.Scheme + "://" + parsed.Host, secret: parsed.Fragment, key: identity}, nil
}

func (c *Cloud) link() string { return c.address + "/#" + c.secret }

// code is the link for people to keep. An address would only raise questions.
func (c *Cloud) code() string { return base64.RawURLEncoding.EncodeToString([]byte(c.link())) }

// nameFor hides which photo a file is. The same photo always gets the same name.
func (c *Cloud) nameFor(hash string) string {
	mac := hmac.New(sha256.New, []byte(c.key.String()))
	mac.Write([]byte(hash))
	return hex.EncodeToString(mac.Sum(nil))
}

// sending is the part of a transfer that goes up. The answer comes after it.
type sending struct {
	io.Reader
	timer *time.Timer
}

func (s *sending) Read(part []byte) (int, error) {
	s.timer.Reset(cloudPatience)
	return s.Reader.Read(part)
}

func (c *Cloud) send(method, path string, body io.Reader) (*http.Response, error) {
	ctx, stop := context.WithCancel(context.Background())
	timer := time.AfterFunc(cloudPatience, stop)
	if body != nil {
		body = &sending{body, timer}
	}
	request, err := http.NewRequestWithContext(ctx, method, c.address+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.secret)
	if c.phone != "" {
		request.Header.Set("PhotoTin-Phone", c.phone)
	}
	response, err := cloudClient.Do(request)
	if err != nil {
		timer.Stop()
		stop()
		return nil, err
	}
	response.Body = moving{response.Body, timer, stop}
	if response.StatusCode == http.StatusOK {
		return response, nil
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized:
		return nil, errCloudRefused
	case http.StatusPaymentRequired:
		return nil, errCloudEnded
	case http.StatusInsufficientStorage:
		return nil, errCloudFull
	case http.StatusConflict:
		return nil, errOtherPhone
	case http.StatusNotFound:
		return nil, os.ErrNotExist
	}
	return nil, fmt.Errorf("PhotoTin Cloud answered %s", response.Status)
}

func (c *Cloud) ask(path string, answer any) error {
	response, err := c.send("GET", path, nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	return json.NewDecoder(response.Body).Decode(answer)
}

func (c *Cloud) plan() (plan CloudPlan, err error) {
	err = c.ask("/vault", &plan)
	return plan, err
}

func (c *Cloud) names() (names []string, err error) {
	err = c.ask("/vault/files", &names)
	slices.Sort(names)
	return names, err
}

// upload encrypts a file on the way. It fails unless the file still has this hash, and arrived whole.
func (c *Cloud) upload(path, name, hash string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	reader, writer := io.Pipe()
	defer reader.Close()
	sent := sha256.New()
	go func() { writer.CloseWithError(encrypt(io.MultiWriter(writer, sent), file, hash, c.key.Recipient())) }()
	response, err := c.send("PUT", "/vault/files/"+name, reader)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var saved struct{ Hash string }
	if err := json.NewDecoder(response.Body).Decode(&saved); err != nil {
		return err
	}
	if saved.Hash != hex.EncodeToString(sent.Sum(nil)) {
		return errors.New("a file did not arrive in one piece")
	}
	return nil
}

func encrypt(to io.Writer, from io.Reader, hash string, recipient age.Recipient) error {
	sealed, err := age.Encrypt(to, recipient)
	if err != nil {
		return err
	}
	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(sealed, sum), from); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != hash {
		return errDamagedSource
	}
	return sealed.Close()
}

// download writes a file and returns the hash of its contents.
func (c *Cloud) download(name string, to io.Writer) (string, error) {
	response, err := c.send("GET", "/vault/files/"+name, nil)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	opened, err := age.Decrypt(response.Body, c.key)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(to, sum), opened)
	return hex.EncodeToString(sum.Sum(nil)), err
}

// fetch puts an original back in its place.
func (c *Cloud) fetch(asset Asset, photos string) error {
	file, err := os.CreateTemp(filepath.Join(photos, incoming), "cloud-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	hash, err := c.download(c.nameFor(asset.Hash), file)
	if err != nil {
		return err
	}
	if hash != asset.Hash {
		return errDamagedSource
	}
	if err := errors.Join(file.Chmod(0o644), file.Sync(), file.Close()); err != nil {
		return err
	}
	return moveInto(file.Name(), filepath.Join(photos, asset.Path))
}

func (c *Cloud) remove(name string) error {
	response, err := c.send("DELETE", "/vault/files/"+name, nil)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

// cloud is nil when there is no cloud copy.
func (l *Library) cloud() (*Cloud, error) {
	link, err := l.setting("cloud_link")
	if err != nil || link == "" {
		return nil, err
	}
	key, err := l.setting("cloud_key")
	if err != nil {
		return nil, err
	}
	cloud, err := newCloud(link, key)
	if err != nil {
		return nil, err
	}
	cloud.phone, err = l.setting("cloud_phone")
	return cloud, err
}

func newKey() string {
	key, err := age.GenerateX25519Identity()
	if err != nil {
		panic(err) // there is no randomness
	}
	return key.String()
}

// ConnectCloud keeps the key of an earlier connection, so its recovery file stays good.
func (l *Library) ConnectCloud(link string) error {
	key, err := l.setting("cloud_key")
	if err != nil {
		return err
	}
	key = cmp.Or(key, newKey())
	cloud, err := newCloud(link, key)
	if err != nil {
		return err
	}
	if _, err := cloud.plan(); err != nil {
		return err
	}
	if err := cloud.belongsToUs(); err != nil {
		return err
	}
	if err := l.set("cloud_key", key); err != nil {
		return err
	}
	known, err := l.setting("cloud_link")
	if err != nil {
		return err
	}
	if _, secret, _ := strings.Cut(known, "#"); secret != cloud.secret { // otherwise what is there stays known, also at a new address
		if _, err := l.db.Exec(`DELETE FROM cloud_copies`); err != nil {
			return err
		}
	}
	return l.set("cloud_link", cloud.link())
}

// belongsToUs makes sure that a new server doesn't slowly replace what an earlier one kept there.
func (c *Cloud) belongsToUs() error {
	names, err := c.names()
	if err != nil || len(names) == 0 {
		return err
	}
	if _, err := c.newestList(io.Discard); errors.Is(err, errWrongKey) {
		return errOtherServer
	} else if !errors.Is(err, errNoList) {
		return err
	}
	return nil
}

// DisconnectCloud leaves the files where they are.
func (l *Library) DisconnectCloud() error {
	_, err := l.db.Exec(`DELETE FROM settings WHERE key = 'cloud_link'`)
	return err
}

func (l *Library) CloudStatus() (CloudStatus, error) {
	link, err := l.setting("cloud_link")
	if err != nil || link == "" {
		return CloudStatus{State: cloudOff}, err
	}
	status := CloudStatus{State: cloudOn}
	if known := l.cloudNews.Load(); known != nil {
		status = *known
	}
	err = l.db.QueryRow(`SELECT count(DISTINCT hash), count(DISTINCT hash) FILTER (WHERE hash IN (SELECT hash FROM cloud_copies))
		FROM assets`).Scan(&status.Total, &status.Copied)
	if err != nil {
		return status, err
	}
	err = l.db.QueryRow(`SELECT COALESCE(sum(size) FILTER (WHERE NOT trashed AND NOT is_video), 0),
		COALESCE(sum(size) FILTER (WHERE NOT trashed AND is_video), 0), COALESCE(sum(size) FILTER (WHERE trashed), 0)
		FROM (SELECT max(size) AS size, min(trashed) AS trashed, max(mime LIKE 'video/%' AND NOT is_motion) AS is_video
			FROM items WHERE hash IN (SELECT hash FROM cloud_copies) GROUP BY hash)`).
		Scan(&status.PhotoBytes, &status.VideoBytes, &status.TrashBytes)
	if err != nil {
		return status, err
	}
	status.NeedsRecoveryFile, err = l.needsRecoveryFile()
	return status, err
}

func (l *Library) CopyToCloud() {
	interval := cloudInterval
	if l.isPhone { // the app may be closed soon
		interval /= 4
	}
	for !l.isClosed.Load() {
		if err := l.copyAllToCloud(); err != nil {
			log.Printf("cloud copy: %v", err)
		}
		select {
		case <-l.wakeCloud:
		case <-time.After(interval):
		}
	}
}

func (l *Library) copyAllToCloud() error {
	cloud, err := l.cloud()
	if err != nil || cloud == nil {
		return err
	}
	if l.isPhone && cloud.phone == "" { // from before there was one phone at a time
		if cloud, err = l.useThisPhone(false); err != nil {
			return errors.Join(err, l.signOutPhone(err))
		}
	}
	if err := l.askCloud(cloud); err != nil {
		return err
	}
	if !l.isPhone { // a phone has nothing to send again
		if err := l.findMissingInCloud(cloud); err != nil {
			return err
		}
	}
	err = errors.Join(l.sendPhotos(cloud), l.sendDatabase(cloud, false), l.forgetInCloud(cloud))
	if l.isPhone {
		err = errors.Join(err, l.tidyPhone())
	} else {
		err = errors.Join(err, l.recheckInCloud(cloud))
	}
	return errors.Join(err, l.askCloud(cloud))
}

// findMissingInCloud notices a cloud that was emptied, such as after a plan ended for good. What is gone is sent again.
func (l *Library) findMissingInCloud(cloud *Cloud) error {
	rows, err := l.db.Query(`SELECT hash FROM cloud_copies`)
	if err != nil {
		return err
	}
	hashes, err := collect(rows, func(row scanner) (hash string, err error) { return hash, row.Scan(&hash) })
	if err != nil || l.cloudNews.Load().Files >= len(hashes) {
		return err
	}
	names, err := cloud.names()
	if err != nil {
		return err
	}
	for _, hash := range hashes {
		if _, isThere := slices.BinarySearch(names, cloud.nameFor(hash)); isThere {
			continue
		}
		if _, err := l.db.Exec(`DELETE FROM cloud_copies WHERE hash = ?`, hash); err != nil {
			return err
		}
	}
	return nil
}

// askCloud remembers how the cloud is doing, for the Backup page.
func (l *Library) askCloud(cloud *Cloud) error {
	plan, err := cloud.plan()
	news := CloudStatus{CloudPlan: plan, State: cloudOn}
	if last := l.cloudNews.Load(); err != nil && last != nil {
		news.CloudPlan = last.CloudPlan
	}
	switch {
	case errors.Is(err, errCloudRefused):
		news.State = cloudRefused
	case err != nil:
		news.State = cloudUnreachable
	case plan.KeptUntil != "":
		news.State = cloudEnded
	case l.cloudIsFull.Load():
		news.State = cloudFull
	}
	l.cloudNews.Store(&news)
	if l.isPhone && plan.OtherPhone {
		return errors.Join(errOtherPhone, l.signOutPhone(errOtherPhone))
	}
	if l.isPhone && err == nil {
		return l.SetPlan(Plan{Limit: plan.Limit, KeptUntil: plan.KeptUntil})
	}
	return err
}

func (l *Library) sendPhotos(cloud *Cloud) error {
	rows, err := l.db.Query(`SELECT id, path, mime, hash, size FROM assets WHERE hash NOT IN (SELECT hash FROM cloud_copies)
		GROUP BY hash ORDER BY max(created_at) DESC`)
	if err != nil {
		return err
	}
	waiting, err := collect(rows, func(row scanner) (a Asset, err error) { return a, row.Scan(&a.ID, &a.Path, &a.Mime, &a.Hash, &a.Size) })
	if err != nil {
		return err
	}
	l.cloudIsFull.Store(false)
	plan := l.cloudNews.Load().CloudPlan
	left := plan.Limit - plan.Used
	for number, asset := range waiting {
		err := errCloudFull
		if asset.Size < left {
			err = l.sendPhoto(cloud, asset)
		}
		if errors.Is(err, errCloudFull) {
			l.cloudIsFull.Store(true) // smaller ones may still fit
			continue
		}
		if errors.Is(err, errDamagedSource) || errors.Is(err, os.ErrNotExist) {
			log.Printf("not sent to the cloud: %s: %v", asset.Path, err)
			continue // the file check deals with these
		}
		if errors.Is(err, errCloudEnded) {
			return nil
		}
		if err != nil {
			return err
		}
		left -= asset.Size
		if number%20 == 0 {
			l.askCloud(cloud)
		}
		if link, err := l.setting("cloud_link"); err != nil || link != cloud.link() {
			return err // disconnected meanwhile
		}
	}
	return nil
}

// sendPhoto also sends the previews from a phone, for when it is replaced by another one.
func (l *Library) sendPhoto(cloud *Cloud, asset Asset) error {
	if l.isPhone {
		if err := l.sendPreviews(cloud, asset); err != nil {
			return err
		}
	}
	if err := cloud.upload(l.OriginalPath(asset), cloud.nameFor(asset.Hash), asset.Hash); err != nil {
		return err
	}
	_, err := l.db.Exec(`INSERT INTO cloud_copies (hash, checked_at) VALUES (?, datetime('now')) ON CONFLICT DO NOTHING`, asset.Hash)
	return err
}

// sendDatabase sends the albums and accounts every day, once a batch of new photos is done, and every hour during a long one.
func (l *Library) sendDatabase(cloud *Cloud, isUrgent bool) error {
	l.sendingList.Lock()
	defer l.sendingList.Unlock()
	if l.cloudNews.Load().State == cloudEnded {
		return nil
	}
	names, err := cloud.names()
	if err != nil {
		return err
	}
	backups := slices.DeleteFunc(names, func(name string) bool { return !strings.HasPrefix(name, cloudBackup) })
	today := cloudBackup + time.Now().UTC().Format(time.DateOnly)
	if len(backups) > 0 {
		today = max(today, backups[len(backups)-1]) // the newest has to stay the last one, whatever a clock says
	}
	last, err := l.setting("cloud_database_at")
	if err != nil {
		return err
	}
	var hasNews bool
	quiet := "-2 minutes" // without the list, a restore doesn't know about the photos that just went up
	if l.isPhone {        // it may be closed soon
		quiet = "-10 seconds"
	}
	err = l.db.QueryRow(`SELECT (?2 OR ?1 < datetime('now', '-1 hour') OR (SELECT max(checked_at) FROM cloud_copies) < datetime('now', ?3))
		AND EXISTS (SELECT 1 FROM cloud_copies WHERE checked_at >= ?1)`, last, isUrgent, quiet).Scan(&hasNews)
	if err != nil {
		return err
	}
	if !hasNews && slices.Contains(backups, today) {
		return nil
	}

	snapshot := filepath.Join(l.data, "tmp", "for-the-cloud.db")
	os.Remove(snapshot)
	defer os.Remove(snapshot)
	if _, err := l.db.Exec(`VACUUM INTO ?`, snapshot); err != nil {
		return err
	}
	found, err := inspect(snapshot)
	if err != nil {
		return err
	}
	err = cloud.upload(snapshot, today, found.hash)
	if errors.Is(err, errCloudFull) {
		l.cloudIsFull.Store(true)
	}
	if err != nil {
		return err
	}
	if err := l.set("cloud_database_at", time.Now().UTC().Format(time.DateTime)); err != nil {
		return err
	}
	for len(backups) > backupsToKeep { // the oldest come first
		if err := cloud.remove(backups[0]); err != nil {
			return err
		}
		backups = backups[1:]
	}
	return nil
}

// forgetInCloud keeps deleted photos as long as the second copy does.
func (l *Library) forgetInCloud(cloud *Cloud) error {
	_, err := l.db.Exec(`UPDATE cloud_copies SET deleted_at = CASE
		WHEN hash IN (SELECT hash FROM assets) THEN NULL ELSE COALESCE(deleted_at, datetime('now')) END`)
	if err != nil {
		return err
	}
	rows, err := l.db.Query(`SELECT hash FROM cloud_copies WHERE deleted_at < datetime('now', ?)`, keepDeleted)
	if err != nil {
		return err
	}
	expired, err := collect(rows, func(row scanner) (hash string, err error) { return hash, row.Scan(&hash) })
	if err != nil {
		return err
	}
	for _, hash := range expired {
		err := cloud.remove(cloud.nameFor(hash))
		for size := range previewSizes {
			if l.isPhone {
				err = errors.Join(err, cloud.remove(cloud.nameFor(previewName(hash, size))))
			}
		}
		if err != nil {
			return err
		}
		if _, err := l.db.Exec(`DELETE FROM cloud_copies WHERE hash = ?`, hash); err != nil {
			return err
		}
	}
	return nil
}

// recheckInCloud opens one file at a time again. A missing or damaged one is sent again.
func (l *Library) recheckInCloud(cloud *Cloud) error {
	rows, err := l.db.Query(`SELECT hash FROM cloud_copies WHERE deleted_at IS NULL AND checked_at < datetime('now', ?)
		ORDER BY checked_at LIMIT 1`, recheckCopies)
	if err != nil {
		return err
	}
	oldest, err := collect(rows, func(row scanner) (hash string, err error) { return hash, row.Scan(&hash) })
	if err != nil || len(oldest) == 0 {
		return err
	}
	found, err := cloud.download(cloud.nameFor(oldest[0]), io.Discard)
	var isOffline net.Error
	if errors.As(err, &isOffline) {
		return err
	}
	if err != nil || found != oldest[0] {
		log.Print("cloud copy: a file was damaged and will be sent again")
		_, err = l.db.Exec(`DELETE FROM cloud_copies WHERE hash = ?`, oldest[0])
		return err
	}
	_, err = l.db.Exec(`UPDATE cloud_copies SET checked_at = datetime('now') WHERE hash = ?`, oldest[0])
	return err
}

// repairFromCloud replaces a missing or damaged original.
func (l *Library) repairFromCloud(asset Asset) bool {
	cloud, err := l.cloud()
	if err != nil || cloud == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := cloud.fetch(asset, l.photos); err != nil {
		return false
	}
	log.Printf("file check: repaired %s from the cloud", asset.Path)
	return true
}

const recoveryText = `PhotoTin recovery file

This file opens your photos in PhotoTin Cloud. Keep it somewhere safe, but not
only on your %s: print it, or save it with your passwords. Nobody can make
a new one for you, and anyone who has it can see your photos.

%sKey: %s

%s
`

const recoverOnServer = `To get everything back, put this file next to PhotoTin's compose.yaml on a new
server, before starting PhotoTin there:

  docker compose run --rm -T phototin phototin restore < phototin-recovery.txt`

const recoverOnPhone = `On a new phone, install PhotoTin and sign in to your PhotoTin account. If it
asks for your key, enter the one above.`

// needsRecoveryFile is about the file as it is now. A new connection or key makes an old one useless.
func (l *Library) needsRecoveryFile() (bool, error) {
	cloud, err := l.cloud()
	if err != nil || cloud == nil {
		return false, err
	}
	saved, err := l.setting("recovery_saved")
	return saved != cloud.fingerprint(), err
}

func (c *Cloud) fingerprint() string { return hashSecret(c.link() + c.key.String()) }

func (l *Library) RecoveryFile() (string, error) {
	cloud, err := l.cloud()
	if err != nil {
		return "", err
	}
	if cloud == nil {
		return "", ErrNotFound
	}
	if l.isPhone {
		return fmt.Sprintf(recoveryText, "phone", "", cloud.key, recoverOnPhone), nil
	}
	return fmt.Sprintf(recoveryText, "server", "Connection: "+cloud.code()+"\n", cloud.key, recoverOnServer), nil
}

func readRecoveryFile(file io.Reader) (*Cloud, error) {
	content, err := io.ReadAll(io.LimitReader(file, 10_000))
	if err != nil {
		return nil, err
	}
	var link, key string
	for line := range strings.Lines(string(content)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
		switch name {
		case "Connection":
			link = strings.TrimSpace(value)
		case "Key":
			key = strings.TrimSpace(value)
		}
	}
	return newCloud(link, key)
}

// restoreCommand brings everything back to an empty PhotoTin. It can be run again after a stop.
func restoreCommand(photos, data string, recovery io.Reader) error {
	cloud, err := readRecoveryFile(recovery)
	if err != nil {
		return err
	}
	library, err := OpenLibrary(photos, data)
	if err != nil {
		return err
	}
	isEmpty, err := library.NeedsSetup()
	if err != nil {
		return err
	}
	key, err := library.setting("cloud_key")
	if err != nil {
		return err
	}
	if !isEmpty && key != cloud.key.String() {
		return errors.New("this PhotoTin is already in use. Restore to an empty one")
	}
	if isEmpty {
		library.db.Close()
		if err := restoreDatabase(cloud, data); err != nil {
			return err
		}
		if library, err = OpenLibrary(photos, data); err != nil {
			return err
		}
	}
	if err := library.set("cloud_link", cloud.link()); err != nil { // the cloud may have moved since the list was sent
		return err
	}
	return library.restorePhotos(cloud)
}

// newestList is the last copy of the albums and accounts. Only the right key opens it.
func (c *Cloud) newestList(to io.Writer) (name string, err error) {
	names, err := c.names()
	if err != nil {
		return "", err
	}
	for _, found := range names {
		if strings.HasPrefix(found, cloudBackup) {
			name = max(name, found)
		}
	}
	if name == "" {
		return "", errNoList
	}
	_, err = c.download(name, to)
	var wrongKey *age.NoIdentityMatchError
	if errors.As(err, &wrongKey) {
		return "", errWrongKey
	}
	return name, err
}

func restoreDatabase(cloud *Cloud, data string) error {
	var database bytes.Buffer
	newest, err := cloud.newestList(&database)
	if err != nil {
		return err
	}
	fmt.Printf("Albums and accounts are from %s.\n", strings.TrimPrefix(newest, cloudBackup))
	path := filepath.Join(data, "phototin.db")
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
	unfinished := path + ".restoring"
	return errors.Join(os.WriteFile(unfinished, database.Bytes(), 0o600), os.Rename(unfinished, path))
}

func (l *Library) restorePhotos(cloud *Cloud) error {
	users, err := l.Users()
	if err != nil {
		return err
	}
	for _, user := range users {
		if err := os.MkdirAll(l.importsFolder(user), 0o755); err != nil {
			return err
		}
	}
	rows, err := l.db.Query(`SELECT path, hash FROM assets ORDER BY taken_at DESC`)
	if err != nil {
		return err
	}
	assets, err := collect(rows, func(row scanner) (a Asset, err error) { return a, row.Scan(&a.Path, &a.Hash) })
	if err != nil {
		return err
	}
	missing := 0
	for number, asset := range assets {
		l.returned.Store(&Returning{Done: number, Total: len(assets)})
		if found, err := inspect(l.OriginalPath(asset)); err == nil && found.hash == asset.Hash {
			continue
		}
		err := cloud.fetch(asset, l.photos)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errDamagedSource) {
			fmt.Printf("Not in the cloud: %s\n", asset.Path)
			missing++
			continue
		}
		if err != nil {
			return fmt.Errorf("stopped at %d of %d, run this again to carry on: %w", number, len(assets), err)
		}
		if (number+1)%100 == 0 {
			fmt.Printf("%d of %d\n", number+1, len(assets))
		}
	}
	fmt.Printf("%d of %d photos and videos are back.\n", len(assets)-missing, len(assets))
	return nil
}

func (a API) cloudStatus(w http.ResponseWriter, _ *http.Request) {
	status, err := a.library.CloudStatus()
	respond(w, http.StatusOK, status, err)
}

// startCloud gets the connection from the app, right after someone bought a plan.
func (a API) startCloud(w http.ResponseWriter, r *http.Request) {
	var body struct{ Link string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, errBadCloudLink.Error(), http.StatusBadRequest)
		return
	}
	err := a.library.ConnectCloud(body.Link)
	if errors.Is(err, errOtherServer) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		log.Printf("connecting to the cloud: %v", err)
		http.Error(w, "your server could not connect to PhotoTin Cloud", http.StatusBadGateway)
		return
	}
	select {
	case a.library.wakeCloud <- struct{}{}:
	default:
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a API) stopCloud(w http.ResponseWriter, _ *http.Request) {
	finish(w, a.library.DisconnectCloud())
}

func (a API) recoveryFile(w http.ResponseWriter, _ *http.Request) {
	text, err := a.library.RecoveryFile()
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="phototin-recovery.txt"`)
	if _, err := io.WriteString(w, text); err != nil {
		return
	}
	if err := a.library.rememberRecoveryFile(); err != nil {
		log.Printf("recovery file: %v", err)
	}
}

// cloudKey is for the app of whoever runs this server. It keeps the key with their other passwords.
func (a API) cloudKey(w http.ResponseWriter, _ *http.Request) {
	cloud, err := a.library.cloud()
	if err == nil && cloud == nil {
		err = ErrNotFound
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, map[string]string{"key": cloud.key.String()}, nil)
}

func (a API) cloudKeyIsKept(w http.ResponseWriter, _ *http.Request) {
	finish(w, a.library.rememberRecoveryFile())
}

func (l *Library) rememberRecoveryFile() error {
	cloud, err := l.cloud()
	if err != nil || cloud == nil {
		return err
	}
	return l.set("recovery_saved", cloud.fingerprint())
}

// offline tells a missing connection from everything else.
func offline(err error) error {
	var failed *url.Error
	if errors.As(err, &failed) {
		return errCloudOffline
	}
	return err
}

func previewName(hash, size string) string { return size + ":" + hash }
