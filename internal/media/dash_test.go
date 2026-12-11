package media

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func box(typ string, payload []byte) []byte {
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(b, uint32(8+len(payload)))
	copy(b[4:], typ)
	return append(b, payload...)
}

func sidxV0(sizes ...uint32) []byte {
	p := make([]byte, 0, 24+12*len(sizes))
	p = append(p, 0, 0, 0, 0)
	p = binary.BigEndian.AppendUint32(p, 1)
	p = binary.BigEndian.AppendUint32(p, 44100)
	p = binary.BigEndian.AppendUint32(p, 0)
	p = binary.BigEndian.AppendUint32(p, 0)
	p = binary.BigEndian.AppendUint16(p, 0)
	p = binary.BigEndian.AppendUint16(p, uint16(len(sizes)))
	for _, s := range sizes {
		p = binary.BigEndian.AppendUint32(p, s)
		p = binary.BigEndian.AppendUint32(p, 44100)
		p = binary.BigEndian.AppendUint32(p, 0x90000000)
	}
	return box("sidx", p)
}

func fakeDash(segments ...int) []byte {
	var f bytes.Buffer
	f.Write(box("ftyp", []byte("dash\x00\x00\x00\x00iso6mp41")))
	f.Write(box("moov", make([]byte, 100)))
	sizes := make([]uint32, len(segments))
	for i, n := range segments {
		sizes[i] = uint32(n)
	}
	f.Write(sidxV0(sizes...))
	for _, n := range segments {
		f.Write(box("moof", make([]byte, 16)))
		f.Write(box("mdat", make([]byte, n-24-8)))
	}
	return f.Bytes()
}

func TestDashFileSize(t *testing.T) {
	file := fakeDash(1000, 2000, 1500)
	size, ok, needMore := DashFileSize(file)
	if !ok || needMore || size != int64(len(file)) {
		t.Fatalf("DashFileSize(full) = %d, %v, %v; want %d, true, false", size, ok, needMore, len(file))
	}

	headerEnd := bytes.Index(file, []byte("moof")) - 4
	for _, cut := range []int{0, 5, 30, headerEnd - 1} {
		if _, ok, needMore := DashFileSize(file[:cut]); ok || !needMore {
			t.Errorf("DashFileSize(first %d bytes) = ok %v needMore %v; want false, true", cut, ok, needMore)
		}
	}
	if size, ok, _ := DashFileSize(file[:headerEnd]); !ok || size != int64(len(file)) {
		t.Errorf("DashFileSize(header only) = %d, %v; want %d", size, ok, len(file))
	}
}

func TestDashFileSize_NotDash(t *testing.T) {
	var f bytes.Buffer
	f.Write(box("ftyp", []byte("M4A \x00\x00\x00\x00")))
	f.Write(box("moov", make([]byte, 50)))
	f.Write(box("mdat", make([]byte, 500)))
	if _, ok, needMore := DashFileSize(f.Bytes()); ok || needMore {
		t.Errorf("DashFileSize(plain mp4) = ok %v needMore %v; want false, false", ok, needMore)
	}
	if _, ok, needMore := DashFileSize([]byte("<html>not a video at all</html>")); ok || needMore {
		t.Errorf("DashFileSize(html) = ok %v needMore %v; want false, false", ok, needMore)
	}
}

func fullBox(typ string, version byte, fields ...[]byte) []byte {
	p := []byte{version, 0, 0, 0}
	for _, f := range fields {
		p = append(p, f...)
	}
	return box(typ, p)
}

func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func youTubeMoov(duration uint32) []byte {
	mvhd := fullBox("mvhd", 0, u32(0), u32(0), u32(44100), u32(duration), make([]byte, 80))
	trex := fullBox("trex", 0, u32(1), u32(1), u32(1024), u32(0), u32(0))
	tkhd := fullBox("tkhd", 0, u32(0), u32(0), u32(1), u32(0), u32(duration), make([]byte, 60))
	mdhd := fullBox("mdhd", 0, u32(0), u32(0), u32(44100), u32(duration), u32(0))
	mdia := box("mdia", append(mdhd, fullBox("hdlr", 0, make([]byte, 21))...))
	trak := box("trak", append(tkhd, mdia...))
	moov := append(append(mvhd, box("mvex", trex)...), trak...)
	return box("moov", append(moov, box("udta", make([]byte, 30))...))
}

func youTubeDash(duration uint32, segments ...int) []byte {
	var f bytes.Buffer
	f.Write(box("ftyp", []byte("dash\x00\x00\x00\x00iso6mp41")))
	f.Write(youTubeMoov(duration))
	sizes := make([]uint32, len(segments))
	for i, n := range segments {
		sizes[i] = uint32(n)
	}
	f.Write(sidxV0(sizes...))
	for _, n := range segments {
		f.Write(box("moof", make([]byte, 16)))
		f.Write(box("mdat", make([]byte, n-24-8)))
	}
	return f.Bytes()
}

