package otpimport

import (
	"errors"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

const maxPixels = 60 << 20 // more than any phone's photo

var (
	ErrImage = errors.New("this file is not a PNG or JPEG picture")
	ErrNoQR  = errors.New("no QR code could be read in this picture. Take a sharper or closer one, or leave out --image and type the setup key instead")
)

// ReadQR returns the text of the QR code in a picture.
func ReadQR(f io.ReadSeeker) (string, error) {
	size, _, err := image.DecodeConfig(f)
	if err != nil {
		return "", ErrImage
	}
	if size.Width <= 0 || size.Height <= 0 || size.Width > maxPixels/size.Height {
		return "", errors.New("this picture is too large. Cut it down to the QR code")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return "", ErrImage
	}
	full := gray(img)
	hints := map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_TRY_HARDER: true}
	for _, invert := range []bool{false, true} { // white on black: dark mode
		if invert {
			for i, v := range full.Pix {
				full.Pix[i] = 255 - v
			}
		}
		for _, by := range []int{1, 2, 4} { // a photo has too much noise at full size
			src := gozxing.NewLuminanceSourceFromImage(shrink(full, by))
			for _, b := range []gozxing.Binarizer{gozxing.NewHybridBinarizer(src), gozxing.NewGlobalHistgramBinarizer(src)} {
				if text := decode(b, hints); text != "" {
					return text, nil
				}
			}
		}
	}
	return "", ErrNoQR
}

func decode(b gozxing.Binarizer, hints map[gozxing.DecodeHintType]any) (text string) {
	defer func() { recover() }() // the reader works on whatever a file holds
	m, err := gozxing.NewBinaryBitmap(b)
	if err != nil {
		return ""
	}
	r, err := qrcode.NewQRCodeReader().Decode(m, hints)
	if err != nil {
		return ""
	}
	return r.GetText()
}

// gray draws the picture on white, for screenshots with transparency.
func gray(img image.Image) *image.Gray {
	b := img.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			l := (299*r + 587*g + 114*bl) / 1000
			out.Pix[y*out.Stride+x] = uint8((l + 0xffff - a) >> 8)
		}
	}
	return out
}

func shrink(src *image.Gray, by int) *image.Gray {
	if by == 1 {
		return src
	}
	w, h := src.Rect.Dx()/by, src.Rect.Dy()/by
	out := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			sum := 0
			for dy := range by {
				for dx := range by {
					sum += int(src.Pix[(y*by+dy)*src.Stride+x*by+dx])
				}
			}
			out.SetGray(x, y, color.Gray{Y: uint8(sum / (by * by))})
		}
	}
	return out
}
