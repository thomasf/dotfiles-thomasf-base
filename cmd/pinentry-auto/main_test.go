package main

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestSelectBinaries(t *testing.T) {
	gui, curses := selectBinaries("linux", func(string) bool { return false })
	if gui != "/usr/bin/pinentry-gnome3" || curses != "/usr/bin/pinentry-curses" {
		t.Fatalf("linux = (%q, %q)", gui, curses)
	}

	gui, curses = selectBinaries("darwin", func(p string) bool { return p == "/opt/homebrew/bin" })
	if gui != "/opt/homebrew/bin/pinentry-mac" || curses != "/opt/homebrew/bin/pinentry-curses" {
		t.Fatalf("darwin homebrew = (%q, %q)", gui, curses)
	}

	gui, curses = selectBinaries("darwin", func(string) bool { return false })
	if gui != "/usr/local/bin/pinentry-mac" || curses != "/usr/local/bin/pinentry-curses" {
		t.Fatalf("darwin fallback = (%q, %q)", gui, curses)
	}
}

func TestEmacsPinentrySocket(t *testing.T) {
	if got := emacsPinentrySocket("", 1000); got != "/tmp/emacs1000/pinentry" {
		t.Fatalf("default tmpDir: got %q", got)
	}
	if got := emacsPinentrySocket("/var/tmp/custom", 501); got != "/var/tmp/custom/emacs501/pinentry" {
		t.Fatalf("custom tmpDir: got %q", got)
	}
}

func TestBridgeEmacsPinentry(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "pinentry")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	// Mock Emacs pinentry.el server: only accepts SET*/NOP/GETPIN.
	serverDone := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()

		_, _ = io.WriteString(conn, "OK Your orders please\n")
		r := bufio.NewReader(conn)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				serverDone <- nil
				return
			}
			switch {
			case strings.HasPrefix(line, "SETDESC "), strings.HasPrefix(line, "SETPROMPT "), line == "NOP\n":
				_, _ = io.WriteString(conn, "OK\n")
			case line == "GETPIN\n":
				_, _ = io.WriteString(conn, "D s3cr3t\nOK\n")
			default:
				_, _ = io.WriteString(conn, "ERR 83886149 not implemented\n")
			}
		}
	}()

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	input := strings.Join([]string{
		"OPTION ttyname=/dev/tty",
		"OPTION ttytype=xterm-256color",
		"SETDESC Type passphrase",
		"SETPROMPT Passphrase",
		"SETTIMEOUT 30",
		"GETPIN",
		"BYE",
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := bridgeEmacsPinentry(conn, strings.NewReader(input), &out); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	conn.Close()
	if err := <-serverDone; err != nil {
		t.Fatalf("server: %v", err)
	}

	want := strings.Join([]string{
		"OK Your orders please",
		"OK",
		"OK",
		"OK",
		"OK",
		"OK",
		"D s3cr3t",
		"OK",
		"OK closing connection",
	}, "\n") + "\n"

	if out.String() != want {
		t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", out.String(), want)
	}
}
