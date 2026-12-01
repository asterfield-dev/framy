// SPDX-License-Identifier: Apache-2.0

// Package filemeta reads what the framy CLI tells a quote of a local file
// that is not uploaded (agentapi.FileMeta, docs/agents.md, Commands): its
// type, its size, the width and height of a picture or a clip, and the
// seconds and frame rate of a clip. It reads headers only, with the
// standard library's image decoders (and WebP's from golang.org/x/image),
// and runs nothing: there is no ffmpeg on an agent's machine to count on.
//
// What it cannot read it leaves out, and the server prices the file as it
// prices one it knows less of:
//
//   - seconds, frame rate and size of a clip come from MP4, MOV and M4A
//     files (the boxes of ISO base media: mvhd, tkhd, mdhd, stts); WebM,
//     Matroska, MP3, WAV and other sounds get their type and bytes only;
//   - width and height of a picture come from PNG, JPEG (turned as its
//     EXIF orientation says), GIF and WebP; HEIC and AVIF get their type
//     and bytes only.
package filemeta

import (
	"bufio"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif" // the decoders DecodeConfig knows
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// maxMoov is the most of a clip's moov box that is read; a longer one, of
// hours of video, leaves the seconds out.
const maxMoov = 64 << 20

// Read reads the file at path.
func Read(path string) (agentapi.FileMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return agentapi.FileMeta{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return agentapi.FileMeta{}, err
	}
	if !info.Mode().IsRegular() {
		return agentapi.FileMeta{}, errors.New("not a file")
	}
	m := agentapi.FileMeta{Bytes: info.Size()}
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return agentapi.FileMeta{}, err
	}
	head = head[:n]
	m.ContentType = sniff(head, path)

	switch {
	case isISO(head):
		if iso, ok := readISO(f, info.Size()); ok {
			iso.apply(&m)
		}
	case strings.HasPrefix(m.ContentType, "image/"):
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return m, nil
		}
		br := bufio.NewReader(f)
		cfg, format, err := image.DecodeConfig(br)
		if err != nil {
			return m, nil
		}
		m.Width, m.Height = cfg.Width, cfg.Height
		if format == "jpeg" && turned(f) {
			m.Width, m.Height = m.Height, m.Width
		}
	}
	return m, nil
}

// sniff is the file's media type from its first bytes, without
// parameters, with a few the standard sniffer does not know.
func sniff(head []byte, path string) string {
	ct, _, _ := strings.Cut(http.DetectContentType(head), ";")
	ct = strings.TrimSpace(ct)
	if isISO(head) {
		switch brand := string(head[8:12]); {
		case brand == "qt  ":
			return "video/quicktime"
		case brand == "M4A " || brand == "M4B ":
			return "audio/mp4"
		case brand == "heic" || brand == "heix" || brand == "heim" || brand == "heis" || brand == "mif1" || brand == "msf1":
			return "image/heic"
		case brand == "avif" || brand == "avis":
			return "image/avif"
		case strings.HasPrefix(brand, "3gp"):
			return "video/3gpp"
		}
		return "video/mp4"
	}
	if ct == "application/octet-stream" {
		if byExt, ok := extTypes[strings.ToLower(filepath.Ext(path))]; ok {
			return byExt
		}
	}
	return ct
}

// extTypes name the files the sniffer cannot tell by their bytes: an MP3
// without an ID3 tag, a FLAC, a raw AAC.
var extTypes = map[string]string{
	".mp3":  "audio/mpeg",
	".aac":  "audio/aac",
	".flac": "audio/flac",
	".mkv":  "video/x-matroska",
}

// isISO says the file is ISO base media: an ftyp box first.
func isISO(head []byte) bool {
	return len(head) >= 12 && string(head[4:8]) == "ftyp"
}

// turned says a JPEG's EXIF orientation turns it a quarter, so its width
// is its height as people see it (orientations 5 to 8).
func turned(r io.ReadSeeker) bool {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return false
	}
	o := jpegOrientation(bufio.NewReader(io.LimitReader(r, 1<<20)))
	return o >= 5 && o <= 8
}

