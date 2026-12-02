// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// A voice's answer is the largest thing framy reads into memory, and four
// workers read at once in a container of 1 GiB (docs/design.md, Workers). So
// it is read once: the audio bytes into a buffer sized from Content-Length,
// and the JSON envelope as a stream, its base64 decoded as it arrives, so the
// body, the string and the bytes are never in memory together.

// badAnswer is an answer that arrived whole but holds no usable audio. The
// run is paid, so the caller keeps its cost beside the error.
type badAnswer struct{ msg string }

func (e *badAnswer) Error() string { return e.msg }

var (
	errNoAudio   = &badAnswer{"spacexsi answered with no audio"}
	errNotBase64 = &badAnswer{"the audio of the answer is not base64"}
)

// speechAnswer is the JSON SpaceXSI's reference shows for a speech request
// and the guide shows for one that asks for timestamps: the audio in base64.
type speechAnswer struct {
	ContentType string `json:"content_type"`
}

// readSpeech reads the answer: the audio bytes themselves, as the guide
// says, or the JSON envelope the reference shows. framy asks for no
// timestamps, so the bytes are what is expected, but the reference does not
// say so and both are read. An error that is not a *badAnswer is a read that
// broke off: the connection, the deadline or the size limit.
func readSpeech(body io.Reader, length int64, header string, req map[string]any) ([]byte, string, error) {
	br := bufio.NewReaderSize(body, 64<<10)
	mediaType, _, _ := mime.ParseMediaType(header)
	named := ""
	if strings.HasPrefix(mediaType, "audio/") {
		named = mediaType
	}
	first, err := br.Peek(1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, "", err
	}
	var data []byte
	if mediaType == "application/json" || (named == "" && len(first) > 0 && first[0] == '{') {
		var ct string
		data, ct, err = readEnvelope(br, length)
		named = ""
		if strings.HasPrefix(ct, "audio/") {
			named = ct
		}
	} else {
		data, err = readAll(br, length)
	}
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return nil, "", errNoAudio
	}
	// The bytes say what they are; the answer's name and the codec asked
	// for stand in where they do not (storage reads them the same way).
	if ct := http.DetectContentType(data); strings.HasPrefix(ct, "audio/") {
		return data, ct, nil
	}
	if named != "" {
		return data, named, nil
	}
	return data, codecType(req), nil
}

// readAll reads r into one buffer, grown once when the length is known.
func readAll(r io.Reader, length int64) ([]byte, error) {
	var buf bytes.Buffer
	if length > 0 && length <= maxSpeechResponse {
		buf.Grow(int(length) + bytes.MinRead)
	}
	if _, err := buf.ReadFrom(r); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// readEnvelope reads {"audio": "<base64>", "content_type": "audio/…"} and
// decodes the audio while it reads. The members before and after the audio
// are small and are read as JSON; the audio's string is cut out of the
// stream and goes through a base64 decoder into a buffer of the size its
// bytes will have.
func readEnvelope(r io.Reader, length int64) ([]byte, string, error) {
	dec := json.NewDecoder(r)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		if err != nil && !isSyntax(err) {
			return nil, "", err
		}
		return nil, "", errNoAudio
	}
	var contentType string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, "", noAudioUnlessRead(err)
		}
		switch tok {
		case "audio":
			data, rest, err := readAudioString(io.MultiReader(dec.Buffered(), r), length)
			if err != nil {
				return nil, "", err
			}
			if contentType == "" {
				contentType = envelopeRest(rest)
			}
			return data, contentType, nil
		case "content_type":
			if err := dec.Decode(&contentType); err != nil {
				if !isSyntax(err) {
					var typ *json.UnmarshalTypeError
					if !errors.As(err, &typ) {
						return nil, "", err
					}
				}
				contentType = ""
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, "", noAudioUnlessRead(err)
			}
		}
	}
	return nil, "", errNoAudio
}

// readAudioString reads the value of the audio member from r, which starts
// at the colon after its name, and returns the decoded bytes with what is
// left of the stream after the closing quote. A value that is not a string
// is no audio.
func readAudioString(r io.Reader, length int64) ([]byte, io.Reader, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	for _, want := range []byte{':', '"'} {
		b, err := nextByte(br)
		if err != nil {
			return nil, nil, noAudioUnlessRead(err)
		}
		if b != want {
			return nil, nil, errNoAudio
		}
	}
	var buf bytes.Buffer
	if length > 0 && length <= maxSpeechResponse {
		// The base64 is a third larger than its bytes.
		buf.Grow(int(length)*3/4 + bytes.MinRead)
	}
	str := &jsonString{r: br}
	if _, err := buf.ReadFrom(base64.NewDecoder(base64.StdEncoding, str)); err != nil {
		// Text that is not base64 is a bad answer; a stream that ended
		// inside the string, or a limit, is a read that broke off.
		var bad base64.CorruptInputError
		if errors.As(err, &bad) || errors.Is(err, errBadString) {
			return nil, nil, errNotBase64
		}
		return nil, nil, err
	}
	if buf.Len() == 0 {
		return nil, nil, errNoAudio
	}
	return buf.Bytes(), br, nil
}

// envelopeRest reads what follows the audio in the envelope, for the
// content_type member, which is a hint and nothing more: whatever is wrong
// with the rest of it, the audio is already in hand.
func envelopeRest(rest io.Reader) string {
	var a speechAnswer
	// The object is reopened with a member of its own, so the decoder takes
	// the rest of it as the members of an object.
	dec := json.NewDecoder(io.MultiReader(strings.NewReader(`{"_":0`), rest))
	if err := dec.Decode(&a); err != nil {
		return ""
	}
	return a.ContentType
}

func nextByte(br *bufio.Reader) (byte, error) {
	for {
		b, err := br.ReadByte()
		if err != nil {
			return 0, err
		}
		switch b {
		case ' ', '\t', '\r', '\n':
		default:
			return b, nil
		}
	}
}

var errBadString = errors.New("the audio is not a JSON string of base64")

// jsonString reads the body of a JSON string up to its closing quote, as the
// characters the string holds. Base64 has no escapes, but "\/" is legal
// JSON for a slash and is read as one.
type jsonString struct {
	r    *bufio.Reader
	done bool
}

func (s *jsonString) Read(p []byte) (int, error) {
	if s.done {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) {
		b, err := s.r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return n, err
		}
		switch b {
		case '"':
			s.done = true
			return n, io.EOF
		case '\\':
			e, err := s.r.ReadByte()
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = io.ErrUnexpectedEOF
				}
				return n, err
			}
			if e != '/' {
				return n, fmt.Errorf("%w: an escape", errBadString)
			}
			b = '/'
		}
		p[n] = b
		n++
	}
	return n, nil
}

func isSyntax(err error) bool {
	var se *json.SyntaxError
	return errors.As(err, &se)
}

// noAudioUnlessRead says an answer that is not JSON of the shape has no
// audio, and leaves a read that broke off as it is.
func noAudioUnlessRead(err error) error {
	if isSyntax(err) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errNoAudio
	}
	return err
}
