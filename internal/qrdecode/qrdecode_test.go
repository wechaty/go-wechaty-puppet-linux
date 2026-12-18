package qrdecode

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"testing"

	"github.com/skip2/go-qrcode"
)

func TestDecodeWeChatQRVariants(t *testing.T) {
	urls := []string{
		"http://weixin.qq.com/x/4Z1234567890abcdef12",
		"https://login.weixin.qq.com/l/test-uuid-12345",
		"HTTP://WEIXIN.QQ.COM/X/12345",
		"12345678901234567890",
	}
	levels := []qrcode.RecoveryLevel{
		qrcode.Low,
		qrcode.Medium,
		qrcode.High,
		qrcode.Highest,
	}
	for _, url := range urls {
		for _, lvl := range levels {
			pngBytes, err := qrcode.Encode(url, lvl, 256)
			if err != nil {
				t.Fatalf("Encode(%q, %v): %v", url, lvl, err)
			}
			got, err := Decode(pngBytes)
			if err != nil || got != url {
				t.Fatalf("Decode(%q, %v) = (%q, %v)", url, lvl, got, err)
			}
		}
	}
}

func TestDecodeVersions1Through10(t *testing.T) {
	lengths := []int{10, 24, 42, 62, 84, 106, 120, 150, 180, 210}
	for _, n := range lengths {
		payload := strings.Repeat("a", n)
		pngBytes, err := qrcode.Encode(payload, qrcode.Medium, 320)
		if err != nil {
			t.Fatalf("Encode(len=%d): %v", n, err)
		}
		got, err := Decode(pngBytes)
		if err != nil || got != payload {
			t.Fatalf("Decode(len=%d) = (%q, %v)", n, got, err)
		}
	}
}

func TestDecodeBorderlessTransparentAndScaled(t *testing.T) {
	const target = "http://weixin.qq.com/x/Q8a7B9cDeFgHiJkL"

	q, err := qrcode.New(target, qrcode.Medium)
	if err != nil {
		t.Fatal(err)
	}
	q.DisableBorder = true
	q.ForegroundColor = color.RGBA{R: 25, G: 35, B: 45, A: 255}
	q.BackgroundColor = color.Transparent

	for _, size := range []int{210, 280, 301} {
		raw, err := q.PNG(size)
		if err != nil {
			t.Fatalf("q.PNG(%d): %v", size, err)
		}
		got, err := Decode(raw)
		if err != nil || got != target {
			t.Fatalf("Decode(borderless transparent size=%d) = (%q, %v)", size, got, err)
		}
	}

	// Non-integer bilinear resample to 277x277.
	img := q.Image(220)
	scaled := scaleBilinear(img, 277, 277)
	var buf bytes.Buffer
	if err := png.Encode(&buf, scaled); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(buf.Bytes())
	if err != nil || got != target {
		t.Fatalf("Decode(bilinear 277x277) = (%q, %v)", got, err)
	}
}

