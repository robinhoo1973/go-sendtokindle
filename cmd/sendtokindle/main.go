// Command sendtokindle is a reference CLI for the package: register once, then list devices
// and send files to a Kindle.
//
// It exists as much to show how to drive the library as to be useful — in particular how
// registration is split into two non-interactive halves, and where the Device Credential
// is stored. The library itself does no file I/O; that policy lives here.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/robinhoo1973/go-sendtokindle"
)

var (
	credPath   = flag.String("cred", defaultCredPath(), "where the device credential is stored")
	deviceName = flag.String("device-name", "", "device model to register as (default: hostname)")
	serial     = flag.String("serial", "", "device serial to register with (default: random)")
	target     = flag.String("target", "", "only send to devices whose name or serial contains this")
	title      = flag.String("title", "", "document title (default: the file name)")
	author     = flag.String("author", "", "document author")
	format     = flag.String("format", "EPUB", "input format: EPUB, PDF, DOCX, MOBI, TXT…")
	endpoint   = flag.String("endpoint", "legacy", "delivery protocol: legacy (default) or kindle-docs (experimental)")
)

const usage = `sendtokindle — Amazon Send to Kindle client (unofficial)

Usage:
  sendtokindle auth                    print the sign-in URL, then follow its instructions
  sendtokindle auth <redirect-url>     finish registration with the URL the browser landed on
  sendtokindle devices                 list the Kindles and reading apps on the account
  sendtokindle send <file>             send a file
  sendtokindle deregister              remove this device from the account

Flags:`

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, usage)
		flag.PrintDefaults()
	}
	flag.Parse()

	if err := run(context.Background(), flag.Arg(0), flag.Args()); err != nil {
		fmt.Fprintf(os.Stderr, "sendtokindle: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cmd string, args []string) error {
	switch cmd {
	case "auth":
		if len(args) > 1 {
			return finishAuth(ctx, args[1])
		}
		return startAuth()

	case "devices":
		c, err := load()
		if err != nil {
			return err
		}
		devices, err := c.Devices(ctx)
		if err != nil {
			return err
		}
		for _, d := range devices {
			fmt.Printf("%-44s %s\n", d.Name, d.Serial)
		}
		return nil

	case "send":
		if len(args) < 2 {
			return errors.New("usage: sendtokindle send <file>")
		}
		return send(ctx, args[1])

	case "deregister":
		c, err := load()
		if err != nil {
			return err
		}
		if err := c.Deregister(ctx); err != nil {
			return err
		}
		if err := os.Remove(*credPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		fmt.Println("deregistered; credential removed")
		return nil

	default:
		flag.Usage()
		return fmt.Errorf("unknown command %q", cmd)
	}
}

// startAuth prints the sign-in URL and stashes the PKCE verifier, so the second half can
// run as a separate command rather than blocking on stdin.
func startAuth() error {
	verifier, err := sendtokindle.NewVerifier()
	if err != nil {
		return err
	}
	if err := writeFile(verifierPath(), []byte(verifier)); err != nil {
		return err
	}
	fmt.Printf("1. Open this URL and sign in:\n\n%s\n\n", sendtokindle.SignInURL(verifier))
	fmt.Printf("2. When the browser stops redirecting, run:\n\n   sendtokindle auth '<full URL from the address bar>'\n\n")
	return nil
}

func finishAuth(ctx context.Context, redirect string) error {
	verifier, err := os.ReadFile(verifierPath())
	if err != nil {
		return fmt.Errorf("no stashed verifier — run `sendtokindle auth` first: %w", err)
	}
	code, err := sendtokindle.AuthorizationCode(redirect)
	if err != nil {
		return err
	}

	ep, err := endpointValue()
	if err != nil {
		return err
	}
	opts := []sendtokindle.Option{sendtokindle.WithEndpoint(ep)}
	if *deviceName != "" {
		opts = append(opts, sendtokindle.WithDeviceName(*deviceName))
	}
	if *serial != "" {
		opts = append(opts, sendtokindle.WithSerial(*serial))
	}

	c, err := sendtokindle.Register(ctx, code, strings.TrimSpace(string(verifier)), opts...)
	if err != nil {
		return err
	}

	var buf strings.Builder
	if err := c.Marshal(&buf); err != nil {
		return err
	}
	if err := writeFile(*credPath, []byte(buf.String())); err != nil {
		return err
	}
	os.Remove(verifierPath())

	fmt.Printf("registered — account %q, home region %q, serial %s\ncredential: %s\n",
		c.AccountName(), c.HomeRegion(), c.Serial(), *credPath)
	return nil
}

func send(ctx context.Context, path string) error {
	c, err := load()
	if err != nil {
		return err
	}

	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}

	var targets []string
	if *target != "" {
		devices, err := c.Devices(ctx)
		if err != nil {
			return err
		}
		for _, d := range devices {
			if strings.Contains(d.Serial, *target) || strings.Contains(d.Name, *target) {
				targets = append(targets, d.Serial)
			}
		}
		if len(targets) == 0 {
			return fmt.Errorf("no device matches --target %q", *target)
		}
	}

	name := *title
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}

	sku, err := c.Send(ctx, sendtokindle.Document{
		Content: f, Size: fi.Size(),
		Title: name, Author: *author, Format: *format, Targets: targets,
	})
	if err != nil {
		return err
	}
	fmt.Printf("sent %q — sku %s\n", name, sku)
	return nil
}

func endpointValue() (sendtokindle.Endpoint, error) {
	switch strings.ToLower(strings.TrimSpace(*endpoint)) {
	case "", "legacy":
		return sendtokindle.EndpointLegacy, nil
	case "kindle-docs", "docs":
		return sendtokindle.EndpointKindleDocs, nil
	default:
		return "", fmt.Errorf("unknown --endpoint %q (want legacy or kindle-docs)", *endpoint)
	}
}

func load() (*sendtokindle.Client, error) {
	f, err := os.Open(*credPath)
	if err != nil {
		return nil, fmt.Errorf("no credential at %s — run `sendtokindle auth` first", *credPath)
	}
	defer f.Close()
	ep, err := endpointValue()
	if err != nil {
		return nil, err
	}
	return sendtokindle.LoadWithOptions(f, sendtokindle.WithEndpoint(ep))
}

// writeFile writes owner-readable only: both the credential and the verifier are secrets.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func defaultCredPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "sendtokindle-credential.json"
	}
	return filepath.Join(dir, "sendtokindle", "credential.json")
}

func verifierPath() string { return *credPath + ".verifier" }
