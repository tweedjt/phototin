package main

import (
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Finding is one thing about the setup, in plain words.
type Finding struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Good  bool   `json:"good"`
}

const littleSpace = 10 * gigabyte

// SetupCheck looks for the mistakes that are easy to make and hard to notice.
func (l *Library) SetupCheck(r *http.Request) []Finding {
	return []Finding{
		checkFolder("Photo folder", l.photos, "PHOTOTIN_PHOTOS"),
		checkFolder("Data folder", l.data, "PHOTOTIN_DATA"),
		l.checkSpace(),
		l.checkCopies(),
		checkTimeZone(),
		l.checkConnection(r),
		checkRecognition(),
	}
}

func checkFolder(title, folder, setting string) Finding {
	if err := tryWriting(folder); err != nil {
		return Finding{title, cannotWrite(folder, setting), false}
	}
	mounts, _ := os.ReadFile("/proc/self/mountinfo")
	if isTemporary(string(mounts), folder) {
		return Finding{title, fmt.Sprintf("This folder is inside the container, so its contents can get lost in an update. Set %s to a folder on your server.", setting), false}
	}
	return Finding{title, "PhotoTin can write to it, and it is kept when the container is updated.", true}
}

func tryWriting(folder string) error {
	file, err := os.CreateTemp(folder, ".phototin-check-*")
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString("ok")
	return errors.Join(writeErr, file.Close(), os.Remove(file.Name()))
}

func cannotWrite(folder, setting string) string {
	return fmt.Sprintf("PhotoTin can't write to the folder behind %s. On your server, give it to user %d with: sudo chown -R %d:%d <folder>. The folder is the one in %s.",
		folder, os.Getuid(), os.Getuid(), os.Getgid(), setting)
}

// Docker gives folders that nobody chose a long random name.
var randomVolume = regexp.MustCompile(`/volumes/[0-9a-f]{64}/_data$`)

// isTemporary reads /proc/self/mountinfo, where the 4th field is the folder on the server and the 5th the one in here.
func isTemporary(mounts, folder string) bool {
	for line := range strings.Lines(mounts) {
		fields := strings.Fields(line)
		if len(fields) > 4 && fields[4] == folder {
			return randomVolume.MatchString(fields[3])
		}
	}
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

func (l *Library) checkSpace() Finding {
	free, _, err := diskSpace(l.photos)
	if err != nil {
		return Finding{"Free space", "PhotoTin can't tell how much room is left.", false}
	}
	if free < littleSpace {
		return Finding{"Free space", fmt.Sprintf("Only %.1f GB left. Make room, or move to a bigger disk.", float64(free)/gigabyte), false}
	}
	return Finding{"Free space", fmt.Sprintf("%.0f GB left.", float64(free)/gigabyte), true}
}

func (l *Library) checkCopies() Finding {
	const title = "Copy of your albums and accounts"
	at, err := l.lastBackup()
	if err != nil || at == nil || time.Since(*at) > 2*24*time.Hour {
		return Finding{title, "There is no recent copy in the photo folder. PhotoTin makes one every day, so look at this page again tomorrow.", false}
	}
	return Finding{title, "Copied to the photo folder every day. Your photos themselves need a backup on another disk.", true}
}

func checkTimeZone() Finding {
	zone, _ := time.Now().Zone()
	if os.Getenv("TZ") == "" || os.Getenv("TZ") == "UTC" {
		return Finding{"Time zone", "It is set to UTC. Set TZ to yours, such as America/New_York, so that photos without a time zone get the right day.", false}
	}
	return Finding{"Time zone", fmt.Sprintf("%s, where it is now %s.", zone, time.Now().Format("3:04 PM")), true}
}

func (l *Library) checkConnection(r *http.Request) Finding {
	const title = "Connection"
	public, _ := l.PublicAddress()
	if strings.HasPrefix(public, "http://") {
		return Finding{title, "The address for use away from home starts with http://, so others could read passwords and photos on the way. Use one with https://.", false}
	}
	if public == "" && r.Header.Get("X-Forwarded-Proto") != "https" {
		return Finding{title, "Fine at home. To use PhotoTin elsewhere, give it an https:// address first.", true}
	}
	return Finding{title, "Encrypted with https.", true}
}

func checkRecognition() Finding {
	const title = "Search in pictures"
	if os.Getenv("PHOTOTIN_RECOGNITION") == "off" {
		return Finding{title, "Turned off with PHOTOTIN_RECOGNITION.", true}
	}
	if !hasModels() {
		return Finding{title, "The recognition models are missing. The official container has them.", false}
	}
	return Finding{title, "Runs on this server. Photos never leave it.", true}
}

func (a API) setupCheck(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK, a.library.SetupCheck(r), nil)
}

var trouble = template.Must(template.New("").Parse(`<!DOCTYPE html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta http-equiv="refresh" content="15">
<title>PhotoTin</title>
<style>body{margin:0;min-height:100vh;display:grid;place-content:center;background:#0a1221;color:#fbf4e2;font:17px/1.5 system-ui}
main{max-width:34rem;padding:24px}h1{font-size:26px}p{overflow-wrap:anywhere}small{opacity:.7}</style>
<main><h1>PhotoTin can't start yet</h1>{{range .}}<p>{{.}}</p>{{end}}<small>This page tries again by itself.</small></main></html>`))

// explainTrouble shows what is wrong in the browser, instead of only in the log. Docker starts PhotoTin again
// once a minute, until it works.
func explainTrouble(address, photos, data string, problem error) {
	log.Print(problem)
	reasons := []string{}
	for setting, folder := range map[string]string{"PHOTOTIN_PHOTOS": photos, "PHOTOTIN_DATA": data} {
		if tryWriting(folder) != nil {
			reasons = append(reasons, cannotWrite(filepath.Clean(folder), setting))
		}
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "Something is wrong with PhotoTin's data. The log says why: docker compose logs phototin")
	}
	server := &http.Server{Addr: address, ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		trouble.Execute(w, reasons)
	})}
	go server.ListenAndServe()
	time.Sleep(time.Minute)
	os.Exit(1)
}