func TestDecodeWithCenterLogoOcclusion(t *testing.T) {
	const target = "https://login.weixin.qq.com/x/logo-occlusion-recovery"
	raw, err := qrcode.Encode(target, qrcode.High, 300)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)

	// Draw a solid logo square over the center covering ~10% of the symbol.
	cx, cy := rgba.Bounds().Dx()/2, rgba.Bounds().Dy()/2
	for y := cy - 18; y <= cy+18; y++ {
		for x := cx - 18; x <= cx+18; x++ {
			rgba.Set(x, y, color.RGBA{R: 7, G: 193, B: 96, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		t.Fatal(err)
	}

	got, err := Decode(buf.Bytes())
	if err != nil || got != target {
		t.Fatalf("Decode(with center logo) = (%q, %v)", got, err)
	}
}

func TestDecodeWithAntiAliasedEdgesAndGrayFrame(t *testing.T) {
	const target = "http://weixin.qq.com/x/4Z1234567890abcdef12"
	q, err := qrcode.New(target, qrcode.Low)
	if err != nil {
		t.Fatal(err)
	}
	bits := q.Bitmap()
	mod := 8
	pad := 16
	size := len(bits)*mod + pad*2
	rgba := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(rgba, rgba.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)

	// Draw dark modules while softening only dark-to-light top and left 1px
	// transitions to simulate real anti-aliasing (preserving solid multi-module
	// finder interiors while exposing any top-left edge sampling bug).
	for r := range bits {
		for c := range bits[r] {
			if !bits[r][c] {
				continue
			}
			leftLight := c == 0 || !bits[r][c-1]
			topLight := r == 0 || !bits[r-1][c]
			x0, y0 := pad+c*mod, pad+r*mod
			for dy := 0; dy < mod; dy++ {
				for dx := 0; dx < mod; dx++ {
					clr := color.RGBA{R: 0, G: 0, B: 0, A: 255}
					if (leftLight && dx == 0) || (topLight && dy == 0) {
						clr = color.RGBA{R: 185, G: 185, B: 185, A: 255}
					}
					rgba.SetRGBA(x0+dx, y0+dy, clr)
				}
			}
		}
	}

	// Add a dark-gray outer border frame so tight-bounds fallback cannot succeed.
	frame := color.RGBA{R: 40, G: 40, B: 40, A: 255}
	for x := 0; x < size; x++ {
		for i := 0; i < 4; i++ {
			rgba.SetRGBA(x, i, frame)
			rgba.SetRGBA(x, size-1-i, frame)
		}
	}
	for y := 0; y < size; y++ {
		for i := 0; i < 4; i++ {
			rgba.SetRGBA(i, y, frame)
			rgba.SetRGBA(size-1-i, y, frame)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(buf.Bytes())
	if err != nil || got != target {
		t.Fatalf("Decode(anti-aliased + gray frame) = (%q, %v)", got, err)
	}
}

func TestDecodeWithRoundedFinderCorners(t *testing.T) {
	const target = "http://weixin.qq.com/x/roundedFinder987654"
	q, err := qrcode.New(target, qrcode.Medium)
	if err != nil {
		t.Fatal(err)
	}
	bits := q.Bitmap()
	n := len(bits)
	mod := 8
	pad := 16
	size := n*mod + pad*2
	rgba := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(rgba, rgba.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)

	for r := range bits {
		for c := range bits[r] {
			if !bits[r][c] {
				continue
			}
			x0, y0 := pad+c*mod, pad+r*mod
			draw.Draw(rgba, image.Rect(x0, y0, x0+mod, y0+mod), image.NewUniform(color.Black), image.Point{}, draw.Src)
		}
	}

	// Carve large white corners into all three 7x7 finder outer rings (with
	// margin modules around the QR so q.Bitmap border=4 leaves finders at [4..10]).
	const borderMods = 4
	finders := [][2]int{
		{borderMods, borderMods},
		{borderMods, n - borderMods - 7},
		{n - borderMods - 7, borderMods},
	}
	for _, f := range finders {
		fx0 := pad + f[1]*mod
		fy0 := pad + f[0]*mod
		fx1 := pad + (f[1]+7)*mod
		fy1 := pad + (f[0]+7)*mod
		cut := mod*2 - 1
		for dy := 0; dy < cut; dy++ {
			for dx := 0; dx < cut-dy; dx++ {
				rgba.SetRGBA(fx0+dx, fy0+dy, color.RGBA{255, 255, 255, 255})
				rgba.SetRGBA(fx1-1-dx, fy0+dy, color.RGBA{255, 255, 255, 255})
				rgba.SetRGBA(fx0+dx, fy1-1-dy, color.RGBA{255, 255, 255, 255})
				rgba.SetRGBA(fx1-1-dx, fy1-1-dy, color.RGBA{255, 255, 255, 255})
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(buf.Bytes())
	if err != nil || got != target {
		t.Fatalf("Decode(rounded finder corners) = (%q, %v)", got, err)
	}
}

func TestDecodeRejectsNonQRWithoutPanic(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 3), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(buf.Bytes()); err == nil {
		t.Fatal("expected error decoding non-QR image")
	}
	if _, err := Decode([]byte("not an image")); err == nil {
		t.Fatal("expected error decoding non-image bytes")
	}
}

func scaleBilinear(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy := float64(y)*float64(sb.Dy()-1)/float64(dstH-1) + float64(sb.Min.Y)
		y0 := int(sy)
		y1 := y0 + 1
		if y1 >= sb.Max.Y {
			y1 = sb.Max.Y - 1
		}
		fy := sy - float64(y0)
		for x := 0; x < dstW; x++ {
			sx := float64(x)*float64(sb.Dx()-1)/float64(dstW-1) + float64(sb.Min.X)
			x0 := int(sx)
			x1 := x0 + 1
			if x1 >= sb.Max.X {
				x1 = sb.Max.X - 1
			}
			fx := sx - float64(x0)

			c00 := color.RGBAModel.Convert(src.At(x0, y0)).(color.RGBA)
			c10 := color.RGBAModel.Convert(src.At(x1, y0)).(color.RGBA)
			c01 := color.RGBAModel.Convert(src.At(x0, y1)).(color.RGBA)
			c11 := color.RGBAModel.Convert(src.At(x1, y1)).(color.RGBA)

			interp := func(a, b, c, d uint8) uint8 {
				top := float64(a)*(1-fx) + float64(b)*fx
				bot := float64(c)*(1-fx) + float64(d)*fx
				return uint8(top*(1-fy) + bot*fy)
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: interp(c00.R, c10.R, c01.R, c11.R),
				G: interp(c00.G, c10.G, c01.G, c11.G),
				B: interp(c00.B, c10.B, c01.B, c11.B),
				A: interp(c00.A, c10.A, c01.A, c11.A),
			})
		}
	}
	return dst
}
