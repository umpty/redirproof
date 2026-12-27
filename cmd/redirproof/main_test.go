package main_test

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/umpty/redirproof/internal/fake"
)

// One program at a time: they all write their coverage to the same file, and two at once get in each other's way.
//
//nolint:gochecknoglobals // it guards a directory that all tests share
var coverage sync.Mutex

const (
	oldHost = "old.example.test"
	newHost = "new.example.test"
	checks  = "check"
	windows = "windows"
)

func moved(writer http.ResponseWriter, request *http.Request) {
	switch request.URL.Path {
	case "/a", "/b":
		fake.Redirect(writer, http.StatusMovedPermanently, "https://"+newHost+"/new"+request.URL.Path)
	case "/busy":
		writer.WriteHeader(http.StatusForbidden)
	case "/new/a", "/new/b":
		fake.Page(writer, "<title>"+request.URL.Path+"</title>", "All about "+request.URL.Path+" "+fake.Words(request.URL.Path))
	default:
		writer.WriteHeader(http.StatusNotFound)
	}
}

func write(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "map.csv")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// options bring the program to the site.
func options(site *fake.Site) []string {
	return slices.Concat(
		[]string{"--rate", "1000", "--old", "http://" + oldHost, "--new", "https://" + newHost, "--ca", site.CA},
		site.Connect(oldHost), site.Connect(newHost),
	)
}

func TestAnswersArguments(t *testing.T) {
	t.Parallel()

	const usage = "usage: redirproof "

	binary := build(t)
	site := fake.Start(t, moved, oldHost, newHost)
	check := func(content string, more ...string) []string {
		return append(append([]string{checks, write(t, content)}, options(site)...), more...)
	}

	for _, test := range []struct {
		name      string
		arguments []string
		code      int
		stdout    string
		stderr    string
	}{
		{name: "all right", arguments: check("/a,/new/a\n/b,/new/b\n"), stdout: "all 2 addresses lead straight to their new one\n"},
		{name: "wrong", arguments: check("/a,/new/a\n/b,/new/c\n"), code: 1, stdout: "1 of 2 addresses is not right\n"},
		{name: "not seen", arguments: check("/a,/new/a\n/busy,/new/b\n"), code: 3, stdout: "1 of 2 addresses could not be judged\n"},
		{name: "a map that cannot be used", arguments: check("/a,\n"), code: 2, stderr: "neither two addresses"},
		{name: "help", arguments: []string{"--help"}, stdout: usage},
		{name: "short help", arguments: []string{"-h"}, stdout: usage},
		{name: "help of a command", arguments: []string{"help", checks}, stdout: "--connect <host=place>"},
		{name: "version", arguments: []string{"--version"}, stdout: "redirproof "},
		{name: "manual", arguments: []string{"man"}, stdout: ".TH REDIRPROOF 1"},
		{name: "completions", arguments: []string{"completions", "bash"}, stdout: "complete -o default -F _redirproof redirproof"},
		{name: "nothing", code: 2, stderr: usage},
		{name: "unknown option", arguments: []string{checks, "--unknown"}, code: 2, stderr: usage},
		{name: "unknown command", arguments: []string{"unknown"}, code: 2, stderr: usage},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr strings.Builder

			command := exec.CommandContext(t.Context(), binary, test.arguments...)
			command.Stdout = &stdout
			command.Stderr = &stderr

			if got := exitCode(t, run(command)); got != test.code {
				t.Errorf("exit code = %d, want %d", got, test.code)
			}

			expect(t, "stdout", stdout.String(), test.stdout)
			expect(t, "stderr", stderr.String(), test.stderr)
		})
	}
}

func TestFailsWhenOutputCannotBeWritten(t *testing.T) {
	t.Parallel()

	readOnly, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}

	t.Cleanup(func() { closeFile(t, readOnly) })

	site := fake.Start(t, moved, oldHost, newHost)
	binary := build(t)

	for _, arguments := range [][]string{{"--version"}, append([]string{checks, write(t, "/a,/new/a\n")}, options(site)...)} {
		var stderr strings.Builder

		command := exec.CommandContext(t.Context(), binary, arguments...)
		command.Stdout = readOnly
		command.Stderr = &stderr

		if got := exitCode(t, run(command)); got != 3 {
			t.Errorf("exit code = %d, want 3", got)
		}

		expect(t, "stderr", stderr.String(), "redirproof: ")
	}
}

func TestStopsQuietlyWhenOutputIsClosed(t *testing.T) {
	t.Parallel()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}

	t.Cleanup(func() { closeFile(t, writer) })
	closeFile(t, reader)

	var stderr strings.Builder

	command := exec.CommandContext(t.Context(), build(t), "--version")
	command.Stdout = writer
	command.Stderr = &stderr

	err = run(command)
	if runtime.GOOS == windows {
		if got := exitCode(t, err); got != 3 {
			t.Errorf("exit code = %d, want 3", got)
		}
	} else if !killedBy(err, syscall.SIGPIPE) {
		t.Errorf("run: %v, want %v", err, syscall.SIGPIPE)
	}

	expect(t, "stderr", stderr.String(), "")
}

func TestReportsWhatItHasWhenInterrupted(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == windows {
		t.Skip("Windows has no signal that a test can send")
	}

	arrived := make(chan struct{})
	site := fake.Start(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/slow" {
			close(arrived)
			<-request.Context().Done()

			return
		}

		moved(writer, request)
	}, oldHost, newHost)

	var stdout, stderr strings.Builder

	arguments := append([]string{checks, write(t, "/a,/new/a\n/slow,/new/b\n/b,/new/b\n"), "--parallel", "1"}, options(site)...)
	command := exec.CommandContext(t.Context(), build(t), arguments...)
	command.Stdout = &stdout
	command.Stderr = &stderr

	coverage.Lock()
	defer coverage.Unlock()

	if err := command.Start(); err != nil {
		t.Fatal(err)
	}

	<-arrived

	if err := command.Process.Signal(os.Interrupt); err != nil {
		t.Errorf("interrupt: %v", err)
	}

	if got := exitCode(t, command.Wait()); got != 130 {
		t.Errorf("exit code = %d, want 130", got)
	}

	expect(t, "stdout", stdout.String(), "not reached       2\n")
	expect(t, "stderr", stderr.String(), "")
}

func run(command *exec.Cmd) error {
	coverage.Lock()
	defer coverage.Unlock()

	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w", command.Path, err)
	}

	return nil
}

func expect(t *testing.T, stream, got, want string) {
	t.Helper()

	if want == "" && got != "" || !strings.Contains(got, want) {
		t.Errorf("%s = %q, want %q", stream, got, want)
	}
}

func exitCode(t *testing.T, err error) int {
	t.Helper()

	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode()
	}

	if err != nil {
		t.Fatalf("run: %v", err)
	}

	return 0
}

func killedBy(err error, signal syscall.Signal) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}

	status, ok := exit.Sys().(syscall.WaitStatus)

	return ok && status.Signaled() && status.Signal() == signal
}

func closeFile(t *testing.T, file *os.File) {
	t.Helper()

	if err := file.Close(); err != nil {
		t.Errorf("close %s: %v", file.Name(), err)
	}
}

func build(t *testing.T) string {
	t.Helper()

	binary := filepath.Join(t.TempDir(), "redirproof")
	if runtime.GOOS == windows {
		binary += ".exe"
	}

	arguments := []string{"build", "-o", binary}
	if os.Getenv("GOCOVERDIR") != "" {
		arguments = append(arguments, "-cover", "-covermode=atomic")
	}

	if output, err := exec.CommandContext(t.Context(), "go", arguments...).CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}

	return binary
}