// jpegOrientation is the EXIF orientation of a JPEG, 0 when it has none.
func jpegOrientation(r *bufio.Reader) int {
	var soi [2]byte
	if _, err := io.ReadFull(r, soi[:]); err != nil || soi != [2]byte{0xFF, 0xD8} {
		return 0
	}
	for {
		var mk [4]byte
		if _, err := io.ReadFull(r, mk[:2]); err != nil || mk[0] != 0xFF {
			return 0
		}
		// Markers without a length.
		if mk[1] == 0xD8 || (mk[1] >= 0xD0 && mk[1] <= 0xD7) || mk[1] == 0x01 || mk[1] == 0xFF {
			continue
		}
		if mk[1] == 0xDA || mk[1] == 0xD9 { // the image data starts: no EXIF before it
			return 0
		}
		if _, err := io.ReadFull(r, mk[2:]); err != nil {
			return 0
		}
		n := int(binary.BigEndian.Uint16(mk[2:])) - 2
		if n < 0 {
			return 0
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(r, seg); err != nil {
			return 0
		}
		if mk[1] == 0xE1 && len(seg) > 6 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
	}
}

// tiffOrientation reads tag 0x0112 of the first IFD of EXIF's TIFF.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	off := int(bo.Uint32(t[4:8]))
	if off < 8 || off+2 > len(t) {
		return 0
	}
	count := int(bo.Uint16(t[off:]))
	for i := range count {
		e := off + 2 + i*12
		if e+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 {
			return int(bo.Uint16(t[e+8:]))
		}
	}
	return 0
}

// iso is what the boxes of an MP4, a MOV or an M4A say.
type iso struct {
	brand   string
	seconds float64
	video   bool
	audio   bool
	width   int
	height  int
	fps     float64
}

func (i iso) apply(m *agentapi.FileMeta) {
	switch {
	case i.video && i.brand == "qt  ":
		m.ContentType = "video/quicktime"
	case i.video && !strings.HasPrefix(m.ContentType, "video/"):
		m.ContentType = "video/mp4"
	case !i.video && i.audio:
		m.ContentType = "audio/mp4"
	}
	if i.seconds > 0 {
		m.Seconds = round3(i.seconds)
	}
	if i.video {
		m.Width, m.Height = i.width, i.height
		if i.fps > 0 {
			m.FPS = round3(i.fps)
		}
	}
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }

// readISO walks the top boxes of the file and reads moov.
func readISO(r io.ReaderAt, size int64) (iso, bool) {
	var out iso
	found := false
	for off := int64(0); off+8 <= size; {
		var hdr [16]byte
		if _, err := r.ReadAt(hdr[:8], off); err != nil {
			break
		}
		boxSize := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		hlen := int64(8)
		switch boxSize {
		case 1:
			if _, err := r.ReadAt(hdr[8:16], off+8); err != nil {
				return out, found
			}
			boxSize = int64(binary.BigEndian.Uint64(hdr[8:16]))
			hlen = 16
		case 0:
			boxSize = size - off
		}
		if boxSize < hlen || boxSize > size-off {
			break
		}
		switch typ {
		case "ftyp":
			var b [4]byte
			if _, err := r.ReadAt(b[:], off+hlen); err == nil {
				out.brand = string(b[:])
			}
		case "moov":
			if boxSize-hlen > maxMoov {
				return out, found
			}
			body := make([]byte, boxSize-hlen)
			if _, err := r.ReadAt(body, off+hlen); err != nil {
				return out, found
			}
			readMoov(body, &out)
			found = true
		}
		off += boxSize
	}
	return out, found
}

// eachBox calls fn for every box in b.
func eachBox(b []byte, fn func(typ string, body []byte)) {
	for len(b) >= 8 {
		size := uint64(binary.BigEndian.Uint32(b[:4]))
		typ := string(b[4:8])
		hlen := uint64(8)
		switch size {
		case 1:
			if len(b) < 16 {
				return
			}
			size = binary.BigEndian.Uint64(b[8:16])
			hlen = 16
		case 0:
			size = uint64(len(b))
		}
		if size < hlen || size > uint64(len(b)) {
			return
		}
		fn(typ, b[hlen:size])
		b = b[size:]
	}
}

// track is what one trak box says.
type track struct {
	handler   string
	width     int
	height    int
	timescale uint32
	duration  uint64
	samples   uint64
	deltas    uint64
}

