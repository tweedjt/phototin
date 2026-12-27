package main

import (
	"cmp"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webFiles embed.FS

//go:embed LICENSE
var license []byte

type API struct {
	library *Library
	checker *Checker
}

func NewHandler(library *Library, checker *Checker) http.Handler {
	api := API{library, checker}
	web, _ := fs.Sub(webFiles, "web")

	private := http.NewServeMux()
	private.HandleFunc("GET /api/months", api.months)
	private.HandleFunc("GET /api/assets", api.list)
	private.HandleFunc("POST /api/assets", api.upload)
	private.HandleFunc("GET /api/assets/{id}", api.get)
	private.HandleFunc("PATCH /api/assets/{id}", api.update)
	private.HandleFunc("GET /api/assets/{id}/original", api.original)
	private.HandleFunc("GET /api/assets/{id}/preview/{size}", api.preview)
	private.HandleFunc("DELETE /api/trash", api.emptyTrash)
	private.HandleFunc("GET /api/hidden", api.hiddenState)
	private.HandleFunc("POST /api/hidden", api.openHidden)
	private.HandleFunc("DELETE /api/hidden", api.lockHidden)
	private.HandleFunc("POST /api/hidden/phone", api.openHiddenOnPhone)
	private.HandleFunc("GET /api/albums", api.albums)
	private.HandleFunc("POST /api/albums", api.createAlbum)
	private.HandleFunc("PATCH /api/albums/{id}", api.renameAlbum)
	private.HandleFunc("DELETE /api/albums/{id}", api.deleteAlbum)
	private.HandleFunc("PUT /api/albums/{id}/assets/{asset}", api.addToAlbum)
	private.HandleFunc("DELETE /api/albums/{id}/assets/{asset}", api.removeFromAlbum)
	private.HandleFunc("PUT /api/albums/{id}/people", api.setMembers)
	private.HandleFunc("DELETE /api/albums/{id}/people/me", api.leaveAlbum)
	private.HandleFunc("GET /api/suggestions", api.suggestions)
	private.HandleFunc("GET /api/map", api.pins)
	private.HandleFunc("POST /api/edit", api.edit)
	private.HandleFunc("GET /api/places", api.places)
	private.HandleFunc("GET /api/recaps", api.recapYears)
	private.HandleFunc("GET /api/recaps/{year}", api.recap)
	private.HandleFunc("GET /api/widget", api.widgetPhotos)
	private.HandleFunc("GET /api/memories", api.memories)
	private.HandleFunc("POST /api/download", api.download)
	private.HandleFunc("GET /api/similar", api.similar)
	private.HandleFunc("POST /api/similar/reviewed", api.reviewed)
	private.HandleFunc("GET /api/shares", api.shares)
	private.HandleFunc("POST /api/shares", api.createShare)
	private.HandleFunc("DELETE /api/shares/{token}", api.deleteShare)
	private.HandleFunc("GET /api/export", api.exportZip)
	private.HandleFunc("GET /api/export/years", api.exportYears)
	private.HandleFunc("GET /api/export/files", api.exportFiles)
	private.HandleFunc("GET /api/export/photos.csv", api.exportList)
	private.HandleFunc("GET /api/faces", api.faceStatus)
	private.HandleFunc("PUT /api/faces", requireBrowser(api.setFaces))
	private.HandleFunc("GET /api/faces/same", api.samePerson)
	private.HandleFunc("POST /api/faces/same", api.answerSamePerson)
	private.HandleFunc("GET /api/assets/{id}/text", api.textIn)
	private.HandleFunc("GET /api/faces/people", api.facePeople)
	private.HandleFunc("PATCH /api/faces/people/{id}", api.changeFacePerson)
	private.HandleFunc("GET /api/faces/people/{id}/picture", api.faceImage)
	private.HandleFunc("DELETE /api/faces/people/{id}/assets/{asset}", api.notThisPerson)
	private.HandleFunc("POST /api/linked", requireBrowser(api.link))
	private.HandleFunc("DELETE /api/linked/{provider}", requireBrowser(api.unlink))
	private.HandleFunc("POST /api/finish", api.finishBackup)
	private.HandleFunc("GET /api/setup-check", requireAdmin(api.setupCheck))
	private.HandleFunc("GET /api/copy", requireAdmin(api.copyStatus))
	private.HandleFunc("POST /api/copy", requireAdmin(api.startCopy))
	private.HandleFunc("DELETE /api/copy", requireAdmin(api.stopCopy))
	private.HandleFunc("GET /api/cloud", requireAdmin(api.cloudStatus))
	private.HandleFunc("POST /api/cloud", requireAdmin(api.startCloud))
	private.HandleFunc("DELETE /api/cloud", requireAdmin(api.stopCloud))
	private.HandleFunc("GET /api/cloud/recovery", requireAdmin(api.recoveryFile))
	private.HandleFunc("GET /api/cloud/key", requireAdmin(api.cloudKey))
	private.HandleFunc("POST /api/cloud/key", requireAdmin(api.cloudKeyIsKept))
	private.HandleFunc("GET /api/archives", api.archiveProgress)
	private.HandleFunc("POST /api/archives", api.uploadArchive)
	private.HandleFunc("GET /api/status", api.status)
	private.HandleFunc("POST /api/check", requireAdmin(api.check))
	private.HandleFunc("POST /api/logout", api.logOut)
	private.HandleFunc("PUT /api/password", api.requirePassword(api.changePassword))
	private.HandleFunc("POST /api/first-password", requireBrowser(api.chooseFirstPassword))
	private.HandleFunc("PUT /api/name", requireBrowser(api.rename))
	private.HandleFunc("GET /api/security", api.security)
	private.HandleFunc("POST /api/codes/start", api.requirePassword(api.startCodes))
	private.HandleFunc("POST /api/codes/confirm", requireBrowser(api.confirmCodes))
	private.HandleFunc("POST /api/codes/remove", api.requirePassword(api.removeCodes))
	private.HandleFunc("POST /api/passkeys/start", api.requirePassword(api.startPasskey))
	private.HandleFunc("POST /api/passkeys/finish", requireBrowser(api.finishPasskey))
	private.HandleFunc("DELETE /api/passkeys/{id}", requireBrowser(api.deletePasskey))
	private.HandleFunc("GET /api/devices", requireBrowser(api.devices))
	private.HandleFunc("DELETE /api/devices/{id}", requireBrowser(api.signOutDevice))
	private.HandleFunc("DELETE /api/other-devices", requireBrowser(api.signOutOthers))
	private.HandleFunc("POST /api/keys", requireBrowser(api.createKey))
	private.HandleFunc("GET /api/people", api.people)
	private.HandleFunc("POST /api/people", requireAdmin(api.addPerson))
	private.HandleFunc("PUT /api/people/{id}/password", requireAdmin(api.resetPassword))
	private.HandleFunc("POST /api/phones", requireBrowser(api.addPhone))
	private.HandleFunc("DELETE /api/phone", api.disconnectPhone)
	private.HandleFunc("GET /api/phones/{id}", api.phoneStatus)
	private.HandleFunc("GET /api/address", api.address)
	private.HandleFunc("PUT /api/address", requireAdmin(api.setAddress))
	private.HandleFunc("GET /api/invites", requireAdmin(api.invites))
	private.HandleFunc("POST /api/invites", requireAdmin(api.invite))
	private.HandleFunc("DELETE /api/invites/{id}", requireAdmin(api.cancelInvite))
	private.HandleFunc("GET /api/default-limit", requireAdmin(api.defaultLimit))
	private.HandleFunc("PUT /api/default-limit", requireAdmin(api.setDefaultLimit))
	private.HandleFunc("PUT /api/people/{id}/limit", requireAdmin(api.setLimit))
	private.HandleFunc("DELETE /api/people/{id}", requireAdmin(api.deletePerson))

	public := http.NewServeMux()
	public.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	public.HandleFunc("OPTIONS /api/assets", noResumableUploads)
	public.HandleFunc("GET /api/session", api.session)
	public.HandleFunc("GET /api/enter", api.enter)
	public.HandleFunc("POST /api/setup", api.setUp)
	public.HandleFunc("POST /api/bring-back", api.bringBack)
	public.HandleFunc("POST /api/linked/challenge", api.challenge)
	public.HandleFunc("POST /api/linked/sign-in", api.signInLinked)
	public.HandleFunc("POST /api/login", api.logIn)
	public.Handle("/api/", api.requireLogin(private))
	public.HandleFunc("POST /api/tickets/look", api.lookAtTicket)
	public.HandleFunc("POST /api/tickets/phone", api.connectPhone)
	public.HandleFunc("POST /api/tickets/invite", api.acceptInvite)
	public.HandleFunc("POST /api/passkey-login/start", api.startPasskeyLogin)
	public.HandleFunc("POST /api/passkey-login/finish", api.finishPasskeyLogin)
	public.HandleFunc("GET /license", func(w http.ResponseWriter, _ *http.Request) { w.Write(license) })
	public.HandleFunc("GET /s/{token}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, web, "share.html")
	})
	public.HandleFunc("GET /shared/{token}", api.shared)
	public.HandleFunc("GET /shared/{token}/{id}/{size}", api.sharedFile)
	public.Handle("/", withTag(web, http.FileServerFS(web)))
	return withHeaders(compressed(public))
}

