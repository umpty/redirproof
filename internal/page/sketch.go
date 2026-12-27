package page

import (
	"encoding/binary"
	"encoding/hex"
	"hash/fnv"
	"math"
)

// marks is how many marks a sketch has. With this many a guess is off by about four in a hundred.
const marks = 128

// Sketch is a small picture of the words of a page, two by two. Two pages with much of their text in common have many marks in
// common, also when some words are new each time. Pages about other things have few, although they use the same small words.
type Sketch [marks]uint16 //nolint:recvcheck // only what writes it as text takes a value

// MarshalText writes the marks in hexadecimal digits.
func (s Sketch) MarshalText() ([]byte, error) { //nolint:gocritic // with a pointer it is not written
	var bytes []byte
	for _, mark := range s {
		bytes = binary.BigEndian.AppendUint16(bytes, mark)
	}

	return hex.AppendEncode(nil, bytes), nil
}

// UnmarshalText reads what MarshalText wrote.
func (s *Sketch) UnmarshalText(text []byte) error {
	const size = 2

	bytes, err := hex.DecodeString(string(text))
	if err != nil || len(bytes) != marks*size {
		return errSum
	}

	for index := range s {
		s[index] = binary.BigEndian.Uint16(bytes[index*size:])
	}

	return nil
}

// draw makes the sketch of some words. Each mark is the smallest number that any two words after each other give.
func draw(words []string) Sketch {
	var least [marks]uint64
	for index := range least {
		least[index] = math.MaxUint64
	}

	for index, word := range words {
		sum := fnv.New64a()
		_, _ = sum.Write([]byte(words[max(index-1, 0)] + " " + word))

		number := sum.Sum64()
		for index := range least {
			number = mix(number)
			least[index] = min(least[index], number)
		}
	}

	var sketch Sketch
	for index := range sketch {
		sketch[index] = uint16(least[index] & math.MaxUint16) // these bits are enough to tell two numbers apart
	}

	return sketch
}

// mix makes the next number of a row that looks like chance, as splitmix64 does.
func mix(number uint64) uint64 {
	const step, first, second = 0x9e3779b97f4a7c15, 0xbf58476d1ce4e5b9, 0x94d049bb133111eb

	number += step
	number = (number ^ number>>30) * first
	number = (number ^ number>>27) * second

	return number ^ number>>31
}

// Shares guesses which part of all their words two pages have in common, from 0 to 1.
func (s *Sketch) Shares(other *Sketch) float64 {
	same := 0

	for index := range s {
		if s[index] == other[index] {
			same++
		}
	}

	return float64(same) / marks
}
