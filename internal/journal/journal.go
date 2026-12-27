// Package journal keeps the answers of a run in a file, so that an interrupted run can go on.
package journal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/umpty/redirproof/internal/look"
)

const (
	ownerOnly = 0o600
	// fresh is how long an answer is believed.
	fresh = 24 * time.Hour
)

var (
	errStrange = errors.New("is no file of an interrupted run, and is left as it is: give another name")
	errOther   = errors.New("belongs to a run with another version or other options: give the same ones, or remove the file")
	errBusy    = errors.New("is in use by another run: wait for that one, or give another name")
	errBroken  = errors.New("cannot be read: remove the file to begin anew")
)

type heading struct {
	Program  string `json:"redirproof"`
	Settings string `json:"settings"`
}

type entry struct {
	Moment time.Time  `json:"moment"`
	Fact   *look.Fact `json:"fact,omitempty"`
	Key    string     `json:"key,omitempty"`
	// Host wants to be left alone until the moment.
	Host string `json:"host,omitempty"`
	// Machine is the address behind that host, which has other names too.
	Machine string `json:"machine,omitempty"`
}

// Reader takes what an earlier run knew.
type Reader struct {
	// Recall takes an answer that is not too old.
	Recall func(key string, moment time.Time, fact *look.Fact)
	// Rest takes the moment until which a host and its machine want to be left alone.
	Rest func(host, machine string, until time.Time)
}

// Journal is an open file with answers.
type Journal struct {
	file   *os.File
	failed error
	name   string
	lock   sync.Mutex
}

// Open opens the file, or makes it, and gives what is in it to the reader.
// Answers of another version, or that were made with other settings, are refused.
func Open(name, version, settings string, now time.Time, to *Reader) (*Journal, error) {
	file, err := openAlone(name)
	if err != nil {
		return nil, err
	}

	journal := &Journal{file: file, name: name}

	if err := journal.read(&heading{version, settings}, now, to); err != nil {
		return nil, errors.Join(err, file.Close())
	}

	return journal, nil
}

// openAlone opens the file for this run only. A run that ends takes the file away, so the name is looked at once more
// after the lock is there.
func openAlone(name string) (*os.File, error) {
	const often = 5

	for range often {
		file, err := openLocked(name)
		if err != nil {
			return nil, err
		}

		held, err := file.Stat()
		named, gone := os.Stat(name)

		if err == nil && gone == nil && os.SameFile(held, named) {
			return file, nil
		}

		if err := file.Close(); err != nil {
			return nil, fmt.Errorf("close: %w", err)
		}
	}

	return nil, errBusy
}

func (j *Journal) read(want *heading, now time.Time, to *Reader) error {
	reader := bufio.NewReader(j.file)

	first, err := reader.ReadBytes('\n')
	fresh := errors.Is(err, io.EOF) && len(first) == 0

	if err := belongs(first, want); err != nil && !fresh {
		return err
	}

	// It holds whole addresses, with what servers put into them.
	if err := j.file.Chmod(ownerOnly); err != nil {
		return fmt.Errorf("make it readable by the owner only: %w", err)
	}

	if fresh {
		return j.write(want)
	}

	whole := int64(len(first))

	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return j.cut(whole)
		}

		if err != nil {
			return fmt.Errorf("read: %w", err)
		}

		whole += int64(len(line))

		if err := take(line, now, to); err != nil {
			return err
		}
	}
}

func belongs(first []byte, want *heading) error {
	var found heading
	if !bytes.HasSuffix(first, []byte("\n")) || json.Unmarshal(first, &found) != nil || found.Program == "" {
		return fmt.Errorf("%w", errStrange)
	}

	if found != *want {
		return fmt.Errorf("%w", errOther)
	}

	return nil
}

// take reads one answer, and passes over one that is too old.
func take(line []byte, now time.Time, to *Reader) error {
	var one entry
	if json.Unmarshal(line, &one) != nil || one.Host == "" && (one.Fact == nil || one.Key == "" || !one.Fact.Whole()) {
		return errBroken
	}

	if one.Host != "" {
		to.Rest(one.Host, one.Machine, one.Moment)

		return nil
	}

	if age := now.Sub(one.Moment); age < 0 || age > fresh {
		return nil
	}

	to.Recall(one.Key, one.Moment, one.Fact)

	return nil
}

// cut takes away the last line when the program was killed while it wrote that.
func (j *Journal) cut(whole int64) error {
	if err := j.file.Truncate(whole); err != nil {
		return fmt.Errorf("write: %w", err)
	}

	if _, err := j.file.Seek(whole, io.SeekStart); err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

func (j *Journal) write(line any) error {
	text, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}

	if _, err := j.file.Write(append(bytes.TrimSpace(text), '\n')); err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

// Keep writes an answer down.
func (j *Journal) Keep(key string, fact *look.Fact) {
	j.add(&entry{Moment: time.Now().UTC(), Fact: fact, Key: key})
}

// Rest writes down until when a host and its machine want to be left alone.
func (j *Journal) Rest(host, machine string, until time.Time) {
	j.add(&entry{Moment: until.UTC(), Host: host, Machine: machine})
}

func (j *Journal) add(line *entry) {
	j.lock.Lock()
	defer j.lock.Unlock()

	if j.failed == nil {
		j.failed = j.write(line)
	}
}

// Close ends the journal, and leaves the file for the next run.
func (j *Journal) Close() error {
	if err := errors.Join(j.failed, j.file.Close()); err != nil {
		return fmt.Errorf("%s: %w", j.name, err)
	}

	return nil
}

// Remove ends the journal of a run that saw everything.
func (j *Journal) Remove() error {
	if err := removeOpen(j.file, j.name); err != nil {
		return fmt.Errorf("remove %s: %w", j.name, err)
	}

	return nil
}
