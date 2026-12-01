// SPDX-License-Identifier: Apache-2.0
package filemeta

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// Most fixtures are made here, a few hundred bytes each; the files in
// testdata are real ones, made by ffmpeg (TestRealFiles).

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func picture(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{uint8(x * 40), uint8(y * 40), 200, 255})
		}
	}
	return img
}

func TestPNG(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, picture(3, 2)); err != nil {
		t.Fatal(err)
	}
	m, err := Read(write(t, "a.png", b.Bytes()))
	want := agentapi.FileMeta{ContentType: "image/png", Bytes: int64(b.Len()), Width: 3, Height: 2}
	if err != nil || m != want {
		t.Errorf("%+v, %v; want %+v", m, err, want)
	}
}

func TestJPEG(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, picture(4, 3), nil); err != nil {
		t.Fatal(err)
	}
	m, err := Read(write(t, "photo.bin", b.Bytes()))
	want := agentapi.FileMeta{ContentType: "image/jpeg", Bytes: int64(b.Len()), Width: 4, Height: 3}
	if err != nil || m != want {
		t.Errorf("%+v, %v; want %+v", m, err, want)
	}

	// A phone's portrait photo: stored 4x3, turned by EXIF orientation 6.
	for _, order := range []binary.ByteOrder{binary.BigEndian, binary.LittleEndian} {
		turnedJPEG := withExif(b.Bytes(), 6, order)
		m, err = Read(write(t, "portrait.jpg", turnedJPEG))
		if err != nil || m.Width != 3 || m.Height != 4 || m.Bytes != int64(len(turnedJPEG)) {
			t.Errorf("%v: turned %+v, %v", order, m, err)
		}
	}
	// FF fill bytes may come before a marker.
	filled := withExif(b.Bytes(), 6, binary.BigEndian)
	filled = append(append([]byte{}, filled[:2]...), append([]byte{0xFF, 0xFF}, filled[2:]...)...)
	if m, err = Read(write(t, "filled.jpg", filled)); err != nil || m.Width != 3 || m.Height != 4 {
		t.Errorf("fill bytes: %+v, %v", m, err)
	}
	// Orientation 3 is upside down, not turned a quarter.
	m, _ = Read(write(t, "flipped.jpg", withExif(b.Bytes(), 3, binary.BigEndian)))
	if m.Width != 4 || m.Height != 3 {
		t.Errorf("upside down %+v", m)
	}
}

// withExif puts an APP1 segment with an EXIF orientation after the SOI of
// a JPEG.
func withExif(j []byte, orientation uint16, bo binary.ByteOrder) []byte {
	var tiff bytes.Buffer
	if bo == binary.BigEndian {
		tiff.WriteString("MM")
	} else {
		tiff.WriteString("II")
	}
	_ = binary.Write(&tiff, bo, uint16(42))
	_ = binary.Write(&tiff, bo, uint32(8))
	_ = binary.Write(&tiff, bo, uint16(1))      // one entry
	_ = binary.Write(&tiff, bo, uint16(0x0112)) // orientation
	_ = binary.Write(&tiff, bo, uint16(3))      // SHORT
	_ = binary.Write(&tiff, bo, uint32(1))      // one value
	_ = binary.Write(&tiff, bo, orientation)    // the value, left aligned
	_ = binary.Write(&tiff, bo, uint16(0))      // padding
	_ = binary.Write(&tiff, bo, uint32(0))      // no next IFD
	seg := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{}, j[:2]...)
	out = append(out, app1...)
	out = append(out, seg...)
	return append(out, j[2:]...)
}

// box is an ISO base media box.
func box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	b := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(b, uint32(8+len(body)))
	copy(b[4:], typ)
	return append(b, body...)
}

func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func u16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }

func zeros(n int) []byte { return make([]byte, n) }

func ftyp(brand string) []byte {
	return box("ftyp", []byte(brand), u32(0x200), []byte(brand), []byte("mp41"))
}

func mvhd(timescale, duration uint32) []byte {
	return box("mvhd", zeros(4), u32(0), u32(0), u32(timescale), u32(duration), zeros(80))
}

// tkhd is version 0 with a matrix turned a quarter when turn is set.
func tkhd(width, height uint32, turn bool) []byte {
	a, b, c, d := uint32(0x10000), uint32(0), uint32(0), uint32(0x10000)
	if turn {
		a, b, c, d = 0, 0x10000, 0xFFFF0000, 0
	}
	matrix := bytes.Join([][]byte{u32(a), u32(b), u32(0), u32(c), u32(d), u32(0), u32(0), u32(0), u32(0x40000000)}, nil)
	return box("tkhd", zeros(4), u32(0), u32(0), u32(1), u32(0), u32(0), zeros(8), u16(0), u16(0), u16(0), u16(0), matrix, u32(width<<16), u32(height<<16))
}

