package app

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/umpty/redirproof/internal/ask"
	"github.com/umpty/redirproof/internal/command"
	"github.com/umpty/redirproof/internal/journal"
	"github.com/umpty/redirproof/internal/look"
	"github.com/umpty/redirproof/internal/plain"
)

// remember opens the file of --resume. Without that option there is no journal.
func remember(input *command.Input, settings *ask.Settings, client *ask.Client, version string, follower *look.Follower) (*journal.Journal, error) {
	if input.Resume == "" {
		return nil, nil //nolint:nilnil // no journal was asked for
	}

	book, err := journal.Open(input.Resume, version, fingerprint(settings), time.Now(), &journal.Reader{Recall: follower.Recall, Rest: client.Rest})
	if err != nil {
		return nil, unusable(input.Resume, err)
	}

	follower.Keep(book.Keep)
	client.Tell(book.Rest)

	return book, nil
}

// fingerprint is the same for settings that give the same answers. Of a login only the site is in it, and never the password.
func fingerprint(settings *ask.Settings) string {
	parts := make([]string, 0, 1+len(settings.Connect)+len(settings.Logins))
	parts = append(parts, settings.Agent)

	for index := range settings.Connect {
		parts = append(parts, settings.Connect[index].Text())
	}

	sites := make([]string, 0, len(settings.Logins))
	for site := range settings.Logins {
		sites = append(sites, site)
	}

	slices.Sort(sites)

	sum := sha256.Sum256([]byte(strings.Join(append(parts, sites...), "\n")))

	return hex.EncodeToString(sum[:])
}

// finish closes the journal. It stays when something was not seen, so that the next run asks only for that.
func finish(book *journal.Journal, follower *look.Follower, name string, results []look.Result) []string {
	complete := !slices.ContainsFunc(results, func(result look.Result) bool {
		return result.Way == nil || slices.ContainsFunc(result.Findings, func(one look.Finding) bool { return one.Kind == look.Unanswered || one.Kind == look.Blocked })
	})

	said := []string{}

	if count, oldest := follower.Earlier(); count > 0 {
		said = append(said, plain.Count(count, "answer is", "answers are")+" of an earlier run, the oldest of "+oldest.UTC().Format(time.DateTime)+" UTC")
	}

	if complete {
		if err := book.Remove(); err != nil {
			said = append(said, err.Error())
		}

		return said
	}

	if err := book.Close(); err != nil {
		return append(said, "the answers could not be kept: "+err.Error())
	}

	return append(said, "kept what was seen in "+name+", the same command goes on from there")
}
