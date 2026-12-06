// SPDX-License-Identifier: Apache-2.0

// Package filemeta reads what the framy CLI tells a quote of a local file
// that is not uploaded (agentapi.FileMeta, docs/agents.md, Commands): its
// type, its size, the width and height of a picture or a clip, and the
// seconds and frame rate of a clip. It reads headers only, with the
// standard library's image decoders (and WebP's from golang.org/x/image),
// and runs nothing: there is no ffmpeg on an agent's machine to count on.
//
// What it cannot read it leaves out, never 0, and the server prices the
// file as it prices one it knows less of:
//
//   - seconds, frame rate and size of a clip come from MP4, MOV and M4A
//     files (the boxes of ISO base media: mvhd, tkhd, mdhd, stts; and for a
//     fragmented file mehd, else the sum of its fragments' samples); the
//     seconds of a WAV from its fmt and data chunks; WebM, Matroska, MP3
//     and other sounds get their type and bytes only;
//   - width and height of a picture come from PNG, JPEG (turned as its
//     EXIF orientation says), GIF and WebP; HEIC and AVIF get their type
//     and bytes only.
//
// The file is the agent's, from anywhere, so every read is bounded: a moov
// of at most 16 MB read at once, a fixed number of boxes and tracks, and
// numbers past a day or past 1000 frames a second left out.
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
	"math/bits"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

const (
	// maxMoov is the most of a clip's moov box that is read; a two-hour
	// video's is a few MB. A longer one leaves the clip's numbers out.
	maxMoov = 16 << 20
	// maxFragment is the most of one fragment's moof that is read.
	maxFragment = 1 << 20
	// maxTopBoxes bounds the walk over the file's top boxes; a fragmented
	// file has two per fragment. A walk cut short sums no fragments.
	maxTopBoxes = 1 << 16
	// maxBoxes bounds the boxes read inside moov and the fragments, at
	// every depth, together.
	maxBoxes = 1 << 16
	// maxTracks is how many tracks are looked at.
	maxTracks = 64
	// maxSeconds and maxFPS bound what is plausible for every type
	// (plausible); past them a number is left out.
	maxSeconds = 24 * 60 * 60
	maxFPS     = 1000
	// maxChunks bounds the chunks of a WAV walked to find its data.
	maxChunks = 64
)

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
	case isISO(head) || isBoxed(head):
		if iso, ok := readISO(f, info.Size()); ok {
			iso.apply(&m)
		}
	case isWAV(head):
		m.Seconds = wavSeconds(f, info.Size())
	case strings.HasPrefix(m.ContentType, "image/"):
		readImage(f, &m)
	}
	plausible(&m)
	return m, nil
}

// plausible keeps the lengths every reader found only when they can be
// true, in one place for every type: seconds above 0 and up to a day,
// frames per second above 0 and up to 1000, each rounded to a thousandth.
// Anything else is left out, never sent as a number the reader could not
// tell.
func plausible(m *agentapi.FileMeta) {
	if !(m.Seconds > 0 && m.Seconds <= maxSeconds) {
		m.Seconds = 0
	}
	if !(m.FPS > 0 && m.FPS <= maxFPS) {
		m.FPS = 0
	}
	m.Seconds, m.FPS = round3(m.Seconds), round3(m.FPS)
}

// readImage reads an image's width and height, turned by a JPEG's EXIF
// orientation; nothing when the image cannot be read.
func readImage(f *os.File, m *agentapi.FileMeta) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return
	}
	cfg, format, err := image.DecodeConfig(bufio.NewReader(f))
	if err != nil {
		return
	}
	m.Width, m.Height = cfg.Width, cfg.Height
	if format == "jpeg" && turned(f) {
		m.Width, m.Height = m.Height, m.Width
	}
}

