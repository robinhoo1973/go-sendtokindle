package sendtokindle_test

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/robinhoo1973/go-sendtokindle"
)

// Registration is interactive and happens once. It needs a browser, because Amazon
// authenticates a human, not a program — so this cannot run unattended. Persist the
// result and never repeat it.
func Example_register() {
	verifier, err := sendtokindle.NewVerifier()
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("Open this URL and sign in:")
	fmt.Println(sendtokindle.SignInURL(verifier))
	fmt.Print("Paste the URL your browser ended up on: ")

	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		log.Fatal(err)
	}
	code, err := sendtokindle.AuthorizationCode(line)
	if err != nil {
		log.Fatal(err) // ErrNoAuthorizationCode means the sign-in did not complete
	}

	client, err := sendtokindle.Register(context.Background(), code, verifier,
		sendtokindle.WithDeviceName("my-mac-mini"), // default: this machine's hostname
	)
	if err != nil {
		log.Fatal(err)
	}

	// The credential is a secret: it can push documents to this account's Kindles
	// and deregister itself. Owner-readable only.
	f, err := os.OpenFile("credential.json", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := client.Marshal(f); err != nil {
		log.Fatal(err)
	}

	fmt.Printf("registered — account %q, home region %q\n",
		client.AccountName(), client.HomeRegion())
}

// Every run after registration loads the stored credential and needs no browser.
func Example_send() {
	cred, err := os.Open("credential.json")
	if err != nil {
		log.Fatal(err)
	}
	defer cred.Close()

	client, err := sendtokindle.Load(cred)
	if err != nil {
		log.Fatal(err)
	}

	book, err := os.Open("monte-cristo.epub")
	if err != nil {
		log.Fatal(err)
	}
	defer book.Close()

	// Size is required: the upload is streamed with an explicit Content-Length.
	info, err := book.Stat()
	if err != nil {
		log.Fatal(err)
	}

	sku, err := client.Send(context.Background(), sendtokindle.Document{
		Content: book,
		Size:    info.Size(),
		Title:   "Le Comte de Monte-Cristo",
		Author:  "Alexandre Dumas",
		Format:  "EPUB",
		// Targets left empty delivers to every device on the account, including
		// phone and desktop reading apps. See Example_sendToOneDevice.
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("delivered, sku", sku)
}

// Delivering to one device means looking its serial up first.
func Example_sendToOneDevice() {
	ctx := context.Background()

	cred, err := os.Open("credential.json")
	if err != nil {
		log.Fatal(err)
	}
	defer cred.Close()

	client, err := sendtokindle.Load(cred)
	if err != nil {
		log.Fatal(err)
	}

	devices, err := client.Devices(ctx)
	if err != nil {
		log.Fatal(err)
	}

	var targets []string
	for _, d := range devices {
		fmt.Printf("%-40s %s\n", d.Name, d.Serial)
		// Match on the serial, not the name: names are not unique, and
		// "Alice's Kindle" is a prefix of "Alice's Kindle for Mac".
		if d.Serial == "G0910L04918507GD" {
			targets = append(targets, d.Serial)
		}
	}
	if len(targets) == 0 {
		log.Fatal("no matching device")
	}

	body := strings.NewReader("<html><body><h1>Hello</h1></body></html>")
	if _, err := client.Send(ctx, sendtokindle.Document{
		Content: body,
		Size:    int64(body.Len()),
		Title:   "Hello",
		Format:  "HTML",
		Targets: targets,

		// Skip the Amazon cloud library: the document reaches the device and
		// nothing accumulates in Manage Your Content & Devices. Deleting it from
		// the device is then final.
		NoArchive: true,
	}); err != nil {
		log.Fatal(err)
	}
}

// Devices doubles as a smoke test for the whole protocol: it makes one signed call
// and sends nothing, so it exercises authentication, request signing and the
// endpoints without side effects.
func Example_healthCheck() {
	cred, err := os.Open(filepath.Join(os.Getenv("HOME"), ".config", "stk", "credential.json"))
	if err != nil {
		log.Fatal(err)
	}
	defer cred.Close()

	client, err := sendtokindle.Load(cred)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := client.Devices(context.Background()); err != nil {
		// "Failed to validate DeviceInfoToken"          -> re-register
		// "Couldn't decrypt the request's signature"    -> Amazon changed the scheme
		log.Fatalf("Send to Kindle is not reachable: %v", err)
	}
	fmt.Println("ok")
}
