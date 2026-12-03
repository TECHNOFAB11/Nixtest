package util

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/akedrou/textdiff"
	"github.com/akedrou/textdiff/myers"
	apperrors "gitlab.com/TECHNOFAB/nixtest/internal/errors"
)

func ComputeDiff(expected, actual string) (string, error) {
	// FIXME: ComputeEdits deprecated
	edits := myers.ComputeEdits(expected, actual)
	diff, err := textdiff.ToUnified("expected", "actual", expected, edits, 3)
	if err != nil {
		return "", err
	}
	// remove newline hint
	diff = strings.ReplaceAll(diff, "\\ No newline at end of file\n", "")
	return diff, nil
}

// ParseFile reads and decodes a JSON file into the provided type
func ParseFile[T any](filePath string) (result T, err error) {
	file, err := os.Open(filePath)
	if err != nil {
		return result, &apperrors.FileReadError{Path: filePath, Err: fmt.Errorf("failed to open: %w", err)}
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	err = decoder.Decode(&result)
	if err != nil {
		return result, &apperrors.JSONUnmarshalError{Source: filePath, Err: fmt.Errorf("failed to decode: %w", err)}
	}
	return result, nil
}

// SanitizeTerminalSequences removes terminal control sequences from s.
// When keepStyle is true, SGR sequences (which only change text styling such
// as color, boldness, underline, ...) are kept, every other escape
// sequence and raw control character is dropped.
// Newlines and tabs are always kept tho.
func SanitizeTerminalSequences(s string, keepStyle bool) string {
	if !needsSanitizing(s, keepStyle) {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == 0x1b:
			n, sgr := scanEscape(s[i:])
			if sgr && keepStyle {
				b.WriteString(s[i : i+n])
			}
			i += n
		case c == '\n' || c == '\t':
			b.WriteByte(c)
			i++
		case c < 0x20 || c == 0x7f:
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}

	return b.String()
}

// needsSanitizing reports whether s contains anything that
// SanitizeTerminalSequences would remove.
func needsSanitizing(s string, keepStyle bool) bool {
	for i := range len(s) {
		c := s[i]
		if c == 0x1b {
			if _, sgr := scanEscape(s[i:]); !sgr || !keepStyle {
				return true
			}
		} else if c == 0x7f || (c < 0x20 && c != '\n' && c != '\t') {
			return true
		}
	}
	return false
}

// scanEscape consumes the escape sequence at the start of s and reports
// whether it is an SGR sequence.
func scanEscape(s string) (n int, sgr bool) {
	if len(s) < 2 {
		return len(s), false
	}

	switch s[1] {
	case '[':
		return scanCSI(s)
	case ']':
		return scanOSC(s), false
	case 'P', 'X', '^', '_':
		return scanControlString(s), false
	default:
		return scanSimpleEscape(s), false
	}
}

// scanCSI consumes a CSI sequence.
func scanCSI(s string) (n int, sgr bool) {
	i := 2

	paramStart := i
	for i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f {
		i++
	}
	params := s[paramStart:i]

	intermediateStart := i
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	hasIntermediate := i > intermediateStart

	if i >= len(s) {
		return len(s), false
	}
	if s[i] < 0x40 || s[i] > 0x7e {
		// Not a valid final byte, stop before it so normal text is kept.
		return i, false
	}

	final := s[i]
	i++

	if final == 'm' && !hasIntermediate && isSGRParams(params) {
		return i, true
	}
	return i, false
}

// isSGRParams reports whether params only contains bytes used by SGR
// parameters (digits, ';' and ':').
func isSGRParams(params string) bool {
	for i := range len(params) {
		c := params[i]
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return false
		}
	}
	return true
}

// scanOSC consumes an OSC sequence, which is
// terminated by BEL or ST.
func scanOSC(s string) int {
	for i := 2; i < len(s); i++ {
		if s[i] == 0x07 {
			return i + 1
		}
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
	}
	return len(s)
}

// scanControlString consumes a DCS, SOS, PM or APC sequence, all of which are
// terminated by ST.
func scanControlString(s string) int {
	for i := 2; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
	}
	return len(s)
}

// scanSimpleEscape consumes an escape sequence with optional intermediate
// bytes and a single final byte.
func scanSimpleEscape(s string) int {
	i := 1
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if i < len(s) && s[i] >= 0x30 && s[i] <= 0x7e {
		return i + 1
	}
	return i
}

// PrefixLines adds a prefix to each line of the input string
func PrefixLines(input string, prefix string) string {
	lines := strings.Split(input, "\n")
	for i := range lines {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

func IsString(value any) bool {
	_, ok := value.(string)
	return ok
}
