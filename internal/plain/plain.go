// Package plain writes text from outside, numbers and times for a terminal.
package plain

import (
	"strconv"
	"strings"
	"time"
	"unicode"
)

// blank is the Braille pattern without dots, which counts as a symbol and shows nothing.
const blank = '\u2800'

// Text makes text from outside safe to print: what cannot be seen is written out, so that it cannot deceive.
func Text(from string) string {
	if !strings.ContainsFunc(from, hidden) {
		return from
	}

	var text strings.Builder

	for _, letter := range from {
		if !hidden(letter) {
			text.WriteRune(letter)

			continue
		}

		quoted := strconv.QuoteToASCII(string(letter))
		text.WriteString(quoted[1 : len(quoted)-1])
	}

	return text.String()
}

func hidden(letter rune) bool {
	return letter != ' ' && (letter == unicode.ReplacementChar || letter == blank || !unicode.IsGraphic(letter) ||
		unicode.IsSpace(letter) || unicode.In(letter, unicode.Mn, unicode.Me, unicode.Other_Default_Ignorable_Code_Point))
}

// Lines makes a message of more lines safe to print and keeps its lines.
func Lines(message string) string {
	lines := strings.Split(message, "\n")
	for index, line := range lines {
		lines[index] = Text(line)
	}

	return strings.Join(lines, "\n")
}

// Number writes a number with a comma between the thousands.
func Number(number int) string {
	const group = 3

	digits := strconv.Itoa(number)
	for place := len(digits) - group; place > 0 && digits[place-1] != '-'; place -= group {
		digits = digits[:place] + "," + digits[place:]
	}

	return digits
}

// Count writes a number with its noun.
func Count(number int, one, more string) string {
	if number == 1 {
		return "1 " + one
	}

	return Number(number) + " " + more
}

// Choose takes the word for one or for more.
func Choose(number int, one, more string) string {
	if number == 1 {
		return one
	}

	return more
}

// Duration writes how long something takes, in the two units that matter.
func Duration(length time.Duration) string {
	const perMinute, perHour = 60, 60

	seconds := int(length.Round(time.Second).Seconds())
	minutes := seconds / perMinute
	hours := minutes / perHour

	switch {
	case hours > 0:
		return Number(hours) + " h " + strconv.Itoa(minutes%perHour) + " min"
	case minutes > 0:
		return strconv.Itoa(minutes) + " min " + strconv.Itoa(seconds%perMinute) + " s"
	default:
		return strconv.Itoa(seconds) + " s"
	}
}

// Quote writes a word so that a shell reads it as that word, also when it is not safe to print.
func Quote(word string) string {
	if word != "" && strings.Trim(word, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._:/@-") == "" {
		return word
	}

	if Text(word) == word {
		return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}

	quoted := strconv.QuoteToASCII(word)
	quoted = strings.ReplaceAll(quoted[1:len(quoted)-1], `\"`, `"`)

	return "$'" + strings.ReplaceAll(quoted, "'", `\'`) + "'"
}