func durationAt(t *testing.T, data []byte, path ...string) uint64 {
	t.Helper()
	parent := mp4Box{"", 0, 0, len(data)}
	for _, typ := range path {
		b, ok := findChild(data, parent, typ)
		if !ok {
			t.Fatalf("no %v in the fixed header", path)
		}
		parent = b
	}
	p := parent.payload(data)
	switch parent.typ {
	case "mehd":
		return uint64(binary.BigEndian.Uint32(p[4:]))
	case "tkhd":
		d, _ := trackHeaderDuration.read(p)
		return d
	default:
		d, _ := movieHeaderDuration.read(p)
		return d
	}
}

func TestFixDashHeader_DurationMovesToMovieExtends(t *testing.T) {
	const duration = 44100 * 200
	file := youTubeDash(duration, 1000, 2000)
	header, cut, ok := FixDashHeader(file[:bytes.Index(file, []byte("sidx"))-4])
	if !ok {
		t.Fatal("FixDashHeader refused a YouTube DASH header")
	}
	moovEnd := int64(bytes.Index(file, []byte("sidx")) - 4)
	if cut != moovEnd || len(header) != int(cut)+16 {
		t.Fatalf("cut %d, header %d bytes; want cut %d and 16 bytes more", cut, len(header), moovEnd)
	}
	for _, path := range [][]string{{"moov", "mvhd"}, {"moov", "trak", "tkhd"}, {"moov", "trak", "mdia", "mdhd"}} {
		if d := durationAt(t, header, path...); d != 0 {
			t.Errorf("%v duration = %d, want 0: the samples are all in fragments", path, d)
		}
	}
	if d := durationAt(t, header, "moov", "mvex", "mehd"); d != duration {
		t.Errorf("mehd duration = %d, want %d", d, duration)
	}
	if _, ok := findChild(header, mp4Box{"", 0, 0, len(header)}, "moov"); !ok {
		t.Fatal("moov size doesn't match its new contents")
	}

	served := append(header, file[cut:]...)
	if size, ok, _ := DashFileSize(served); !ok || size != int64(len(served)) {
		t.Errorf("DashFileSize(served) = %d, %v; want %d", size, ok, len(served))
	}
	if !bytes.Equal(file[:8], header[:8]) {
		t.Error("ftyp changed")
	}
}

func TestFixDashHeader_FixedHeaderStaysAsItIs(t *testing.T) {
	file := youTubeDash(1000, 1000)
	header, cut, _ := FixDashHeader(file)
	if again, _, ok := FixDashHeader(append(header, file[cut:]...)); ok {
		t.Fatalf("a fixed header was fixed again into %d bytes", len(again))
	}
}

func TestFixDashHeader_UpdatesExistingMovieExtendsHeader(t *testing.T) {
	trex := fullBox("trex", 0, u32(1), u32(1), u32(1024), u32(0), u32(0))
	mehd := fullBox("mehd", 0, u32(1))
	moov := bytes.Replace(youTubeMoov(5000), box("mvex", trex), box("mvex", append(mehd, trex...)), 1)
	binary.BigEndian.PutUint32(moov, uint32(len(moov)))
	file := append(box("ftyp", []byte("dash\x00\x00\x00\x00iso6mp41")), moov...)
	header, cut, ok := FixDashHeader(file)
	if !ok || len(header) != len(file) || cut != int64(len(file)) {
		t.Fatalf("FixDashHeader with mehd = %d bytes, cut %d, %v; want the same size", len(header), cut, ok)
	}
	if d := durationAt(t, header, "moov", "mvex", "mehd"); d != 5000 {
		t.Errorf("mehd duration = %d, want 5000", d)
	}
}

func TestFixDashHeader_LeavesOtherFilesAlone(t *testing.T) {
	var plain bytes.Buffer
	plain.Write(box("ftyp", []byte("M4A \x00\x00\x00\x00")))
	plain.Write(box("moov", fullBox("mvhd", 0, u32(0), u32(0), u32(44100), u32(5000), make([]byte, 80))))
	plain.Write(box("mdat", make([]byte, 500)))
	full := youTubeDash(5000, 1000)
	moovEnd := bytes.Index(full, []byte("sidx")) - 4
	for name, head := range map[string][]byte{
		"plain mp4":    plain.Bytes(),
		"cut moov":     full[:moovEnd-1],
		"html":         []byte("<html>not a video at all</html>"),
		"zero in mvhd": youTubeDash(0, 1000),
	} {
		if header, _, ok := FixDashHeader(head); ok {
			t.Errorf("FixDashHeader(%s) = %d bytes, want no fix", name, len(header))
		}
	}
}
