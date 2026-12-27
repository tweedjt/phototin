package main

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

// version is filled in when a release is built.
var version = "dev"

func main() {
	photos, data := cmp.Or(os.Getenv("PHOTOTIN_PHOTOS"), "/photos"), cmp.Or(os.Getenv("PHOTOTIN_DATA"), "/data")
	address := ":" + cmp.Or(os.Getenv("PORT"), "8080")
	if len(os.Args) == 2 && os.Args[1] == "restore" { // before the library is opened, because it replaces the database
		if err := restoreCommand(photos, data, os.Stdin); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := useReturnedDatabase(data); err != nil {
		log.Fatal(err)
	}
	library, err := OpenLibrary(photos, data)
	if err != nil && len(os.Args) == 1 {
		explainTrouble(address, photos, data, err)
	}
	if err != nil {
		log.Fatal(err)
	}

	if len(os.Args) > 1 {
		if err := runCommand(library, os.Args[1:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := setUpFromEnvironment(library); err != nil {
		log.Fatal(err)
	}

	if err := library.announceSetupCode(); err != nil {
		log.Fatal(err)
	}

	library.copyFolder = cmp.Or(os.Getenv("PHOTOTIN_COPY"), "/copy")
	checker := NewChecker(library)
	go NewImporter(library).Run()
	go checker.Run()
	go library.BackUpDaily()
	go library.ClearOldTrash()
	go library.CopyEverything()
	go library.CopyToCloud()
	go library.FinishReturning()
	go library.FingerprintNewPhotos()
	go library.LookAtNewPhotos()
	go library.FindFacesInNewPhotos()
	go func() {
		if err := library.FillMetadata(); err != nil {
			log.Printf("reading older files: %v", err)
		}
	}()

	server := &http.Server{
		Addr:              address,
		Handler:           NewHandler(library, checker),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("phototin %s listening on %s", version, server.Addr)
	log.Fatal(server.ListenAndServe())
}

// setUpFromEnvironment creates the first account when PHOTOTIN_PASSWORD is set.
// Otherwise the first visitor does it in the browser.
func setUpFromEnvironment(library *Library) error {
	password := os.Getenv("PHOTOTIN_PASSWORD")
	needsSetup, err := library.NeedsSetup()
	if err != nil || !needsSetup || password == "" {
		return err
	}
	_, err = library.SetUp(cmp.Or(os.Getenv("PHOTOTIN_USER"), "admin"), password)
	return err
}

// runCommand is for an admin who is locked out, or a hosting service, through "docker exec".
func runCommand(library *Library, args []string) error {
	name, args := args[0], args[1:]
	switch {
	case name == "reset-sign-in" && len(args) == 1:
		return resetCommand(library, args[0])
	case name == "plan" && (len(args) == 1 || len(args) == 2):
		return planCommand(library, args)
	case name == "setup-code" && len(args) == 0:
		return setupCodeCommand(library)
	case name == "cloud" && len(args) == 1:
		return library.ConnectCloud(args[0])
	}
	return errors.New("usage: phototin setup-code | reset-sign-in <name> | plan <GB> [kept until] | cloud <connection> | restore < phototin-recovery.txt")
}

func resetCommand(library *Library, name string) error {
	user, err := library.userByName(name)
	if err != nil {
		return err
	}
	password := rand.Text()
	if err := library.ResetSignIn(user.ID, password); err != nil {
		return err
	}
	fmt.Printf("New password for %s: %s\nCodes, passkeys and linked accounts were removed.\n", user.Name, password)
	return nil
}
