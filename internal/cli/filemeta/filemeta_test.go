// SPDX-License-Identifier: Apache-2.0
package filemeta

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// The fixtures are made here, a few hundred bytes each, rather than kept
// as files.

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

	// A fragmented file whose movie says no length takes its track's.
	file = bytes.Join([][]byte{ftyp("iso6"), box("moov", mvhd(1000, 0), trak("vide", tkhd(64, 64, false), 1000, 4000, 0, 0))}, nil)
	m, _ = Read(write(t, "frag.mp4", file))
	if m.Seconds != 4 || m.FPS != 0 || m.Width != 64 {
		t.Errorf("fragmented %+v", m)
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
