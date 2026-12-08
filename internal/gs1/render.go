package gs1

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/code128"
	"github.com/boombuler/barcode/qr"
)

// QRPNG draws a QR code of the text (a Digital Link URI) as a PNG of
// size×size pixels with its quiet zone of 4 modules, error correction M as
// GS1 recommends.
func QRPNG(text string, size int) ([]byte, error) {
	code, err := qr.Encode(text, qr.M, qr.Auto)
	if err != nil {
		return nil, err
	}
	return quiet(code, size, size, 4)
}

// GS1128PNG draws the elements as a GS1-128 barcode (Code 128 that starts
// with FNC1), width×height pixels. Code 128 holds at most 48 data
// characters.
func GS1128PNG(els []Element, width, height int) ([]byte, error) {
	if err := Check(els); err != nil {
		return nil, err
	}
	data := ElementString(els, code128.FNC1)
	if len([]rune(data)) > 48 {
		return nil, errors.New("GS1-128: more than 48 characters, use the QR code")
	}
	code, err := code128.Encode(string(code128.FNC1) + data)
	if err != nil {
		return nil, err
	}
	return quiet(code, width, height, 10)
}

// quiet draws the symbol on a white w×h image (larger if needed) with
// whole pixels per module and at least margin modules of white on each
// side (the quiet zone a scanner needs: 4 for QR, 10 for GS1-128).
func quiet(code barcode.Barcode, w, h, margin int) ([]byte, error) {
	b := code.Bounds()
	twoD := b.Dy() > 1
	cols := b.Dx() + 2*margin
	px := w / cols
	if px < 1 {
		px = 1
	}
	if twoD {
		if rows := b.Dy() + 2*margin; h/rows < px {
			px = max(1, h/rows)
		}
	}
	if w < cols*px {
		w = cols * px
	}
	if twoD && h < (b.Dy()+2*margin)*px {
		h = (b.Dy() + 2*margin) * px
	}
	img := image.NewGray(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	x0 := (w - b.Dx()*px) / 2
	y0, barH := (h-b.Dy()*px)/2, px
	if !twoD {
		y0, barH = 0, h
	}
	for x := 0; x < b.Dx(); x++ {
		for y := 0; y < b.Dy(); y++ {
			if isDark(code.At(b.Min.X+x, b.Min.Y+y)) {
				draw.Draw(img, image.Rect(x0+x*px, y0+y*barH, x0+(x+1)*px, y0+(y+1)*barH), image.Black, image.Point{}, draw.Src)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func isDark(c color.Color) bool {
	r, g, bl, _ := c.RGBA()
	return r+g+bl < 3*0x8000
}

// DataURL wraps a PNG as a data: URL an <img> shows.
func DataURL(pngBytes []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
}
