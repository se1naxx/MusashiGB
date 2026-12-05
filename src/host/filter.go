package main

// Software video filters. Platform independent so they can be tested anywhere.

const (
	FilterNearest = iota
	FilterSmooth
	FilterScanline
	FilterLCD
	FilterScale2x
	FilterCount
)

var filterNames = []string{
	"なし（くっきりドット）",
	"スムーズ（バイリニア）",
	"スキャンライン（ブラウン管風）",
	"LCDグリッド（実機液晶風）",
	"Scale2x（ドット絵補間）",
}

type Image struct {
	W, H int
	Pix  []uint32
}

func scaleColor(c uint32, num uint32) uint32 {
	r := ((c >> 16) & 0xFF) * num >> 8
	g := ((c >> 8) & 0xFF) * num >> 8
	b := (c & 0xFF) * num >> 8
	return r<<16 | g<<8 | b
}

// blend is the exact per-channel average (equal inputs give the input back unchanged).
func blend(a, b uint32) uint32 {
	r := (((a >> 16) & 0xFF) + ((b >> 16) & 0xFF)) >> 1
	g := (((a >> 8) & 0xFF) + ((b >> 8) & 0xFF)) >> 1
	bl := ((a & 0xFF) + (b & 0xFF)) >> 1
	return r<<16 | g<<8 | bl
}

// blendToward averages a and b, rounding toward a, so repeated blending converges exactly to a
// (no faint leftovers of earlier screens).
func blendToward(a, b uint32) uint32 {
	var out uint32
	for sh := uint(0); sh <= 16; sh += 8 {
		x, y := (a>>sh)&0xFF, (b>>sh)&0xFF
		v := (x + y) >> 1
		if x > y {
			v = (x + y + 1) >> 1
		}
		out |= v << sh
	}
	return out
}

func ensure(img *Image, w, h int) {
	if img.W != w || img.H != h || len(img.Pix) != w*h {
		img.W, img.H = w, h
		img.Pix = make([]uint32, w*h)
	}
}

// scanline: each source pixel becomes a k*k block, the last row of each block is darkened.
func filterScanline(src *Image, dst *Image, k int) {
	ensure(dst, src.W*k, src.H*k)
	dark := k / 3
	if dark < 1 {
		dark = 1
	}
	for y := 0; y < src.H; y++ {
		for sy := 0; sy < k; sy++ {
			row := dst.Pix[(y*k+sy)*dst.W:]
			factor := uint32(256)
			if sy >= k-dark {
				factor = 120
			}
			for x := 0; x < src.W; x++ {
				c := src.Pix[y*src.W+x]
				if factor != 256 {
					c = scaleColor(c, factor)
				}
				for sx := 0; sx < k; sx++ {
					row[x*k+sx] = c
				}
			}
		}
	}
}

// lcd: k*k blocks with a thin darker grid line on the right and bottom, like the DMG's LCD matrix.
func filterLCD(src *Image, dst *Image, k int) {
	ensure(dst, src.W*k, src.H*k)
	for y := 0; y < src.H; y++ {
		for sy := 0; sy < k; sy++ {
			row := dst.Pix[(y*k+sy)*dst.W:]
			edgeY := sy == k-1
			for x := 0; x < src.W; x++ {
				c := src.Pix[y*src.W+x]
				g1 := scaleColor(c, 205)
				for sx := 0; sx < k; sx++ {
					if edgeY || sx == k-1 {
						row[x*k+sx] = g1
					} else {
						row[x*k+sx] = c
					}
				}
			}
		}
	}
}

// bilinear upscale by k.
func filterSmooth(src *Image, dst *Image, k int) {
	ensure(dst, src.W*k, src.H*k)
	w, h := src.W, src.H
	for y := 0; y < dst.H; y++ {
		fy := (float32(y)+0.5)/float32(k) - 0.5
		if fy < 0 {
			fy = 0
		}
		y0 := int(fy)
		y1 := y0 + 1
		if y1 >= h {
			y1 = h - 1
		}
		wy := uint32((fy - float32(y0)) * 256)
		for x := 0; x < dst.W; x++ {
			fx := (float32(x)+0.5)/float32(k) - 0.5
			if fx < 0 {
				fx = 0
			}
			x0 := int(fx)
			x1 := x0 + 1
			if x1 >= w {
				x1 = w - 1
			}
			wx := uint32((fx - float32(x0)) * 256)
			a := src.Pix[y0*w+x0]
			b := src.Pix[y0*w+x1]
			c := src.Pix[y1*w+x0]
			d := src.Pix[y1*w+x1]
			var out uint32
			for sh := uint(0); sh <= 16; sh += 8 {
				ca := (a >> sh) & 0xFF
				cb := (b >> sh) & 0xFF
				cc := (c >> sh) & 0xFF
				cd := (d >> sh) & 0xFF
				top := ca*(256-wx) + cb*wx
				bot := cc*(256-wx) + cd*wx
				v := (top*(256-wy) + bot*wy) >> 16
				out |= v << sh
			}
			dst.Pix[y*dst.W+x] = out
		}
	}
}

// Scale2x / EPX.
func filterScale2x(src *Image, dst *Image) {
	ensure(dst, src.W*2, src.H*2)
	w, h := src.W, src.H
	at := func(x, y int) uint32 {
		if x < 0 {
			x = 0
		}
		if y < 0 {
			y = 0
		}
		if x >= w {
			x = w - 1
		}
		if y >= h {
			y = h - 1
		}
		return src.Pix[y*w+x]
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			E := at(x, y)
			B := at(x, y-1)
			D := at(x-1, y)
			F := at(x+1, y)
			H := at(x, y+1)
			e0, e1, e2, e3 := E, E, E, E
			if B != H && D != F {
				if D == B {
					e0 = D
				}
				if B == F {
					e1 = F
				}
				if D == H {
					e2 = D
				}
				if H == F {
					e3 = F
				}
			}
			o := (y*2)*dst.W + x*2
			dst.Pix[o] = e0
			dst.Pix[o+1] = e1
			dst.Pix[o+dst.W] = e2
			dst.Pix[o+dst.W+1] = e3
		}
	}
}

// applyFilter returns the image to blit and whether the final stretch should be smoothed.
func applyFilter(filter int, src *Image, dst *Image, destH int) (*Image, bool) {
	k := destH / src.H
	exact := destH%src.H == 0
	if !exact {
		k++
	}
	if k < 2 {
		k = 2
	}
	if k > 8 {
		k = 8
	}
	switch filter {
	case FilterSmooth:
		if k > 4 {
			k = 4
		}
		filterSmooth(src, dst, k)
		return dst, true
	case FilterScanline:
		filterScanline(src, dst, k)
		return dst, !exact
	case FilterLCD:
		filterLCD(src, dst, k)
		return dst, !exact
	case FilterScale2x:
		filterScale2x(src, dst)
		return dst, false
	}
	return src, false
}
