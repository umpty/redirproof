package app_test

import (
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/umpty/redirproof/internal/app"
	"github.com/umpty/redirproof/internal/command"
	"github.com/umpty/redirproof/internal/fake"
	"github.com/umpty/redirproof/internal/report"
)

// BenchmarkCheck measures the program and the server together, without the pace that a user has.
func BenchmarkCheck(b *testing.B) {
	const (
		many     = 20_000
		thousand = 1000
	)

	site := fake.Start(b, moved, oldHost, newHost)

	var table strings.Builder
	for index := range many {
		fmt.Fprintf(&table, "/shop/%d,/new/shop/%d\n", index, index)
	}

	arguments := append([]string{checks, "-", "--old", "http://" + oldHost, "--new", "https://" + newHost, trust, site.CA, parallel, "8"},
		site.Connect(oldHost)...)

	input, err := command.Parse(append(arguments, site.Connect(newHost)...))
	if err != nil {
		b.Fatal(err)
	}

	input.Rate = 1e9

	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)

	for b.Loop() {
		var output strings.Builder

		outcome, err := app.Check(b.Context(), input, &app.Surroundings{Input: strings.NewReader(table.String()), Output: &output, Errors: io.Discard})
		if err != nil || outcome != report.Right {
			b.Fatalf("outcome = %d, %v\n%s", outcome, err, output.String())
		}
	}

	runtime.ReadMemStats(&after)
	b.ReportMetric(float64(b.Elapsed().Milliseconds())/float64(b.N)/many, "ms/address")
	b.ReportMetric(float64(after.HeapSys-before.HeapSys)/thousand/thousand, "MB-heap")
}