func trak(handler string, tk []byte, timescale, duration uint32, samples, delta uint32) []byte {
	mdhd := box("mdhd", zeros(4), u32(0), u32(0), u32(timescale), u32(duration), u16(0), u16(0))
	hdlr := box("hdlr", zeros(4), u32(0), []byte(handler), zeros(12), []byte("x\x00"))
	stts := box("stts", zeros(4), u32(1), u32(samples), u32(delta))
	parts := [][]byte{}
	if tk != nil {
		parts = append(parts, tk)
	}
	parts = append(parts, box("mdia", mdhd, hdlr, box("minf", box("stbl", stts))))
	return box("trak", parts...)
}

func TestMP4(t *testing.T) {
	video := trak("vide", tkhd(320, 240, false), 12800, 32000, 60, 512) // 2.5 s at 25 fps
	sound := trak("soun", tkhd(0, 0, false), 44100, 110250, 108, 1024)
	// moov after mdat, as most cameras write it.
	file := bytes.Join([][]byte{ftyp("isom"), box("mdat", zeros(64)), box("moov", mvhd(1000, 2500), video, sound)}, nil)
	m, err := Read(write(t, "clip.mp4", file))
	want := agentapi.FileMeta{ContentType: "video/mp4", Bytes: int64(len(file)), Width: 320, Height: 240, Seconds: 2.5, FPS: 25}
	if err != nil || m != want {
		t.Errorf("%+v, %v; want %+v", m, err, want)
	}

	// A portrait clip from a phone, as a MOV at 29.97 fps.
	video = trak("vide", tkhd(1920, 1080, true), 30000, 30030, 30, 1001)
	file = bytes.Join([][]byte{ftyp("qt  "), box("moov", mvhd(600, 601), video)}, nil)
	m, err = Read(write(t, "IMG_0001.MOV", file))
	want = agentapi.FileMeta{ContentType: "video/quicktime", Bytes: int64(len(file)), Width: 1080, Height: 1920, Seconds: 1.002, FPS: 29.97}
	if err != nil || m != want {
		t.Errorf("%+v, %v; want %+v", m, err, want)
	}

	// A sound only: an M4A, and an MP4 that holds no video.
	for _, brand := range []string{"M4A ", "isom"} {
		file = bytes.Join([][]byte{ftyp(brand), box("moov", mvhd(44100, 441000), sound)}, nil)
		m, err = Read(write(t, "voice.m4a", file))
		want = agentapi.FileMeta{ContentType: "audio/mp4", Bytes: int64(len(file)), Seconds: 10}
		if err != nil || m != want {
			t.Errorf("%s: %+v, %v; want %+v", brand, m, err, want)
		}
	}

	// A fragmented file with mehd takes its length from there: mvhd
	// counts only the samples in moov. Real fragmented files are in
	// TestRealFiles.
	mehd := box("mehd", zeros(4), u32(7000))
	file = bytes.Join([][]byte{ftyp("iso6"), box("moov", mvhd(1000, 500), trak("vide", tkhd(64, 64, false), 1000, 500, 5, 100), box("mvex", mehd))}, nil)
	m, _ = Read(write(t, "frag.mp4", file))
	if m.Seconds != 7 || m.FPS != 10 || m.Width != 64 {
		t.Errorf("fragmented with mehd %+v", m)
	}

	// An old QuickTime file starts with wide and mdat, not ftyp; its name
	// gives the type.
	file = bytes.Join([][]byte{box("wide"), box("mdat", zeros(16)), box("moov", mvhd(600, 1200), trak("vide", tkhd(640, 480, false), 600, 1200, 48, 25))}, nil)
	m, err = Read(write(t, "old.mov", file))
	want = agentapi.FileMeta{ContentType: "video/quicktime", Bytes: int64(len(file)), Width: 640, Height: 480, Seconds: 2, FPS: 24}
	if err != nil || m != want {
		t.Errorf("old QuickTime %+v, %v; want %+v", m, err, want)
	}

	// Numbers past what a clip can be are left out: a length of 2^63
	// seconds, and a frame rate from sums that overflow.
	huge := box("mvhd", []byte{1, 0, 0, 0}, zeros(16), u32(1), binary.BigEndian.AppendUint64(nil, 1<<63), zeros(80))
	stts := box("stts", zeros(4), u32(3), u32(0xFFFFFFFF), u32(0xFFFFFFFF), u32(0xFFFFFFFF), u32(0xFFFFFFFF), u32(0xFFFFFFFF), u32(0xFFFFFFFF))
	mdhd := box("mdhd", zeros(4), u32(0), u32(0), u32(1000), u32(1000), u16(0), u16(0))
	hdlr := box("hdlr", zeros(4), u32(0), []byte("vide"), zeros(12), []byte("x\x00"))
	odd := box("trak", tkhd(64, 64, false), box("mdia", mdhd, hdlr, box("minf", box("stbl", stts))))
	file = bytes.Join([][]byte{ftyp("isom"), box("moov", huge, odd)}, nil)
	m, err = Read(write(t, "absurd.mp4", file))
	want = agentapi.FileMeta{ContentType: "video/mp4", Bytes: int64(len(file)), Width: 64, Height: 64}
	if err != nil || m != want {
		t.Errorf("absurd numbers %+v, %v; want %+v", m, err, want)
	}

	// A file cut short before its moov keeps its type and bytes alone.
	full := bytes.Join([][]byte{ftyp("isom"), box("moov", mvhd(1000, 2500), trak("vide", tkhd(320, 240, false), 12800, 32000, 60, 512))}, nil)
	cut := full[:len(full)-20]
	m, err = Read(write(t, "cut.mp4", cut))
	want = agentapi.FileMeta{ContentType: "video/mp4", Bytes: int64(len(cut))}
	if err != nil || m != want {
		t.Errorf("cut %+v, %v; want %+v", m, err, want)
	}

	// Boxes that lie about their sizes do not take it down.
	bad := append(ftyp("isom"), u32(0xFFFFFFF0)...)
	bad = append(bad, []byte("moov")...)
	if _, err := Read(write(t, "bad.mp4", bad)); err != nil {
		t.Errorf("bad sizes: %v", err)
	}
	inner := box("moov", append(u32(4), []byte("trak")...), mvhd(1000, 1000))
	if m, err := Read(write(t, "bad2.mp4", append(ftyp("isom"), inner...))); err != nil || m.Seconds != 0 && m.Seconds != 1 {
		t.Errorf("bad inner size: %+v %v", m, err)
	}
}

