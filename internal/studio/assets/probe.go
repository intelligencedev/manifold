// Package assets stores the audio, MIDI and preset files a song refers to.
//
// Files are content-addressed by SHA-256: the same bytes imported twice occupy
// one file and one row, which matters for a DAW because the same drum sample
// tends to arrive from several directions. The document holds only asset ids,
// so a song is portable as long as its assets travel with it.
package assets

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Kind classifies a stored file. It mirrors model.AssetKind, kept separate so
// this package does not depend on the document.
type Kind string

const (
	KindAudio     Kind = "audio"
	KindMIDI      Kind = "midi"
	KindPreset    Kind = "preset"
	KindIR        Kind = "ir"
	KindSoundfont Kind = "soundfont"
	KindSFZ       Kind = "sfz"
)

// Probe describes what a file turned out to be.
type Probe struct {
	Kind Kind
	MIME string
	// Extension includes the leading dot and is used for the stored filename,
	// so a file recovered from disk is still recognisable.
	Extension string

	// Audio details, zero when unknown or not audio.
	DurationMS int
	SampleRate int
	Channels   int
	BitDepth   int
}

// ErrUnsupportedType reports a file whose contents are not a format Studio
// stores.
var ErrUnsupportedType = errors.New("assets: unsupported file type")

// Sniff identifies a file from its leading bytes.
//
// The declared name and content type from the client are deliberately ignored:
// they are attacker-controlled and routinely wrong even when they are not. What
// the bytes say is what the file is.
func Sniff(head []byte) (Probe, error) {
	switch {
	case hasPrefix(head, "RIFF") && hasAt(head, 8, "WAVE"):
		probe := Probe{Kind: KindAudio, MIME: "audio/wav", Extension: ".wav"}
		fillWAV(&probe, head)
		return probe, nil

	case hasPrefix(head, "FORM") && (hasAt(head, 8, "AIFF") || hasAt(head, 8, "AIFC")):
		return Probe{Kind: KindAudio, MIME: "audio/aiff", Extension: ".aiff"}, nil

	case hasPrefix(head, "fLaC"):
		return Probe{Kind: KindAudio, MIME: "audio/flac", Extension: ".flac"}, nil

	case hasPrefix(head, "OggS"):
		return Probe{Kind: KindAudio, MIME: "audio/ogg", Extension: ".ogg"}, nil

	case hasPrefix(head, "ID3"), isMPEGFrame(head):
		return Probe{Kind: KindAudio, MIME: "audio/mpeg", Extension: ".mp3"}, nil

	case len(head) > 11 && hasAt(head, 4, "ftyp"):
		return Probe{Kind: KindAudio, MIME: "audio/mp4", Extension: ".m4a"}, nil

	case hasPrefix(head, "MThd"):
		return Probe{Kind: KindMIDI, MIME: "audio/midi", Extension: ".mid"}, nil

	case hasPrefix(head, "RIFF") && hasAt(head, 8, "sfbk"):
		return Probe{Kind: KindSoundfont, MIME: "audio/x-soundfont", Extension: ".sf2"}, nil

	case looksLikeSFZ(head):
		return Probe{Kind: KindSFZ, MIME: "text/plain", Extension: ".sfz"}, nil
	}
	return Probe{}, ErrUnsupportedType
}

func hasPrefix(b []byte, s string) bool {
	return len(b) >= len(s) && string(b[:len(s)]) == s
}

func hasAt(b []byte, offset int, s string) bool {
	return len(b) >= offset+len(s) && string(b[offset:offset+len(s)]) == s
}

// isMPEGFrame matches a bare MPEG audio frame header, for MP3 files with no
// ID3 tag. The second byte's top three bits are the sync word's remainder.
func isMPEGFrame(b []byte) bool {
	return len(b) > 1 && b[0] == 0xFF && b[1]&0xE0 == 0xE0
}

// looksLikeSFZ recognises the text format by its opcodes rather than by its
// extension. SFZ has no magic number, so this is a heuristic and is applied
// last, after every binary format has had its chance.
func looksLikeSFZ(b []byte) bool {
	head := strings.ToLower(string(b))
	return strings.Contains(head, "<region>") || strings.Contains(head, "<group>")
}

// fillWAV reads the format chunk of a RIFF/WAVE header.
//
// It walks the chunk list rather than assuming `fmt ` sits at byte 12: files
// written by real recorders routinely carry LIST or bext chunks first, and
// assuming the layout produces confidently wrong sample rates.
func fillWAV(probe *Probe, head []byte) {
	const headerSize = 12
	offset := headerSize

	var byteRate uint32
	var dataBytes uint32

	for offset+8 <= len(head) {
		id := string(head[offset : offset+4])
		size := binary.LittleEndian.Uint32(head[offset+4 : offset+8])
		body := offset + 8

		switch id {
		case "fmt ":
			if body+16 > len(head) {
				return
			}
			probe.Channels = int(binary.LittleEndian.Uint16(head[body+2 : body+4]))
			probe.SampleRate = int(binary.LittleEndian.Uint32(head[body+4 : body+8]))
			byteRate = binary.LittleEndian.Uint32(head[body+8 : body+12])
			probe.BitDepth = int(binary.LittleEndian.Uint16(head[body+14 : body+16]))
		case "data":
			dataBytes = size
		}

		if id == "data" {
			break
		}
		// Chunks are word-aligned: an odd size is followed by a pad byte.
		offset = body + int(size)
		if size%2 == 1 {
			offset++
		}
		if offset <= body {
			return // Malformed size; stop rather than loop forever.
		}
	}

	if byteRate > 0 && dataBytes > 0 {
		probe.DurationMS = int(float64(dataBytes) / float64(byteRate) * 1000)
	}
}

// String renders a probe for logs and errors.
func (p Probe) String() string {
	if p.SampleRate > 0 {
		return fmt.Sprintf("%s %s %dHz %dch", p.Kind, p.MIME, p.SampleRate, p.Channels)
	}
	return fmt.Sprintf("%s %s", p.Kind, p.MIME)
}
