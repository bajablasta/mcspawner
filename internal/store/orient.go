package store

import (
	"bytes"
	"encoding/binary"
	"image"
)

// orientation is how a JPEG says it should be turned to be the right way up,
// from 1 to 8. Phones store photos as the camera saw them and add this. It's 1,
// for no turning, if the file doesn't say.
func orientation(jpg []byte) int {
	if !bytes.HasPrefix(jpg, []byte{0xff, 0xd8}) {
		return 1
	}
	// Segments follow one another until the picture itself starts.
	for at := 2; at+4 <= len(jpg) && jpg[at] == 0xff && jpg[at+1] != 0xda; {
		end := at + 2 + int(binary.BigEndian.Uint16(jpg[at+2:]))
		if end < at+4 || end > len(jpg) {
			break
		}
		if exif, ok := bytes.CutPrefix(jpg[at+4:end], []byte("Exif\x00\x00")); ok && jpg[at+1] == 0xe1 {
			return exifOrientation(exif)
		}
		at = end
	}
	return 1
}

// exifOrientation reads tag 0x0112 from the first directory of Exif data.
func exifOrientation(tiff []byte) int {
	var order binary.ByteOrder = binary.BigEndian
	if bytes.HasPrefix(tiff, []byte("II")) {
		order = binary.LittleEndian
	}
	if len(tiff) < 8 {
		return 1
	}
	dir := int(order.Uint32(tiff[4:]))
	if dir < 8 || dir > len(tiff)-2 {
		return 1
	}
	for i := range int(order.Uint16(tiff[dir:])) {
		entry := dir + 2 + 12*i
		if entry+12 > len(tiff) {
			break
		}
		if order.Uint16(tiff[entry:]) == 0x0112 {
			if v := int(order.Uint16(tiff[entry+8:])); v >= 1 && v <= 8 {
				return v
			}
			break
		}
	}
	return 1
}

// turn puts a square picture the right way up, given its orientation.
func turn(img *image.NRGBA, orientation int) *image.NRGBA {
	out := image.NewNRGBA(img.Bounds())
	last := img.Bounds().Dx() - 1
	for y := range last + 1 {
		for x := range last + 1 {
			from := image.Pt(x, y)
			switch orientation {
			case 2: // mirrored
				from = image.Pt(last-x, y)
			case 3: // upside down
				from = image.Pt(last-x, last-y)
			case 4:
				from = image.Pt(x, last-y)
			case 5:
				from = image.Pt(y, x)
			case 6: // needs a quarter turn clockwise
				from = image.Pt(y, last-x)
			case 7:
				from = image.Pt(last-y, last-x)
			case 8: // needs a quarter turn the other way
				from = image.Pt(last-y, x)
			}
			out.SetNRGBA(x, y, img.NRGBAAt(from.X, from.Y))
		}
	}
	return out
}