func TestOtherFiles(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"notes.txt", []byte("a red fox\n"), "text/plain"},
		{"song.mp3", []byte{0xFF, 0xFB, 0x90, 0x64, 0, 0, 0, 0}, "audio/mpeg"},
		{"tagged.mp3", append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), zeros(20)...), "audio/mpeg"},
		{"clip.webm", []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81, 0x01}, "video/webm"},
		{"x.heic", ftyp("heic"), "image/heic"},
		{"blob", []byte{0, 1, 2, 3, 0xFE}, "application/octet-stream"},
		{"empty.png", nil, "text/plain"},
	} {
		m, err := Read(write(t, tc.name, tc.data))
		if err != nil || m.ContentType != tc.want || m.Bytes != int64(len(tc.data)) || m.Width != 0 || m.Seconds != 0 {
			t.Errorf("%s: %+v, %v; want %s", tc.name, m, err, tc.want)
		}
	}
	if _, err := Read(t.TempDir()); err == nil {
		t.Error("a folder was read")
	}
	if _, err := Read(filepath.Join(t.TempDir(), "none")); !os.IsNotExist(err) {
		t.Errorf("a missing file: %v", err)
	}
}

// wav is a RIFF WAVE file with a fmt chunk of byteRate and n bytes of
// data.
func wav(byteRate uint32, n int) []byte {
	var b bytes.Buffer
	le := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	le(uint32(4 + 8 + 16 + 8 + n))
	b.WriteString("WAVEfmt ")
	le(uint32(16))
	le(uint16(1)) // PCM
	le(uint16(1)) // one channel
	le(byteRate)  // sample rate
	le(byteRate)  // byte rate
	le(uint16(1)) // block align
	le(uint16(8)) // bits per sample
	b.WriteString("data")
	le(uint32(n))
	b.Write(make([]byte, n))
	return b.Bytes()
}

// TestOneCeilingForEveryLength: no reader gives a length past a day. A WAV
// of one byte a second and 200,000 bytes would be 55 hours.
func TestOneCeilingForEveryLength(t *testing.T) {
	m, err := Read(write(t, "long.wav", wav(1, 200_000)))
	if err != nil || m.ContentType != "audio/wave" || m.Seconds != 0 {
		t.Errorf("a WAV of 200,000 s: %+v %v", m, err)
	}
	m, err = Read(write(t, "day.wav", wav(1, 86_400)))
	if err != nil || m.Seconds != 86_400 {
		t.Errorf("a WAV of a day: %+v %v", m, err)
	}
	if m, _ := Read(write(t, "short.wav", wav(8000, 4000))); m.Seconds != 0.5 {
		t.Errorf("a WAV of 0.5 s: %+v", m)
	}
	for _, tc := range []agentapi.FileMeta{
		{Seconds: 86_400.5, FPS: 1000.5},
		{Seconds: -1, FPS: -1},
		{Seconds: math.NaN(), FPS: math.Inf(1)},
		{Seconds: 0.0004, FPS: 0.0004},
	} {
		m := tc
		plausible(&m)
		if m.Seconds != 0 || m.FPS != 0 {
			t.Errorf("%+v kept as %+v", tc, m)
		}
	}
}

