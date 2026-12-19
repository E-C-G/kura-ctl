package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg" // logo en JPEG
	_ "image/png"  // logo en PNG
)

// MaxImageSide : côté maximal accepté d'une image, en pixels (un logo n'en demande pas
// plus, et l'image décodée reste petite en mémoire).
const MaxImageSide = 2000

// Image : image prête à poser dans un PDF, décodée par la bibliothèque standard de Go
// (PNG ou JPEG) puis réécrite en pixels compressés (FlateDecode). La transparence
// est aplatie sur fond blanc. Le résultat ne dépend que de l'image : deux PDF faits
// avec le même logo ont les mêmes octets.
type Image struct {
	Width, Height int
	colorSpace    string // DeviceRGB ou DeviceGray
	data          []byte
}

// Decode lit une image PNG ou JPEG.
func Decode(b []byte) (*Image, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("image illisible : PNG ou JPEG attendu")
	}
	if format != "png" && format != "jpeg" {
		return nil, fmt.Errorf("image %s refusée : PNG ou JPEG attendu", format)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxImageSide || cfg.Height > MaxImageSide {
		return nil, fmt.Errorf("image de %d × %d pixels : %d pixels de côté au plus", cfg.Width, cfg.Height, MaxImageSide)
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("image illisible : " + err.Error())
	}
	r := src.Bounds()
	gray := true
	px := make([]byte, 0, r.Dx()*r.Dy()*3)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			// Fond blanc sous la transparence.
			mix := func(v uint8) byte { return byte((uint32(v)*uint32(c.A) + 255*(255-uint32(c.A)) + 127) / 255) }
			rr, gg, bb := mix(c.R), mix(c.G), mix(c.B)
			if rr != gg || gg != bb {
				gray = false
			}
			px = append(px, rr, gg, bb)
		}
	}
	cs := "DeviceRGB"
	if gray {
		cs = "DeviceGray"
		g := make([]byte, len(px)/3)
		for i := range g {
			g[i] = px[3*i]
		}
		px = g
	}
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	zw.Write(px)
	zw.Close()
	return &Image{Width: r.Dx(), Height: r.Dy(), colorSpace: cs, data: z.Bytes()}, nil
}