// noResumableUploads answers iOS, which asks before uploading photos in the background.
func noResumableUploads(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNotImplemented)
}

func withHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func (a API) months(w http.ResponseWriter, r *http.Request) {
	filter, ok := parseFilter(w, r)
	if !ok {
		return
	}
	months, err := me(r).Months(filter)
	respond(w, http.StatusOK, months, err)
}

func (a API) list(w http.ResponseWriter, r *http.Request) {
	filter, ok := parseFilter(w, r)
	if !ok {
		return
	}
	assets, err := me(r).List(filter)
	respond(w, http.StatusOK, assets, err)
}

func (a API) get(w http.ResponseWriter, r *http.Request) {
	asset, err := me(r).Get(r.PathValue("id"))
	isBackedUp := true
	if err == nil && a.library.isPhone && r.PathValue("id") == asset.Hash { // the app asks whether to send it
		isBackedUp, err = a.library.isInCloud(asset.Hash)
	}
	if !isBackedUp {
		err = ErrNotFound
	}
	respond(w, http.StatusOK, asset, err)
}

// upload takes the raw file as the request body.
func (a API) upload(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	modified := time.Now()
	if ms, err := strconv.ParseInt(query.Get("modified"), 10, 64); err == nil {
		modified = time.UnixMilli(ms)
	}

	limit, err := me(r).storageLimit()
	if err != nil {
		fail(w, err)
		return
	}
	if plan, err := a.library.Plan(); err == nil && plan != nil && limit == nil {
		limit = &plan.Limit
	}
	if limit != nil { // a file larger than the whole limit is cut off early
		r.Body = http.MaxBytesReader(w, r.Body, *limit)
	}

	asset, isNew, err := me(r).Upload(r.Body, query.Get("name"), modified)
	if err == nil && a.library.isPhone {
		err = a.library.keepInCloud(asset)
	}
	if err == nil {
		err = me(r).RecordUpload()
	}
	if err != nil || !isNew {
		respond(w, http.StatusOK, asset, err)
		return
	}
	if _, err := a.library.Preview(asset, "thumb"); err != nil {
		log.Printf("%s saved without a thumbnail: %v", asset.Name, err)
	}
	respond(w, http.StatusCreated, asset, nil)
}