// sniff is the file's media type from its first bytes, without
// parameters, with a few the standard sniffer does not know.
func sniff(head []byte, path string) string {
	ct, _, _ := strings.Cut(http.DetectContentType(head), ";")
	ct = strings.TrimSpace(ct)
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case isISO(head):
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
	case isBoxed(head):
		// An old QuickTime file, or an MP4 without ftyp: the name tells.
		if t, ok := boxedTypes[ext]; ok {
			return t
		}
		return "video/quicktime"
	}
	if ct == "application/ogg" {
		if ext == ".opus" {
			return "audio/opus"
		}
		return "audio/ogg"
	}
	if ct == "application/octet-stream" {
		if byExt, ok := extTypes[ext]; ok {
			return byExt
		}
	}
	return ct
}

// extTypes name the files the sniffer cannot tell by their bytes: an MP3
// without an ID3 tag, a FLAC, a raw AAC, an Ogg or Opus recording.
var extTypes = map[string]string{
	".mp3":  "audio/mpeg",
	".aac":  "audio/aac",
	".flac": "audio/flac",
	".ogg":  "audio/ogg",
	".opus": "audio/opus",
	".mkv":  "video/x-matroska",
}

// boxedTypes name an ISO file that starts without ftyp.
var boxedTypes = map[string]string{
	".mp4": "video/mp4",
	".m4v": "video/mp4",
	".m4a": "audio/mp4",
	".mov": "video/quicktime",
	".qt":  "video/quicktime",
}

// isISO says the file is ISO base media: an ftyp box first.
func isISO(head []byte) bool {
	return len(head) >= 12 && string(head[4:8]) == "ftyp"
}

// isBoxed says the file starts with a box of ISO base media other than
// ftyp, as QuickTime files once did: moov, mdat, wide, free or skip.
func isBoxed(head []byte) bool {
	if len(head) < 8 {
		return false
	}
	switch string(head[4:8]) {
	case "moov", "mdat", "wide", "free", "skip":
		size := binary.BigEndian.Uint32(head[:4])
		return size == 0 || size == 1 || size >= 8
	}
	return false
}

// isWAV says the file is RIFF WAVE.
func isWAV(head []byte) bool {
	return len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE"
}

