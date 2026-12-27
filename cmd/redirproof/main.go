// Command redirproof tests after a website move whether every old address leads straight to the right new one.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"

	"github.com/umpty/redirproof/internal/app"
	"github.com/umpty/redirproof/internal/command"
	"github.com/umpty/redirproof/internal/plain"
	"github.com/umpty/redirproof/internal/report"
)

const (
	exitFindings  = 1
	exitUsage     = 2
	exitUnsettled = 3
	exitSignal    = 128
)

func main() {
	os.Exit(run())
}

func run() int {
	input, err := command.Parse(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "redirproof: %s\n%s", plain.Lines(err.Error()), command.Usage(input.Command))

		return exitUsage
	}

	if input.Command == command.Check {
		return check(input)
	}

	if _, err := os.Stdout.WriteString(answer(input)); err != nil {
		return failed(err)
	}

	return 0
}

// answer is the text of a command that asks no server.
func answer(input *command.Input) string {
	switch input.Command {
	case command.Version:
		return "redirproof " + version() + "\n"
	case command.Man:
		return command.Manual()
	case command.Completions:
		return command.Script(input.Argument)
	case command.None, command.Check, command.Help:
	}

	return command.Describe(command.Name(input.Argument))
}

func check(input *command.Input) int {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	go func() {
		cancel(stopped{<-signals})
		// A second signal ends the program at once.
		signal.Stop(signals)
	}()

	outcome, err := app.Check(ctx, input, &app.Surroundings{
		Input: os.Stdin, Output: os.Stdout, Errors: os.Stderr, Version: version(), Watched: terminal(os.Stderr),
	})

	if stop, ok := errors.AsType[stopped](context.Cause(ctx)); ok {
		return stop.code()
	}

	if err != nil {
		return failed(err)
	}

	switch outcome {
	case report.Faulty:
		return exitFindings
	case report.Unsettled:
		return exitUnsettled
	case report.Right:
	}

	return 0
}

func failed(err error) int {
	if closedPipe(err) {
		return exitUnsettled
	}

	fmt.Fprintf(os.Stderr, "redirproof: %s\n", plain.Lines(err.Error()))

	if errors.Is(err, app.ErrInput) {
		return exitUsage
	}

	return exitUnsettled
}

type stopped struct{ signal os.Signal }

// Error names the signal.
func (s stopped) Error() string { return s.signal.String() }

func (s stopped) code() int {
	if number, known := s.signal.(syscall.Signal); known {
		return exitSignal + int(number)
	}

	return exitUnsettled
}

// terminal tells whether somebody can read there. The null device is a device too, but nobody is behind it.
func terminal(file *os.File) bool {
	about, err := file.Stat()
	if err != nil || about.Mode()&os.ModeCharDevice == 0 {
		return false
	}

	null, err := os.Stat(os.DevNull)

	return err != nil || !os.SameFile(about, null)
}

// version returns the tag the program was built from.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}

	return info.Main.Version
}

// closedPipe reports whether err says that the reader of the output is gone.
// On Unix the runtime ends the program with SIGPIPE before a write returns.
func closedPipe(err error) bool {
	const brokenPipe, noData = syscall.Errno(109), syscall.Errno(232)

	return runtime.GOOS == "windows" && (errors.Is(err, brokenPipe) || errors.Is(err, noData))
}
