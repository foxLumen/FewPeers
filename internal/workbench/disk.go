package workbench

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Only the initial read comes from outside the store. Go's JSON decoder may
// silently replace broken text, overwrite repeated keys and drop unknown
// fields. Detect those cases before recovery is allowed to replace the file.
func decodeDisk(raw []byte, st *State) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(st) != nil {
		return false
	}
	// The normal form is exactly what commit writes. Whitespace, equivalent
	// escapes and property order can differ in a valid snapshot.
	encoded, err := json.Marshal(st)
	if err != nil {
		return false
	}
	return bytes.Equal(raw, encoded) || (pairedEscapes(raw) && distinctFields(raw))
}

// Precondition: syntax was checked by json.Valid, so escapes have all digits.
func pairedEscapes(raw []byte) bool {
	for {
		index := bytes.IndexByte(raw, '\\')
		if index < 0 {
			return true
		}
		raw = raw[index:]
		if raw[1] != 'u' {
			raw = raw[2:]
			continue
		}
		unit, _ := strconv.ParseUint(string(raw[2:6]), 16, 16)
		raw = raw[6:]
		if !utf16.IsSurrogate(rune(unit)) {
			continue
		}
		if len(raw) < 6 || raw[0] != '\\' || raw[1] != 'u' {
			return false
		}
		next, _ := strconv.ParseUint(string(raw[2:6]), 16, 16)
		if utf16.DecodeRune(rune(unit), rune(next)) == utf8.RuneError {
			return false
		}
		raw = raw[6:]
	}
}

// Use decoded key names so escaped spellings cannot hide a duplicate.
// The standard struct decoder also accepts case-insensitive field names.
func distinctFields(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var objects []map[string]bool
	for {
		tok, err := d.Token()
		if err != nil {
			return err == io.EOF
		}
		switch v := tok.(type) {
		case json.Delim:
			switch v {
			case '{':
				objects = append(objects, make(map[string]bool))
			case '}':
				objects = objects[:len(objects)-1]
			}
		case string:
			next := bytes.TrimLeft(raw[d.InputOffset():], " \t\r\n")
			if len(next) == 0 || next[0] != ':' {
				continue
			}
			current := objects[len(objects)-1]
			key := strings.ToUpper(v)
			if current[key] {
				return false
			}
			current[key] = true
		}
	}
}
