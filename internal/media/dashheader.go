package media

import (
	"encoding/binary"
	"math"
)

type mp4Box struct {
	typ             string
	start, hdr, end int
}

func (b mp4Box) payload(data []byte) []byte { return data[b.start+b.hdr : b.end] }

func readBox(data []byte, off, limit int) (mp4Box, bool) {
	if off+8 > limit {
		return mp4Box{}, false
	}
	size := uint64(binary.BigEndian.Uint32(data[off:]))
	hdr := 8
	if size == 1 {
		if off+16 > limit {
			return mp4Box{}, false
		}
		size, hdr = binary.BigEndian.Uint64(data[off+8:]), 16
	}
	if size < uint64(hdr) || size > uint64(limit-off) {
		return mp4Box{}, false
	}
	return mp4Box{string(data[off+4 : off+8]), off, hdr, off + int(size)}, true
}

func childBoxes(data []byte, parent mp4Box) ([]mp4Box, bool) {
	var boxes []mp4Box
	for off := parent.start + parent.hdr; off < parent.end; {
		b, ok := readBox(data, off, parent.end)
		if !ok {
			return nil, false
		}
		boxes = append(boxes, b)
		off = b.end
	}
	return boxes, true
}

func findChild(data []byte, parent mp4Box, typ string) (mp4Box, bool) {
	boxes, _ := childBoxes(data, parent)
	for _, b := range boxes {
		if b.typ == typ {
			return b, true
		}
	}
	return mp4Box{}, false
}

type durationField struct{ v0, v1 int }

var (
	movieHeaderDuration = durationField{v0: 16, v1: 24}
	trackHeaderDuration = durationField{v0: 20, v1: 28}
	mediaHeaderDuration = movieHeaderDuration
)

func (f durationField) at(p []byte) (off, width int, ok bool) {
	if len(p) < 4 {
		return 0, 0, false
	}
	off, width = f.v0, 4
	if p[0] == 1 {
		off, width = f.v1, 8
	}
	return off, width, len(p) >= off+width
}

func (f durationField) read(p []byte) (uint64, bool) {
	off, width, ok := f.at(p)
	if !ok {
		return 0, false
	}
	if width == 4 {
		return uint64(binary.BigEndian.Uint32(p[off:])), true
	}
	return binary.BigEndian.Uint64(p[off:]), true
}

func (f durationField) zero(p []byte) {
	if off, width, ok := f.at(p); ok {
		clear(p[off : off+width])
	}
}

func movieExtendsHeader(duration uint64) []byte {
	if duration > math.MaxUint32 {
		b := binary.BigEndian.AppendUint32(nil, 20)
		b = append(b, "mehd\x01\x00\x00\x00"...)
		return binary.BigEndian.AppendUint64(b, duration)
	}
	b := binary.BigEndian.AppendUint32(nil, 16)
	b = append(b, "mehd\x00\x00\x00\x00"...)
	return binary.BigEndian.AppendUint32(b, uint32(duration))
}

func withBoxSize(b []byte, hdr int) bool {
	if hdr == 16 {
		binary.BigEndian.PutUint64(b[8:], uint64(len(b)))
		return true
	}
	if uint64(len(b)) > math.MaxUint32 {
		return false
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return true
}

func fragmentedMovie(head []byte) (moov mp4Box, ok bool) {
	limit := len(head)
	for off := 0; ; {
		b, ok := readBox(head, off, limit)
		if !ok || (off == 0 && b.typ != "ftyp") {
			return mp4Box{}, false
		}
		switch b.typ {
		case "moov":
			_, fragmented := findChild(head, b, "mvex")
			return b, fragmented
		case "moof", "mdat", "sidx":
			return mp4Box{}, false
		}
		off = b.end
	}
}

func zeroTrackDurations(trak []byte) {
	t, ok := readBox(trak, 0, len(trak))
	if !ok {
		return
	}
	if tkhd, ok := findChild(trak, t, "tkhd"); ok {
		trackHeaderDuration.zero(tkhd.payload(trak))
	}
	if mdia, ok := findChild(trak, t, "mdia"); ok {
		if mdhd, ok := findChild(trak, mdia, "mdhd"); ok {
			mediaHeaderDuration.zero(mdhd.payload(trak))
		}
	}
}

func extendsWithDuration(data []byte, mvex mp4Box, duration uint64) ([]byte, bool) {
	out := append([]byte(nil), data[mvex.start:mvex.end]...)
	if mehd, ok := findChild(out, mp4Box{"mvex", 0, mvex.hdr, len(out)}, "mehd"); ok {
		p := mehd.payload(out)
		if len(p) < 8 || (p[0] == 0 && duration > math.MaxUint32) {
			return nil, false
		}
		if p[0] == 1 {
			if len(p) < 12 {
				return nil, false
			}
			binary.BigEndian.PutUint64(p[4:], duration)
		} else {
			binary.BigEndian.PutUint32(p[4:], uint32(duration))
		}
		return out, true
	}
	out = append(out[:mvex.hdr], append(movieExtendsHeader(duration), out[mvex.hdr:]...)...)
	return out, withBoxSize(out, mvex.hdr)
}

func FixDashHeader(head []byte) (header []byte, cut int64, ok bool) {
	moov, ok := fragmentedMovie(head)
	if !ok {
		return nil, 0, false
	}
	boxes, ok := childBoxes(head, moov)
	if !ok {
		return nil, 0, false
	}
	var duration uint64
	for _, b := range boxes {
		if b.typ == "mvhd" {
			duration, ok = movieHeaderDuration.read(b.payload(head))
		}
	}
	if !ok || duration == 0 {
		return nil, 0, false
	}

	out := append([]byte(nil), head[:moov.start+moov.hdr]...)
	for _, b := range boxes {
		raw := append([]byte(nil), head[b.start:b.end]...)
		switch b.typ {
		case "mvhd":
			movieHeaderDuration.zero(raw[b.hdr:])
		case "trak":
			zeroTrackDurations(raw)
		case "mvex":
			if raw, ok = extendsWithDuration(head, b, duration); !ok {
				return nil, 0, false
			}
		}
		out = append(out, raw...)
	}
	if !withBoxSize(out[moov.start:], moov.hdr) {
		return nil, 0, false
	}
	return out, int64(moov.end), true
}