func (a API) update(w http.ResponseWriter, r *http.Request) {
	var changes Changes
	if err := json.NewDecoder(r.Body).Decode(&changes); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	asset, err := me(r).Update(r.PathValue("id"), changes)
	respond(w, http.StatusOK, asset, err)
}

func (a API) original(w http.ResponseWriter, r *http.Request) {
	asset, err := me(r).Get(r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	if r.FormValue("download") != "" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": asset.Name}))
	}
	path, err := a.library.original(asset)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", asset.Mime)
	serveCached(w, r, path)
}

func (a API) preview(w http.ResponseWriter, r *http.Request) {
	size := r.PathValue("size")
	if previewSizes[size] == 0 {
		http.NotFound(w, r)
		return
	}
	asset, err := me(r).Get(r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	path, err := a.library.Preview(asset, size)
	if err != nil {
		fail(w, err)
		return
	}
	serveCached(w, r, path)
}

func (a API) emptyTrash(w http.ResponseWriter, r *http.Request) {
	finish(w, me(r).EmptyTrash())
}

func (a API) suggestions(w http.ResponseWriter, r *http.Request) {
	suggestions, err := me(r).Suggestions()
	respond(w, http.StatusOK, suggestions, err)
}

func (a API) pins(w http.ResponseWriter, r *http.Request) {
	pins, err := me(r).Pins()
	respond(w, http.StatusOK, pins, err)
}

func (a API) status(w http.ResponseWriter, r *http.Request) {
	status, err := me(r).Status()
	respond(w, http.StatusOK, status, err)
}

func (a API) check(w http.ResponseWriter, _ *http.Request) {
	finish(w, a.checker.Request())
}

// pathNumber is the {id} of a route. Anything else becomes 0, which matches nothing.
func pathNumber(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

func albumName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct{ Name string }
	err := json.NewDecoder(r.Body).Decode(&body)
	name := strings.TrimSpace(body.Name)
	if err != nil || name == "" {
		http.Error(w, "an album needs a name", http.StatusBadRequest)
		return "", false
	}
	return name, true
}

func parseFilter(w http.ResponseWriter, r *http.Request) (Filter, bool) {
	filter := Filter{
		View:   cmp.Or(r.FormValue("view"), "library"),
		Month:  r.FormValue("month"),
		Day:    r.FormValue("day"),
		Search: r.FormValue("search"),
	}
	album, err := strconv.ParseInt(cmp.Or(r.FormValue("album"), "0"), 10, 64)
	if err != nil || views[filter.View] == "" {
		http.Error(w, "unknown view or album", http.StatusBadRequest)
		return filter, false
	}
	filter.Album = album
	filter.Person, _ = strconv.ParseInt(r.FormValue("person"), 10, 64)

	if area := r.FormValue("box"); area != "" {
		filter.Box = &Box{}
		_, err = fmt.Sscanf(area, "%g,%g,%g,%g", &filter.Box.South, &filter.Box.West, &filter.Box.North, &filter.Box.East)
	}
	if err != nil {
		http.Error(w, "box should be south,west,north,east", http.StatusBadRequest)
		return filter, false
	}
	return filter, true
}

func serveCached(w http.ResponseWriter, r *http.Request, path string) {
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, path)
}

