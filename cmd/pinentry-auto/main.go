// pinentry-auto is the pinentry program for gpg-agent and rage on every
// machine. It asks in a desktop dialog by default, in the Emacs minibuffer
// when running inside Emacs in a tty/ssh session (via Emacs's pinentry-start
// socket), and in pinentry-curses otherwise.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "pinentry-auto: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	gui, curses := selectBinaries(runtime.GOOS, dirExists)

	if !strings.Contains(os.Getenv("PINENTRY_USER_DATA"), "tty") && isExecutable(gui) {
		return execBinary(gui, args)
	}

	if os.Getenv("INSIDE_EMACS") != "" {
		sockPath := emacsPinentrySocket(os.Getenv("TMPDIR"), os.Getuid())
		conn, err := net.Dial("unix", sockPath)
		if err == nil {
			defer conn.Close()
			return bridgeEmacsPinentry(conn, os.Stdin, os.Stdout)
		}
	}

	return execBinary(curses, args)
}

func selectBinaries(goos string, hasDir func(string) bool) (gui, curses string) {
	var bin string
	switch goos {
	case "darwin":
		bin = "/opt/homebrew/bin"
		if !hasDir(bin) {
			bin = "/usr/local/bin"
		}
		gui = filepath.Join(bin, "pinentry-mac")
	default:
		bin = "/usr/bin"
		gui = filepath.Join(bin, "pinentry-gnome3")
	}
	curses = filepath.Join(bin, "pinentry-curses")
	return gui, curses
}

func emacsPinentrySocket(tmpDir string, uid int) string {
	if tmpDir == "" {
		tmpDir = "/tmp"
	}
	return filepath.Join(tmpDir, fmt.Sprintf("emacs%d", uid), "pinentry")
}

func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}

func execBinary(path string, args []string) error {
	argv := make([]string, 0, len(args)+1)
	argv = append(argv, path)
	argv = append(argv, args...)
	return syscall.Exec(path, argv, os.Environ())
}

// bridgeEmacsPinentry relays Assuan pinentry commands between stdin/stdout and
// Emacs's pinentry.el Unix socket. pinentry.el only implements SET*/NOP/GETPIN/
// CONFIRM, so metadata commands that rage sends (OPTION, SETTIMEOUT, etc.) and
// BYE are answered locally.
func bridgeEmacsPinentry(conn io.ReadWriter, in io.Reader, out io.Writer) error {
	connReader := bufio.NewReader(conn)
	inReader := bufio.NewReader(in)

	relayReply := func() (bool, error) {
		for {
			line, err := connReader.ReadBytes('\n')
			if len(line) > 0 {
				if _, werr := out.Write(line); werr != nil {
					return false, werr
				}
				if bytes.HasPrefix(line, []byte("OK")) || bytes.HasPrefix(line, []byte("ERR")) {
					return true, nil
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					return false, nil
				}
				return false, err
			}
		}
	}

	ok, err := relayReply()
	if err != nil || !ok {
		return err
	}

	for {
		line, err := inReader.ReadBytes('\n')
		if len(line) > 0 {
			cmd := firstWord(line)
			switch cmd {
			case "OPTION", "SETTIMEOUT", "SETKEYINFO", "SETQUALITYBAR", "RESET":
				if _, werr := io.WriteString(out, "OK\n"); werr != nil {
					return werr
				}
			case "BYE":
				_, werr := io.WriteString(out, "OK closing connection\n")
				return werr
			default:
				if _, werr := conn.Write(line); werr != nil {
					return werr
				}
				ok, rerr := relayReply()
				if rerr != nil || !ok {
					return rerr
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func firstWord(line []byte) string {
	fields := bytes.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	return string(fields[0])
}