func readMoov(b []byte, out *iso) {
	var movieSecs float64
	var tracks []track
	eachBox(b, func(typ string, body []byte) {
		switch typ {
		case "mvhd":
			scale, dur, ok := timesOf(body)
			if ok && scale > 0 && dur > 0 {
				movieSecs = float64(dur) / float64(scale)
			}
		case "trak":
			tracks = append(tracks, readTrak(body))
		}
	})
	// A fragmented file's movie may say no length; its longest track then
	// does.
	var trackSecs float64
	for _, t := range tracks {
		if t.timescale > 0 {
			trackSecs = max(trackSecs, float64(t.duration)/float64(t.timescale))
		}
		switch t.handler {
		case "vide":
			if out.video {
				continue
			}
			out.video = true
			out.width, out.height = t.width, t.height
			if t.deltas > 0 && t.timescale > 0 {
				out.fps = float64(t.samples) * float64(t.timescale) / float64(t.deltas)
			}
		case "soun":
			out.audio = true
		}
	}
	out.seconds = movieSecs
	if out.seconds == 0 {
		out.seconds = trackSecs
	}
}

// timesOf reads the timescale and duration of an mvhd or an mdhd, of
// version 0 or 1. A duration of all ones is unknown.
func timesOf(b []byte) (scale uint32, dur uint64, ok bool) {
	if len(b) < 4 {
		return 0, 0, false
	}
	switch b[0] {
	case 0:
		if len(b) < 20 {
			return 0, 0, false
		}
		scale = binary.BigEndian.Uint32(b[12:16])
		d := binary.BigEndian.Uint32(b[16:20])
		if d == math.MaxUint32 {
			return scale, 0, true
		}
		return scale, uint64(d), true
	case 1:
		if len(b) < 32 {
			return 0, 0, false
		}
		scale = binary.BigEndian.Uint32(b[20:24])
		d := binary.BigEndian.Uint64(b[24:32])
		if d == math.MaxUint64 {
			return scale, 0, true
		}
		return scale, d, true
	}
	return 0, 0, false
}

func readTrak(b []byte) track {
	var t track
	eachBox(b, func(typ string, body []byte) {
		switch typ {
		case "tkhd":
			t.width, t.height = tkhdSize(body)
		case "mdia":
			eachBox(body, func(typ string, body []byte) {
				switch typ {
				case "mdhd":
					if scale, dur, ok := timesOf(body); ok {
						t.timescale, t.duration = scale, dur
					}
				case "hdlr":
					if len(body) >= 12 {
						t.handler = string(body[8:12])
					}
				case "minf":
					eachBox(body, func(typ string, body []byte) {
						if typ != "stbl" {
							return
						}
						eachBox(body, func(typ string, body []byte) {
							if typ == "stts" {
								t.samples, t.deltas = sttsSums(body)
							}
						})
					})
				}
			})
		}
	})
	return t
}

// tkhdSize is a track's width and height as shown: turned a quarter when
// its matrix says so, as a phone's portrait video is.
func tkhdSize(b []byte) (int, int) {
	if len(b) < 4 {
		return 0, 0
	}
	matrix := 40 // after version, flags, times, track id, duration and reserved
	if b[0] == 1 {
		matrix = 52
	}
	if len(b) < matrix+44 {
		return 0, 0
	}
	a := int32(binary.BigEndian.Uint32(b[matrix:]))
	d := int32(binary.BigEndian.Uint32(b[matrix+16:]))
	w := int(binary.BigEndian.Uint32(b[matrix+36:]) >> 16)
	h := int(binary.BigEndian.Uint32(b[matrix+40:]) >> 16)
	if a == 0 && d == 0 {
		return h, w
	}
	return w, h
}

// sttsSums is the number of samples and the sum of their durations.
func sttsSums(b []byte) (samples, deltas uint64) {
	if len(b) < 8 {
		return 0, 0
	}
	n := int(binary.BigEndian.Uint32(b[4:8]))
	if n > (len(b)-8)/8 {
		return 0, 0
	}
	for i := range n {
		e := 8 + i*8
		c := uint64(binary.BigEndian.Uint32(b[e:]))
		samples += c
		deltas += c * uint64(binary.BigEndian.Uint32(b[e+4:]))
	}
	return samples, deltas
}