func respond(w http.ResponseWriter, status int, body any, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func finish(w http.ResponseWriter, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func fail(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, ErrDiskSpace):
		http.Error(w, err.Error(), http.StatusInsufficientStorage)
	case errors.Is(err, ErrNotAZip), errors.Is(err, errNoCopyFolder):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, errOtherPhone):
		http.Error(w, err.Error(), http.StatusUnauthorized)
	case errors.Is(err, errCloudOffline):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.Is(err, errCloudFull):
		http.Error(w, ErrOverLimit.Error(), http.StatusInsufficientStorage)
	case errors.Is(err, ErrPlanEnded), errors.Is(err, errCloudEnded):
		http.Error(w, err.Error(), http.StatusPaymentRequired)
	case errors.Is(err, ErrTicketUsed):
		http.Error(w, err.Error(), http.StatusGone)
	case errors.Is(err, ErrOverLimit), errors.As(err, &tooLarge):
		http.Error(w, ErrOverLimit.Error(), http.StatusInsufficientStorage)
	case errors.Is(err, errHiddenIsLocked):
		http.Error(w, err.Error(), http.StatusLocked)
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrUnsupported):
		http.Error(w, err.Error(), http.StatusUnsupportedMediaType)
	case errors.Is(err, ErrPasskeyFailed):
		log.Print(err)
		http.Error(w, ErrPasskeyFailed.Error(), http.StatusForbidden)
	case errors.Is(err, ErrPasskeyAddress):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, ErrTooManyCodes), errors.Is(err, ErrTooManyPasswords):
		http.Error(w, err.Error(), http.StatusTooManyRequests)
	case errors.Is(err, ErrBadLogin), errors.Is(err, ErrWrongPassword), errors.Is(err, ErrWrongCode), errors.Is(err, ErrWrongSetupCode), errors.Is(err, errBadIdentity):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, ErrInvalidEdit), errors.Is(err, ErrBadAccount), errors.Is(err, ErrBadName), errors.Is(err, ErrBadLimit), errors.Is(err, ErrBadAddress), errors.Is(err, ErrOwnAccount):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, ErrHasPassword), errors.Is(err, ErrNeedsPassword), errors.Is(err, ErrNameTaken), errors.Is(err, ErrUserExists), errors.Is(err, ErrSetupDone), errors.Is(err, errNotLinked), errors.Is(err, errLinkedOther), errors.Is(err, errOnlyWayIn):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		log.Print(err)
		http.Error(w, "something went wrong, please try again", http.StatusInternalServerError)
	}
}