// TestRealFiles reads files ffmpeg made (testdata, a few KB each):
//
//	frag.mp4       -movflags frag_keyframe+empty_moov, 2 s at 10 fps and a
//	               sound: moov has no samples, the fragments all of them
//	frag-moov.mp4  -movflags frag_keyframe: the first fragment in moov
//	clip.mp4       -movflags +faststart, 1 s at 25 fps
//	tone.wav       0.5 s; piped.wav, the same written to a pipe, with no
//	               sizes in its header
//	clip.webm, tone.mp3: no length read
//
// The numbers are ffprobe's: frag.mp4's sound runs to 2.128 s and its
// video's average rate is 9.398.
func TestRealFiles(t *testing.T) {
	for _, c := range []struct {
		name string
		want agentapi.FileMeta
	}{
		{"frag.mp4", agentapi.FileMeta{ContentType: "video/mp4", Width: 64, Height: 48, Seconds: 2.128, FPS: 9.398}},
		{"frag-moov.mp4", agentapi.FileMeta{ContentType: "video/mp4", Width: 64, Height: 48, Seconds: 2, FPS: 10}},
		{"clip.mp4", agentapi.FileMeta{ContentType: "video/mp4", Width: 64, Height: 48, Seconds: 1, FPS: 25}},
		{"tone.wav", agentapi.FileMeta{ContentType: "audio/wave", Seconds: 0.5}},
		{"piped.wav", agentapi.FileMeta{ContentType: "audio/wave", Seconds: 0.5}},
		{"clip.webm", agentapi.FileMeta{ContentType: "video/webm"}},
		{"tone.mp3", agentapi.FileMeta{ContentType: "audio/mpeg"}},
	} {
		p := filepath.Join("testdata", c.name)
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		c.want.Bytes = info.Size()
		if m, err := Read(p); err != nil || m != c.want {
			t.Errorf("%s: %+v, %v; want %+v", c.name, m, err, c.want)
		}
	}
}

// endless is a file of any size whose every 8 bytes are an empty free
// box; it counts its reads.
type endless struct{ reads int }

func (e *endless) ReadAt(p []byte, off int64) (int, error) {
	e.reads++
	for i := range p {
		switch (off + int64(i)) % 8 {
		case 3:
			p[i] = 8
		case 4, 5, 6, 7:
			p[i] = "free"[(off+int64(i))%8-4]
		default:
			p[i] = 0
		}
	}
	return len(p), nil
}

// TestHostileMP4 reads files made to take the reader down: the time and
// memory it takes stay bounded whatever the file says.
func TestHostileMP4(t *testing.T) {
	// 100 GB of 8-byte boxes: the walk stops after maxTopBoxes reads.
	e := &endless{}
	start := time.Now()
	if out, found := readISO(e, 100<<30); found || out.seconds != 0 {
		t.Errorf("endless boxes: %+v %v", out, found)
	}
	if e.reads > maxTopBoxes+1 || time.Since(start) > 5*time.Second {
		t.Errorf("endless boxes: %d reads in %v", e.reads, time.Since(start))
	}

	// A moov of almost 16 MB of empty traks, 2 million of them: a few
	// are looked at, and nothing is kept per trak.
	traks := bytes.Repeat(box("trak"), (maxMoov-256)/8)
	file := append(ftyp("isom"), box("moov", mvhd(1000, 1000), traks)...)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start = time.Now()
	out, found := readISO(bytes.NewReader(file), int64(len(file)))
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	if !found || out.seconds != 1 {
		t.Errorf("empty traks: %+v %v", out, found)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 2*maxMoov || took > 5*time.Second {
		t.Errorf("empty traks: %d bytes allocated, %v", alloc, took)
	}

	// A moov over 16 MB is not read: the clip keeps its type alone.
	big := append(ftyp("isom"), u32(maxMoov+9)...)
	big = append(big, "moov"...)
	if out, found := readISO(bytes.NewReader(big), int64(len(big))+maxMoov+1); found || out.seconds != 0 {
		t.Errorf("a moov over the limit was read: %+v", out)
	}
}
