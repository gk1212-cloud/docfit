// Package imgproc implements zero-dependency image decoding, EXIF/GPS/metadata
// inspection and scrubbing, DPI header injection, high-quality resizing,
// signature enhancement, and exact byte-range compression.
package imgproc

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"strings"
)

// MetadataReport summarizes privacy-sensitive metadata found in an image.
type MetadataReport struct {
	Format      string            `json:"format"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	SizeBytes   int               `json:"size_bytes"`
	DPI         int               `json:"dpi,omitempty"`
	Orientation int               `json:"orientation,omitempty"`
	HasEXIF     bool              `json:"has_exif"`
	HasGPS      bool              `json:"has_gps"`
	HasXMP      bool              `json:"has_xmp"`
	HasIPTC     bool              `json:"has_iptc"`
	HasICC      bool              `json:"has_icc"`
	HasComment  bool              `json:"has_comment"`
	Tags        map[string]string `json:"tags,omitempty"`
	Leaks       []string          `json:"leaks,omitempty"`
}

// InspectMetadata inspects raw JPEG or PNG bytes for dimensions, DPI,
// EXIF orientation, and privacy-sensitive metadata segments.
func InspectMetadata(data []byte) MetadataReport {
	r := MetadataReport{
		SizeBytes: len(data),
		Tags:      map[string]string{},
	}
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xD8 {
		r.Format = "jpg"
		inspectJPEG(data, &r)
	} else if len(data) >= 8 && bytes.Equal(data[:8], pngSig) {
		r.Format = "png"
		inspectPNG(data, &r)
	} else if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		r.Format = "gif"
		if len(data) >= 10 {
			r.Width = int(binary.LittleEndian.Uint16(data[6:8]))
			r.Height = int(binary.LittleEndian.Uint16(data[8:10]))
		}
	} else if len(data) >= 26 && data[0] == 'B' && data[1] == 'M' {
		r.Format = "bmp"
		r.Width = int(int32(binary.LittleEndian.Uint32(data[18:22])))
		h := int(int32(binary.LittleEndian.Uint32(data[22:26])))
		if h < 0 {
			h = -h
		}
		r.Height = h
	} else {
		r.Format = "unknown"
	}

	if r.HasGPS {
		r.Leaks = append(r.Leaks, "GPS location coordinates")
	}
	if makeVal, ok := r.Tags["Make"]; ok && makeVal != "" {
		r.Leaks = append(r.Leaks, "Camera/device make: "+makeVal)
	}
	if model, ok := r.Tags["Model"]; ok && model != "" {
		r.Leaks = append(r.Leaks, "Camera/device model: "+model)
	}
	if sw, ok := r.Tags["Software"]; ok && sw != "" {
		r.Leaks = append(r.Leaks, "Software tag: "+sw)
	}
	if dt, ok := r.Tags["DateTime"]; ok && dt != "" {
		r.Leaks = append(r.Leaks, "Capture timestamp: "+dt)
	}
	if author, ok := r.Tags["Author"]; ok && author != "" {
		r.Leaks = append(r.Leaks, "Author tag: "+author)
	}
	if r.HasXMP {
		r.Leaks = append(r.Leaks, "XMP metadata block")
	}
	if r.HasIPTC {
		r.Leaks = append(r.Leaks, "IPTC metadata block")
	}
	if r.HasComment {
		r.Leaks = append(r.Leaks, "Embedded text/comment")
	}
	if r.HasEXIF && len(r.Leaks) == 0 {
		r.Leaks = append(r.Leaks, "EXIF metadata header")
	}
	if len(r.Tags) == 0 {
		r.Tags = nil
	}
	return r
}

func inspectJPEG(data []byte, r *MetadataReport) {
	i := 2
	for i+4 <= len(data) {
		if data[i] != 0xFF {
			i++
			continue
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			break
		}
		marker := data[i]
		i++
		if marker == 0xDA || marker == 0xD9 { // SOS or EOI
			break
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if i+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			break
		}
		payload := data[i+2 : i+segLen]
		switch {
		case marker == 0xE0 && len(payload) >= 12 && bytes.HasPrefix(payload, []byte("JFIF\x00")):
			units := payload[7]
			xd := int(binary.BigEndian.Uint16(payload[8:10]))
			if units == 1 && xd > 0 {
				r.DPI = xd
			} else if units == 2 && xd > 0 {
				r.DPI = int(math.Round(float64(xd) * 2.54))
			}
		case marker == 0xE1 && bytes.HasPrefix(payload, []byte("Exif\x00\x00")):
			r.HasEXIF = true
			parseTIFFEXIF(payload[6:], r)
		case marker == 0xE1 && bytes.HasPrefix(payload, []byte("http://ns.adobe.com/xap/")):
			r.HasXMP = true
		case marker == 0xED:
			r.HasIPTC = true
		case marker == 0xE2 && bytes.HasPrefix(payload, []byte("ICC_PROFILE\x00")):
			r.HasICC = true
		case marker == 0xFE:
			r.HasComment = true
		case (marker == 0xC0 || marker == 0xC1 || marker == 0xC2) && len(payload) >= 5:
			r.Height = int(binary.BigEndian.Uint16(payload[1:3]))
			r.Width = int(binary.BigEndian.Uint16(payload[3:5]))
		}
		i += segLen
	}
}

func parseTIFFEXIF(tiff []byte, r *MetadataReport) {
	if len(tiff) < 8 {
		return
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return
	}
	if bo.Uint16(tiff[2:4]) != 0x002A {
		return
	}
	ifdOff := int(bo.Uint32(tiff[4:8]))
	if ifdOff < 8 || ifdOff+2 > len(tiff) {
		return
	}
	numEntries := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	pos := ifdOff + 2
	for e := 0; e < numEntries && pos+12 <= len(tiff); e++ {
		tag := bo.Uint16(tiff[pos : pos+2])
		typ := bo.Uint16(tiff[pos+2 : pos+4])
		count := bo.Uint32(tiff[pos+4 : pos+8])
		valBytes := tiff[pos+8 : pos+12]
		pos += 12

		switch tag {
		case 0x0112: // Orientation
			if typ == 3 && count == 1 {
				r.Orientation = int(bo.Uint16(valBytes[:2]))
			}
		case 0x011A: // XResolution
			if typ == 5 && count == 1 {
				off := int(bo.Uint32(valBytes))
				if off+8 <= len(tiff) && r.DPI == 0 {
					num := bo.Uint32(tiff[off : off+4])
					den := bo.Uint32(tiff[off+4 : off+8])
					if den > 0 && num/den > 0 && num/den < 10000 {
						r.DPI = int(num / den)
					}
				}
			}
		case 0x8825: // GPSInfoIFDPointer
			r.HasGPS = true
		case 0x010F:
			if s := readTIFFASCII(tiff, bo, typ, count, valBytes); s != "" {
				r.Tags["Make"] = s
			}
		case 0x0110:
			if s := readTIFFASCII(tiff, bo, typ, count, valBytes); s != "" {
				r.Tags["Model"] = s
			}
		case 0x0131:
			if s := readTIFFASCII(tiff, bo, typ, count, valBytes); s != "" {
				r.Tags["Software"] = s
			}
		case 0x0132:
			if s := readTIFFASCII(tiff, bo, typ, count, valBytes); s != "" {
				r.Tags["DateTime"] = s
			}
		case 0x013B:
			if s := readTIFFASCII(tiff, bo, typ, count, valBytes); s != "" {
				r.Tags["Author"] = s
			}
		}
	}
}

func readTIFFASCII(tiff []byte, bo binary.ByteOrder, typ uint16, count uint32, valBytes []byte) string {
	if typ != 2 || count == 0 || count > 256 {
		return ""
	}
	var raw []byte
	if count <= 4 {
		raw = valBytes[:count]
	} else {
		off := int(bo.Uint32(valBytes))
		if off < 0 || off+int(count) > len(tiff) {
			return ""
		}
		raw = tiff[off : off+int(count)]
	}
	raw = bytes.TrimRight(raw, "\x00 ")
	return strings.TrimSpace(string(raw))
}

var pngSig = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

func inspectPNG(data []byte, r *MetadataReport) {
	i := 8
	for i+12 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[i : i+4]))
		typ := string(data[i+4 : i+8])
		if length < 0 || i+12+length > len(data) {
			break
		}
		payload := data[i+8 : i+8+length]
		switch typ {
		case "IHDR":
			if len(payload) >= 8 {
				r.Width = int(binary.BigEndian.Uint32(payload[0:4]))
				r.Height = int(binary.BigEndian.Uint32(payload[4:8]))
			}
		case "pHYs":
			if len(payload) >= 9 && payload[8] == 1 {
				ppmX := binary.BigEndian.Uint32(payload[0:4])
				if ppmX > 0 {
					r.DPI = int(math.Round(float64(ppmX) * 0.0254))
				}
			}
		case "eXIf":
			r.HasEXIF = true
			parseTIFFEXIF(payload, r)
		case "tEXt", "iTXt", "zTXt":
			r.HasComment = true
			if idx := bytes.IndexByte(payload, 0); idx > 0 {
				key := string(payload[:idx])
				if typ == "tEXt" && idx+1 < len(payload) {
					val := string(payload[idx+1:])
					if len(val) > 80 {
						val = val[:80] + "..."
					}
					if strings.EqualFold(key, "Author") || strings.EqualFold(key, "Software") || strings.EqualFold(key, "Comment") {
						r.Tags[key] = val
					}
				}
			}
		case "iCCP":
			r.HasICC = true
		case "tIME":
			r.HasComment = true
		}
		i += 12 + length
		if typ == "IEND" {
			break
		}
	}
}

// StripAndSetJPEGDPI removes APP1..APP15 (EXIF, GPS, XMP, IPTC, ICC) and COM segments
// from a JPEG byte stream and ensures an APP0 JFIF header exists with the requested DPI.
func StripAndSetJPEGDPI(data []byte, dpi int) ([]byte, error) {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, fmt.Errorf("not a valid JPEG stream")
	}
	if dpi <= 0 {
		dpi = 96
	}
	var out bytes.Buffer
	out.Write([]byte{0xFF, 0xD8})
	// Write clean JFIF APP0 header with exact DPI (units=1 => dots per inch).
	out.Write(buildJFIFSegment(dpi))

	i := 2
	for i < len(data) {
		if data[i] != 0xFF {
			return nil, fmt.Errorf("corrupt JPEG marker at offset %d", i)
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			break
		}
		marker := data[i]
		i++
		if marker == 0xDA { // Start of Scan: copy remainder verbatim
			out.Write([]byte{0xFF, marker})
			out.Write(data[i:])
			return out.Bytes(), nil
		}
		if marker == 0xD9 { // EOI
			out.Write([]byte{0xFF, marker})
			return out.Bytes(), nil
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			out.Write([]byte{0xFF, marker})
			continue
		}
		if i+2 > len(data) {
			return nil, fmt.Errorf("truncated JPEG segment at offset %d", i)
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			return nil, fmt.Errorf("invalid JPEG segment length %d", segLen)
		}
		// Drop old APP0..APP15 (0xE0..0xEF) and COM (0xFE) segments.
		if (marker >= 0xE0 && marker <= 0xEF) || marker == 0xFE {
			i += segLen
			continue
		}
		out.Write([]byte{0xFF, marker})
		out.Write(data[i : i+segLen])
		i += segLen
	}
	return out.Bytes(), nil
}

func buildJFIFSegment(dpi int) []byte {
	if dpi < 1 {
		dpi = 72
	}
	if dpi > 65535 {
		dpi = 65535
	}
	seg := make([]byte, 18)
	seg[0] = 0xFF
	seg[1] = 0xE0
	binary.BigEndian.PutUint16(seg[2:4], 16)
	copy(seg[4:9], "JFIF\x00")
	seg[9] = 1  // major version
	seg[10] = 2 // minor version
	seg[11] = 1 // density units: pixels per inch
	binary.BigEndian.PutUint16(seg[12:14], uint16(dpi))
	binary.BigEndian.PutUint16(seg[14:16], uint16(dpi))
	seg[16] = 0 // thumbnail width
	seg[17] = 0 // thumbnail height
	return seg
}

// PadJPEGToMinBytes inserts spec-compliant JPEG COM segments (0xFF 0xFE) and
// ISO/IEC 10918-1 0xFF fill bytes right after SOI/APP0 to hit minBytes to the
// exact single byte without altering pixel data.
func PadJPEGToMinBytes(data []byte, minBytes int) []byte {
	if len(data) >= minBytes || len(data) < 20 {
		return data
	}
	needed := minBytes - len(data)
	// Insert right after SOI (2 bytes) + optional APP0 (guaranteed before a 0xFF marker).
	insertAt := 2
	if len(data) > 4 && data[2] == 0xFF && data[3] == 0xE0 {
		segLen := int(binary.BigEndian.Uint16(data[4:6]))
		if 4+segLen < len(data) {
			insertAt = 4 + segLen
		}
	}
	var pad bytes.Buffer
	const maxPayload = 65530
	for needed >= 4 {
		// Split cleanly so remainder is never trapped at 1..3 unless final tiny tail.
		payload := needed - 4
		if payload > maxPayload {
			payload = maxPayload
		}
		pad.Write([]byte{0xFF, 0xFE})
		lenBuf := make([]byte, 2)
		binary.BigEndian.PutUint16(lenBuf, uint16(payload+2))
		pad.Write(lenBuf)
		pad.Write(bytes.Repeat([]byte{' '}, payload))
		needed -= payload + 4
	}
	// Per JPEG spec B.1.1.2, any number of 0xFF fill bytes before a marker is valid.
	if needed > 0 && insertAt < len(data) && data[insertAt] == 0xFF {
		pad.Write(bytes.Repeat([]byte{0xFF}, needed))
	}
	out := make([]byte, 0, len(data)+pad.Len())
	out = append(out, data[:insertAt]...)
	out = append(out, pad.Bytes()...)
	out = append(out, data[insertAt:]...)
	return out
}

// StripAndSetPNGDPI removes metadata chunks (eXIf, tEXt, iTXt, zTXt, tIME, iCCP)
// and inserts an exact pHYs DPI chunk right after IHDR.
func StripAndSetPNGDPI(data []byte, dpi int) ([]byte, error) {
	if len(data) < 8 || !bytes.Equal(data[:8], pngSig) {
		return nil, fmt.Errorf("not a valid PNG stream")
	}
	var out bytes.Buffer
	out.Write(pngSig)
	i := 8
	wrotePHYs := false
	for i+12 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[i : i+4]))
		typ := string(data[i+4 : i+8])
		if length < 0 || i+12+length > len(data) {
			return nil, fmt.Errorf("corrupt PNG chunk %q", typ)
		}
		switch typ {
		case "eXIf", "tEXt", "iTXt", "zTXt", "tIME", "iCCP", "pHYs":
			// Strip privacy-leaking chunks and replace pHYs.
		default:
			out.Write(data[i : i+12+length])
		}
		if typ == "IHDR" && dpi > 0 && !wrotePHYs {
			writePNGPHYs(&out, dpi)
			wrotePHYs = true
		}
		i += 12 + length
		if typ == "IEND" {
			break
		}
	}
	return out.Bytes(), nil
}

func writePNGPHYs(out *bytes.Buffer, dpi int) {
	ppm := uint32(math.Round(float64(dpi) / 0.0254))
	payload := make([]byte, 9)
	binary.BigEndian.PutUint32(payload[0:4], ppm)
	binary.BigEndian.PutUint32(payload[4:8], ppm)
	payload[8] = 1 // meter unit
	writePNGChunk(out, "pHYs", payload)
}

func writePNGChunk(out *bytes.Buffer, typ string, payload []byte) {
	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, uint32(len(payload)))
	out.Write(lenBuf)
	out.WriteString(typ)
	out.Write(payload)
	h := crc32.NewIEEE()
	_, _ = h.Write([]byte(typ))
	_, _ = h.Write(payload)
	crcBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(crcBuf, h.Sum32())
	out.Write(crcBuf)
}

// PadPNGToMinBytes inserts an inert tEXt padding chunk before IEND when a
// portal enforces a minimum file size on PNG uploads.
func PadPNGToMinBytes(data []byte, minBytes int) []byte {
	if len(data) >= minBytes || len(data) < 20 {
		return data
	}
	// IEND chunk is always the last 12 bytes.
	iendPos := len(data) - 12
	if string(data[iendPos+4:iendPos+8]) != "IEND" {
		return data
	}
	needed := minBytes - len(data)
	const overhead = 12 + 4 // chunk framing + "pad\x00"
	payloadLen := needed - overhead
	if payloadLen < 0 {
		payloadLen = 0
	}
	var chunk bytes.Buffer
	payload := make([]byte, 4+payloadLen)
	copy(payload[:4], "pad\x00")
	for i := 4; i < len(payload); i++ {
		payload[i] = ' '
	}
	writePNGChunk(&chunk, "tEXt", payload)
	out := make([]byte, 0, len(data)+chunk.Len())
	out = append(out, data[:iendPos]...)
	out = append(out, chunk.Bytes()...)
	out = append(out, data[iendPos:]...)
	return out
}