// wavSeconds is a WAV's length: the bytes of its data chunk by the byte
// rate of its fmt chunk; 0 when either is missing. A data chunk that says
// no size, or more than the file has, as a WAV written to a pipe does, is
// what the file holds after its header.
func wavSeconds(r io.ReaderAt, size int64) float64 {
	var byteRate uint32
	for off, i := int64(12), 0; off+8 <= size && i < maxChunks; i++ {
		var hdr [8]byte
		if _, err := r.ReadAt(hdr[:], off); err != nil {
			return 0
		}
		n := int64(binary.LittleEndian.Uint32(hdr[4:]))
		body := off + 8
		switch string(hdr[:4]) {
		case "fmt ":
			var f [12]byte
			if n < 12 {
				return 0
			}
			if _, err := r.ReadAt(f[:], body); err != nil {
				return 0
			}
			byteRate = binary.LittleEndian.Uint32(f[8:12])
		case "data":
			if byteRate == 0 {
				return 0
			}
			if n == 0 || n == math.MaxUint32 || n > size-body {
				n = size - body
			}
			return float64(n) / float64(byteRate)
		}
		off = body + n + n&1
	}
	return 0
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
		b, err := r.ReadByte()
		if err != nil || b != 0xFF {
			return 0
		}
		// Any number of FF fill bytes may come before the marker.
		mk, err := r.ReadByte()
		for err == nil && mk == 0xFF {
			mk, err = r.ReadByte()
		}
		if err != nil {
			return 0
		}
		switch {
		case mk == 0xD8 || (mk >= 0xD0 && mk <= 0xD7) || mk == 0x01: // no length
			continue
		case mk == 0xDA || mk == 0xD9: // the image data starts: no EXIF before it
			return 0
		}
		var l [2]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return 0
		}
		n := int(binary.BigEndian.Uint16(l[:])) - 2
		if n < 0 {
			return 0
		}
		if mk != 0xE1 {
			if _, err := r.Discard(n); err != nil {
				return 0
			}
			continue
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(r, seg); err != nil {
			return 0
		}
		if len(seg) > 6 && string(seg[:6]) == "Exif\x00\x00" {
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
	m.Seconds = i.seconds
	if i.video {
		m.Width, m.Height = i.width, i.height
		m.FPS = i.fps
	}
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }

// isoReader is the state of one walk over an ISO file.
type isoReader struct {
	out iso
	// boxes is what is left of maxBoxes.
	boxes int
	// tracks counts the trak boxes looked at.
	tracks int
	// movieScale and movieDur are mvhd's; fragDur is mehd's, in the
	// movie's timescale.
	movieScale uint32
	movieDur   uint64
	fragDur    uint64
	// longest is the longest track by its mdhd, in seconds.
	longest float64
	// video is the first video track's id, by tkhd.
	video uint32
	// byTrack is what moov and the fragments say of each track, at most
	// maxTracks of them.
	byTrack map[uint32]*trackSum
	// fragmented: moov has mvex, or the file has a fragment. Then mvhd
	// counts only the samples in moov, so the length is mehd's, or the
	// sum of moov's samples and the fragments'.
	fragmented bool
	// fragOK is false once a fragment could not be summed whole.
	fragOK    bool
	fragments int
	buf       []byte
}

// trackSum is one track: its timescale and default sample duration from
// moov, and its samples and their durations, in moov and the fragments.
type trackSum struct {
	scale    uint32
	defDur   uint32
	samples  uint64
	duration uint64
}

func (s *isoReader) track(id uint32) *trackSum {
	if t, ok := s.byTrack[id]; ok {
		return t
	}
	if len(s.byTrack) >= maxTracks {
		return nil
	}
	t := &trackSum{}
	s.byTrack[id] = t
	return t
}

// readISO walks the top boxes of the file, reads moov at once and each
// fragment's moof.
func readISO(r io.ReaderAt, size int64) (iso, bool) {
	s := &isoReader{boxes: maxBoxes, byTrack: map[uint32]*trackSum{}, fragOK: true}
	found := false
	off := int64(0)
walk:
	for n := 0; off+8 <= size; n++ {
		if n == maxTopBoxes {
			s.fragOK = false
			break
		}
		var hdr [16]byte
		if _, err := r.ReadAt(hdr[:8], off); err != nil {
			s.fragOK = false
			break
		}
		boxSize := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		hlen := int64(8)
		switch boxSize {
		case 1:
			if _, err := r.ReadAt(hdr[8:16], off+8); err != nil {
				s.fragOK = false
				break walk
			}
			u := binary.BigEndian.Uint64(hdr[8:16])
			if u > math.MaxInt64 {
				u = math.MaxInt64
			}
			boxSize = int64(u)
			hlen = 16
		case 0:
			boxSize = size - off
		}
		if boxSize < hlen || boxSize > size-off {
			s.fragOK = false
			break
		}
		switch typ {
		case "ftyp":
			var b [4]byte
			if _, err := r.ReadAt(b[:], off+hlen); err == nil {
				s.out.brand = string(b[:])
			}
		case "moov":
			if found || boxSize-hlen > maxMoov {
				return s.out, found
			}
			body := make([]byte, boxSize-hlen)
			if _, err := r.ReadAt(body, off+hlen); err != nil {
				return s.out, found
			}
			s.readMoov(body)
			found = true
		case "moof":
			s.fragments++
			if boxSize-hlen > maxFragment {
				s.fragOK = false
				break
			}
			if cap(s.buf) < int(boxSize-hlen) {
				s.buf = make([]byte, boxSize-hlen)
			}
			body := s.buf[:boxSize-hlen]
			if _, err := r.ReadAt(body, off+hlen); err != nil {
				s.fragOK = false
				break
			}
			s.readMoof(body)
		}
		off += boxSize
	}
	s.finish()
	return s.out, found
}

// eachBox calls fn for every box in b while the walk has boxes left.
func (s *isoReader) eachBox(b []byte, fn func(typ string, body []byte)) {
	for len(b) >= 8 {
		if s.boxes <= 0 {
			s.fragOK = false
			return
		}
		s.boxes--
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

func (s *isoReader) readMoov(b []byte) {
	s.eachBox(b, func(typ string, body []byte) {
		switch typ {
		case "mvhd":
			if scale, dur, ok := timesOf(body); ok {
				s.movieScale, s.movieDur = scale, dur
			}
		case "trak":
			if s.tracks < maxTracks {
				s.tracks++
				s.readTrak(body)
			}
		case "mvex":
			s.fragmented = true
			s.eachBox(body, func(typ string, body []byte) {
				switch typ {
				case "mehd":
					s.fragDur = mehdDuration(body)
				case "trex":
					// version and flags, track id, description index, then
					// the default sample duration.
					if len(body) >= 16 {
						if t := s.track(binary.BigEndian.Uint32(body[4:8])); t != nil {
							t.defDur = binary.BigEndian.Uint32(body[12:16])
						}
					}
				}
			})
		}
	})
}

// readTrak reads one track and keeps of it only what the file's numbers
// need: the first video track's size and frame rate, that there is sound,
// the longest duration, and each track's timescale for its fragments.
func (s *isoReader) readTrak(b []byte) {
	var (
		id              uint32
		width, height   int
		handler         string
		scale           uint32
		dur             uint64
		samples, deltas uint64
	)
	s.eachBox(b, func(typ string, body []byte) {
		switch typ {
		case "tkhd":
			id = tkhdID(body)
			width, height = tkhdSize(body)
		case "mdia":
			s.eachBox(body, func(typ string, body []byte) {
				switch typ {
				case "mdhd":
					if sc, d, ok := timesOf(body); ok {
						scale, dur = sc, d
					}
				case "hdlr":
					if len(body) >= 12 {
						handler = string(body[8:12])
					}
				case "minf":
					s.eachBox(body, func(typ string, body []byte) {
						if typ != "stbl" {
							return
						}
						s.eachBox(body, func(typ string, body []byte) {
							if typ == "stts" {
								samples, deltas = sttsSums(body)
							}
						})
					})
				}
			})
		}
	})
	if t := s.track(id); t != nil && scale > 0 {
		t.scale = scale
		t.samples, t.duration = samples, deltas
	}
	if scale > 0 {
		s.longest = max(s.longest, float64(dur)/float64(scale))
	}
	switch handler {
	case "vide":
		if s.out.video {
			return
		}
		s.out.video = true
		s.video = id
		s.out.width, s.out.height = width, height
		if deltas > 0 && scale > 0 {
			s.out.fps = float64(samples) * float64(scale) / float64(deltas)
		}
	case "soun":
		s.out.audio = true
	}
}

// readMoof adds a fragment's samples to their tracks: per traf, tfhd's
// track and default sample duration, then each trun's samples.
func (s *isoReader) readMoof(b []byte) {
	s.eachBox(b, func(typ string, body []byte) {
		if typ != "traf" {
			return
		}
		var t *trackSum
		var defDur uint32
		s.eachBox(body, func(typ string, body []byte) {
			switch typ {
			case "tfhd":
				id, d, ok := tfhdDefaults(body)
				if !ok {
					s.fragOK = false
					return
				}
				if t = s.track(id); t == nil {
					s.fragOK = false
					return
				}
				defDur = d
				if defDur == 0 {
					defDur = t.defDur
				}
			case "trun":
				if t == nil {
					s.fragOK = false
					return
				}
				n, sum, ok := trunSums(body, defDur)
				if !ok {
					s.fragOK = false
					return
				}
				var c1, c2 uint64
				t.samples, c1 = bits.Add64(t.samples, n, 0)
				t.duration, c2 = bits.Add64(t.duration, sum, 0)
				if c1 != 0 || c2 != 0 {
					s.fragOK = false
				}
			}
		})
	})
}

// finish sets the seconds: of a whole file, mvhd's, else its longest
// track's; of a fragmented one, mehd's, else the longest track by its
// samples in moov and in every fragment, when the walk read them all. A
// fragmented video's frame rate comes from the same sums.
func (s *isoReader) finish() {
	if !s.fragmented && s.fragments == 0 {
		if s.movieScale > 0 && s.movieDur > 0 {
			s.out.seconds = float64(s.movieDur) / float64(s.movieScale)
		} else {
			s.out.seconds = s.longest
		}
		return
	}
	s.out.fps = 0
	if !s.fragOK {
		return
	}
	for _, t := range s.byTrack {
		if t.scale > 0 {
			s.out.seconds = max(s.out.seconds, float64(t.duration)/float64(t.scale))
		}
	}
	if v, ok := s.byTrack[s.video]; ok && s.out.video && v.duration > 0 && v.scale > 0 {
		s.out.fps = float64(v.samples) * float64(v.scale) / float64(v.duration)
	}
	if s.movieScale > 0 && s.fragDur > 0 {
		s.out.seconds = float64(s.fragDur) / float64(s.movieScale)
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

// mehdDuration is the fragment_duration of an mehd, of version 0 or 1.
func mehdDuration(b []byte) uint64 {
	switch {
	case len(b) >= 12 && b[0] == 1:
		return binary.BigEndian.Uint64(b[4:12])
	case len(b) >= 8 && b[0] == 0:
		return uint64(binary.BigEndian.Uint32(b[4:8]))
	}
	return 0
}

// tkhdID is a track's id, after version, flags and two times.
func tkhdID(b []byte) uint32 {
	switch {
	case len(b) >= 24 && b[0] == 1:
		return binary.BigEndian.Uint32(b[20:24])
	case len(b) >= 16 && b[0] == 0:
		return binary.BigEndian.Uint32(b[12:16])
	}
	return 0
}

// tfhdDefaults reads a tfhd: its track and, when its flags say it has one,
// its default sample duration.
func tfhdDefaults(b []byte) (id, defDur uint32, ok bool) {
	if len(b) < 8 {
		return 0, 0, false
	}
	flags := binary.BigEndian.Uint32(b[:4]) & 0xFFFFFF
	id = binary.BigEndian.Uint32(b[4:8])
	off := 8
	if flags&0x1 != 0 { // base data offset
		off += 8
	}
	if flags&0x2 != 0 { // sample description index
		off += 4
	}
	if flags&0x8 != 0 {
		if len(b) < off+4 {
			return 0, 0, false
		}
		defDur = binary.BigEndian.Uint32(b[off:])
	}
	return id, defDur, true
}

// trunSums is a trun's sample count and the sum of their durations: each
// sample's own when the flags say they are there, else defDur each.
func trunSums(b []byte, defDur uint32) (samples, sum uint64, ok bool) {
	if len(b) < 8 {
		return 0, 0, false
	}
	flags := binary.BigEndian.Uint32(b[:4]) & 0xFFFFFF
	count := uint64(binary.BigEndian.Uint32(b[4:8]))
	off := 8
	if flags&0x1 != 0 { // data offset
		off += 4
	}
	if flags&0x4 != 0 { // first sample flags
		off += 4
	}
	per := 0
	for _, bit := range []uint32{0x100, 0x200, 0x400, 0x800} {
		if flags&bit != 0 {
			per += 4
		}
	}
	if flags&0x100 == 0 {
		if defDur == 0 {
			return 0, 0, false
		}
		hi, lo := bits.Mul64(count, uint64(defDur))
		return count, lo, hi == 0
	}
	if off > len(b) || count > uint64((len(b)-off)/per) {
		return 0, 0, false
	}
	for i := range int(count) {
		var c uint64
		sum, c = bits.Add64(sum, uint64(binary.BigEndian.Uint32(b[off+i*per:])), 0)
		if c != 0 {
			return 0, 0, false
		}
	}
	return count, sum, true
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

// sttsSums is the number of samples and the sum of their durations; 0 and
// 0 when the table does not fit its box or the sums overflow.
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
		hi, d := bits.Mul64(c, uint64(binary.BigEndian.Uint32(b[e+4:])))
		var c1, c2 uint64
		samples, c1 = bits.Add64(samples, c, 0)
		deltas, c2 = bits.Add64(deltas, d, 0)
		if hi != 0 || c1 != 0 || c2 != 0 {
			return 0, 0
		}
	}
	return samples, deltas
}
