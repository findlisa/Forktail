//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

type vec2 struct{ x, y float64 }

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

type rgba struct{ r, g, b, a float64 }

func hexColor(r, g, b, a float64) rgba {
	return rgba{r / 255.0, g / 255.0, b / 255.0, a}
}

func lerpColor(c1, c2 rgba, t float64) rgba {
	t = clamp01(t)
	return rgba{
		lerp(c1.r, c2.r, t),
		lerp(c1.g, c2.g, t),
		lerp(c1.b, c2.b, t),
		lerp(c1.a, c2.a, t),
	}
}

func over(dst, src rgba) rgba {
	outA := src.a + dst.a*(1-src.a)
	if outA <= 1e-6 {
		return rgba{}
	}
	return rgba{
		r: (src.r*src.a + dst.r*dst.a*(1-src.a)) / outA,
		g: (src.g*src.a + dst.g*dst.a*(1-src.a)) / outA,
		b: (src.b*src.a + dst.b*dst.a*(1-src.a)) / outA,
		a: outA,
	}
}

func linGradT(x, y, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	denom := dx*dx + dy*dy
	if denom == 0 {
		return 0
	}
	return clamp01(((x-x1)*dx + (y-y1)*dy) / denom)
}

func roundedRectSDF(x, y, cx, cy, halfW, halfH, rx float64) float64 {
	qx := math.Abs(x-cx) - (halfW - rx)
	qy := math.Abs(y-cy) - (halfH - rx)
	outside := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	inside := math.Min(math.Max(qx, qy), 0)
	return outside + inside - rx
}

func pointInPolygon(x, y float64, pts []vec2) bool {
	inside := false
	j := len(pts) - 1
	for i := 0; i < len(pts); i++ {
		xi, yi := pts[i].x, pts[i].y
		xj, yj := pts[j].x, pts[j].y
		if ((yi > y) != (yj > y)) && (x < (xj-xi)*(y-yi)/(yj-yi+1e-12)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

// Star beacon polygon from Proposal A SVG (viewBox 0..108)
var starPoly = []vec2{
	{62.5, 44.5},
	{65.1, 51.4},
	{72.0, 54.0},
	{65.1, 56.6},
	{62.5, 63.5},
	{59.9, 56.6},
	{53.0, 54.0},
	{59.9, 51.4},
}

func sampleProposalA(u, v float64, size int) rgba {
	// Optical-size pixel snapping: avoid half-pixel outer edge blur at small tray/taskbar sizes.
	var margin float64
	switch {
	case size <= 32:
		margin = 0.0
	case size <= 64:
		margin = 108.0 / float64(size) // exact 1 physical pixel inset
	default:
		margin = 2.5
	}
	half := 54.0 - margin
	rx := half * 2.0 * 0.23

	// 1. Sculpted Obsidian Squircle Container
	sdf := roundedRectSDF(u, v, 54, 54, half, half, rx)
	if sdf > 0 {
		return rgba{}
	}

	// Deep high-contrast obsidian gradient so the white mark pops sharply on both light and dark taskbars.
	bgT := clamp01((v - margin) / (2 * half))
	var c rgba
	cTop := hexColor(0x1E, 0x22, 0x2C, 1)
	cMid := hexColor(0x11, 0x13, 0x19, 1)
	cBot := hexColor(0x08, 0x09, 0x0D, 1)
	if bgT <= 0.52 {
		c = lerpColor(cTop, cMid, bgT/0.52)
	} else {
		c = lerpColor(cMid, cBot, (bgT-0.52)/0.48)
	}

	// Subtle top-center indigo ambient sheen (restrained at small sizes for crisp contrast)
	glowStrength := 0.20
	if size <= 32 {
		glowStrength = 0.14
	}
	glowDist := math.Hypot(u-54.0, v-(margin+half*0.26)) / (half * 1.42)
	if glowDist < 1 {
		ga := glowStrength * (1 - glowDist) * (1 - glowDist)
		c = over(c, hexColor(110, 149, 255, ga))
	}

	// Crisp 1-physical-pixel specular rim stroke (omitted at <=24px so outer edge stays razor-sharp)
	if size >= 32 {
		pxUnit := 108.0 / float64(size)
		rimHalf := half - pxUnit*0.5
		rimRx := math.Max(1, rx-pxUnit*0.5)
		rimSdf := roundedRectSDF(u, v, 54, 54, rimHalf, rimHalf, rimRx)
		if math.Abs(rimSdf) <= pxUnit*0.55 {
			rt := clamp01((v - margin) / (2 * half))
			rimA := 0.05
			if rt <= 0.45 {
				rimA = lerp(0.24, 0.05, rt/0.45)
			}
			c = over(c, rgba{1, 1, 1, rimA})
		}
	}

	// 2. Outer Sculpted Crescent C — optically tuned stroke weight & contrast by target pixel size
	rIn, rOut := 17.5, 30.5
	arc1 := hexColor(0xFF, 0xFF, 0xFF, 1)
	arc2 := hexColor(0xE8, 0xED, 0xF7, 1)
	arc3 := hexColor(0xB6, 0xC1, 0xD6, 1)
	switch {
	case size <= 24:
		rIn, rOut = 16.5, 34.5
		arc2 = hexColor(0xF5, 0xF7, 0xFC, 1)
		arc3 = hexColor(0xDE, 0xE5, 0xF4, 1)
	case size <= 48:
		rIn, rOut = 17.0, 32.5
		arc2 = hexColor(0xF1, 0xF4, 0xFA, 1)
		arc3 = hexColor(0xD2, 0xDB, 0xEC, 1)
	case size <= 64:
		rIn, rOut = 17.2, 31.5
		arc2 = hexColor(0xEE, 0xF2, 0xFA, 1)
		arc3 = hexColor(0xC8, 0xD2, 0xE6, 1)
	}

	dx, dy := u-54.0, v-54.0
	r := math.Hypot(dx, dy)
	ang := math.Atan2(dy, dx)
	const openAngle = math.Pi / 4.0 // 45 deg exact
	if r >= rIn && r <= rOut && math.Abs(ang) >= openAngle {
		at := linGradT(u, v, 22, 18, 88, 96)
		var ac rgba
		if at <= 0.55 {
			ac = lerpColor(arc1, arc2, at/0.55)
		} else {
			ac = lerpColor(arc2, arc3, (at-0.55)/0.45)
		}
		c = over(c, ac)
	}

	// 3. Precision Inner Harbor Echo Arc — only at large sizes (>=96px) so small icons stay crystal clear
	if size >= 96 {
		if math.Abs(r-12.5) <= 0.8 && dx <= 0 && dy <= 0 {
			c = over(c, rgba{1, 1, 1, 0.22})
		} else if math.Hypot(u-41.5, v-54.0) <= 0.8 || math.Hypot(u-54.0, v-41.5) <= 0.8 {
			c = over(c, rgba{1, 1, 1, 0.22})
		}
	}

	// 4. Calm Harbor 4-Point Star Beacon (optically boosted slightly at small sizes)
	su, sv := u, v
	if size <= 32 {
		// Scale star 1.22x around its center (63.5, 54) for crisp legibility at 16–32px
		su = 62.5 + (u-64.0)/1.22
		sv = 54.0 + (v-54.0)/1.22
	} else if size <= 48 {
		su = 62.5 + (u-63.2)/1.12
		sv = 54.0 + (v-54.0)/1.12
	}
	if pointInPolygon(su, sv, starPoly) {
		st := linGradT(u, v, 56, 42, 72, 70)
		sc := lerpColor(hexColor(0xBC, 0xD2, 0xFF, 1), hexColor(0x74, 0x9B, 0xFF, 1), st)
		c = over(c, sc)
	}

	return c
}

func renderImage(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	ss := 6
	if size <= 64 {
		ss = 8 // 8x8 supersampling (64 samples/px) for razor-sharp small icons
	} else if size >= 256 {
		ss = 4
	}
	invSS := 1.0 / float64(ss)
	scale := 108.0 / float64(size)

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var sumR, sumG, sumB, sumA float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					u := (float64(px) + (float64(sx)+0.5)*invSS) * scale
					v := (float64(py) + (float64(sy)+0.5)*invSS) * scale
					s := sampleProposalA(u, v, size)
					sumR += s.r * s.a
					sumG += s.g * s.a
					sumB += s.b * s.a
					sumA += s.a
				}
			}
			n := float64(ss * ss)
			avgA := sumA / n
			if avgA > 1e-5 {
				outR := clamp01((sumR / n) / avgA)
				outG := clamp01((sumG / n) / avgA)
				outB := clamp01((sumB / n) / avgA)
				img.SetNRGBA(px, py, color.NRGBA{
					R: uint8(math.Round(outR * 255)),
					G: uint8(math.Round(outG * 255)),
					B: uint8(math.Round(outB * 255)),
					A: uint8(math.Round(clamp01(avgA) * 255)),
				})
			}
		}
	}
	return img
}

func encodePNG(img *image.NRGBA) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// encodeBMPDIB encodes a standard uncompressed 32-bit BGRA icon DIB (BITMAPINFOHEADER + XOR BGRA + 1bpp AND mask)
// following Microsoft's official Windows icon specification for sizes <= 48px.
func encodeBMPDIB(img *image.NRGBA) []byte {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	andRowBytes := ((w + 31) / 32) * 4
	xorBytes := w * h * 4
	andBytes := andRowBytes * h

	var buf bytes.Buffer
	// BITMAPINFOHEADER (40 bytes)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(40))               // biSize
	_ = binary.Write(&buf, binary.LittleEndian, int32(w))                 // biWidth
	_ = binary.Write(&buf, binary.LittleEndian, int32(h*2))               // biHeight (XOR + AND)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))                // biPlanes
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))               // biBitCount
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))                // biCompression (BI_RGB)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(xorBytes+andBytes)) // biSizeImage
	_ = binary.Write(&buf, binary.LittleEndian, int32(0))                 // biXPelsPerMeter
	_ = binary.Write(&buf, binary.LittleEndian, int32(0))                 // biYPelsPerMeter
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))                // biClrUsed
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))                // biClrImportant

	// XOR mask: bottom-up BGRA
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(x, y)
			buf.WriteByte(c.B)
			buf.WriteByte(c.G)
			buf.WriteByte(c.R)
			buf.WriteByte(c.A)
		}
	}

	// AND mask: bottom-up 1bpp (1 = transparent when alpha == 0)
	row := make([]byte, andRowBytes)
	for y := h - 1; y >= 0; y-- {
		for i := range row {
			row[i] = 0
		}
		for x := 0; x < w; x++ {
			if img.NRGBAAt(x, y).A == 0 {
				row[x/8] |= 0x80 >> uint(x%8)
			}
		}
		buf.Write(row)
	}
	return buf.Bytes()
}

type iconEntry struct {
	size int
	png  []byte
}

func buildICO(entries []iconEntry) []byte {
	var buf bytes.Buffer
	// ICONDIR
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // type = ICO
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(entries)))

	offset := uint32(6 + 16*len(entries))
	for _, e := range entries {
		dim := uint8(e.size)
		if e.size >= 256 {
			dim = 0
		}
		buf.WriteByte(dim)                                          // width
		buf.WriteByte(dim)                                          // height
		buf.WriteByte(0)                                            // color count
		buf.WriteByte(0)                                            // reserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))      // planes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))     // bpp
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(e.png)))
		_ = binary.Write(&buf, binary.LittleEndian, offset)
		offset += uint32(len(e.png))
	}
	for _, e := range entries {
		buf.Write(e.png)
	}
	return buf.Bytes()
}

func buildGroupIconData(entries []iconEntry) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(entries)))
	for i, e := range entries {
		dim := uint8(e.size)
		if e.size >= 256 {
			dim = 0
		}
		buf.WriteByte(dim)
		buf.WriteByte(dim)
		buf.WriteByte(0)
		buf.WriteByte(0)
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(e.png)))
		_ = binary.Write(&buf, binary.LittleEndian, uint16(i+1)) // RT_ICON resource ID
	}
	return buf.Bytes()
}

// buildRsrcSysoAMD64 emits a clean standard COFF x86_64 .syso containing RT_ICON (3) and RT_GROUP_ICON (14).
func buildRsrcSysoAMD64(entries []iconEntry) []byte {
	n := len(entries)
	grpData := buildGroupIconData(entries)

	// Layout of .rsrc section:
	// 1. Root Dir (16 + 2*8 = 32 bytes): ID 3 (RT_ICON), ID 14 (RT_GROUP_ICON)
	// 2. Type3 Dir (16 + n*8 bytes): ID 1..n
	// 3. Type14 Dir (16 + 1*8 = 24 bytes): ID 1
	// 4. Lang Dirs for RT_ICON 1..n: n * (16 + 8) = n * 24 bytes
	// 5. Lang Dir for RT_GROUP_ICON 1: 24 bytes
	// 6. Data Entries for RT_ICON 1..n: n * 16 bytes
	// 7. Data Entry for RT_GROUP_ICON 1: 16 bytes
	// 8. Raw payload bytes (4-byte aligned): icon PNGs + grpData

	offRoot := uint32(0)
	offType3 := offRoot + 32
	offType14 := offType3 + uint32(16+n*8)
	offLangIcons := offType14 + 24
	offLangGrp := offLangIcons + uint32(n*24)
	offDataEntriesIcons := offLangGrp + 24
	offDataEntryGrp := offDataEntriesIcons + uint32(n*16)
	offPayloads := offDataEntryGrp + 16

	var rsrc bytes.Buffer
	writeDirHeader := func(numIDs uint16) {
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // Characteristics
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // TimeDateStamp
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0)) // MajorVersion
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0)) // MinorVersion
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0)) // NumberOfNamedEntries
		_ = binary.Write(&rsrc, binary.LittleEndian, numIDs)    // NumberOfIdEntries
	}
	writeDirEntry := func(id uint32, offset uint32, isSubdir bool) {
		_ = binary.Write(&rsrc, binary.LittleEndian, id)
		if isSubdir {
			offset |= 0x80000000
		}
		_ = binary.Write(&rsrc, binary.LittleEndian, offset)
	}

	// 1. Root
	writeDirHeader(2)
	writeDirEntry(3, offType3, true)   // RT_ICON
	writeDirEntry(14, offType14, true) // RT_GROUP_ICON

	// 2. Type 3 (RT_ICON)
	writeDirHeader(uint16(n))
	for i := 0; i < n; i++ {
		writeDirEntry(uint32(i+1), offLangIcons+uint32(i*24), true)
	}

	// 3. Type 14 (RT_GROUP_ICON)
	writeDirHeader(1)
	writeDirEntry(1, offLangGrp, true)

	// 4. Lang dirs for RT_ICON
	for i := 0; i < n; i++ {
		writeDirHeader(1)
		writeDirEntry(0x0409, offDataEntriesIcons+uint32(i*16), false)
	}

	// 5. Lang dir for RT_GROUP_ICON
	writeDirHeader(1)
	writeDirEntry(0x0409, offDataEntryGrp, false)

	// Compute payload offsets
	iconOffsets := make([]uint32, n)
	cur := offPayloads
	for i, e := range entries {
		iconOffsets[i] = cur
		cur += uint32(len(e.png))
		if rem := cur % 4; rem != 0 {
			cur += 4 - rem
		}
	}
	grpOffset := cur

	// Collect relocations (each IMAGE_RESOURCE_DATA_ENTRY.OffsetToData)
	var relocAddrs []uint32

	// 6. Data entries for RT_ICON
	for i, e := range entries {
		relocAddrs = append(relocAddrs, uint32(rsrc.Len()))
		_ = binary.Write(&rsrc, binary.LittleEndian, iconOffsets[i])
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(len(e.png)))
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0))
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0))
	}

	// 7. Data entry for RT_GROUP_ICON
	relocAddrs = append(relocAddrs, uint32(rsrc.Len()))
	_ = binary.Write(&rsrc, binary.LittleEndian, grpOffset)
	_ = binary.Write(&rsrc, binary.LittleEndian, uint32(len(grpData)))
	_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0))
	_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0))

	// 8. Payloads
	for _, e := range entries {
		rsrc.Write(e.png)
		for rsrc.Len()%4 != 0 {
			rsrc.WriteByte(0)
		}
	}
	rsrc.Write(grpData)
	for rsrc.Len()%4 != 0 {
		rsrc.WriteByte(0)
	}

	rsrcBytes := rsrc.Bytes()
	ptrRaw := uint32(20 + 40)
	ptrReloc := ptrRaw + uint32(len(rsrcBytes))
	ptrSymTab := ptrReloc + uint32(len(relocAddrs)*10)

	var coff bytes.Buffer
	// COFF Header (20 bytes)
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0x8664)) // AMD64
	_ = binary.Write(&coff, binary.LittleEndian, uint16(1))      // 1 section
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))      // timestamp
	_ = binary.Write(&coff, binary.LittleEndian, ptrSymTab)      // PointerToSymbolTable
	_ = binary.Write(&coff, binary.LittleEndian, uint32(1))      // NumberOfSymbols
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))      // SizeOfOptionalHeader
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0x0004)) // Characteristics

	// Section Header ".rsrc" (40 bytes)
	var name [8]byte
	copy(name[:], ".rsrc")
	coff.Write(name[:])
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))                  // VirtualSize
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))                  // VirtualAddress
	_ = binary.Write(&coff, binary.LittleEndian, uint32(len(rsrcBytes)))     // SizeOfRawData
	_ = binary.Write(&coff, binary.LittleEndian, ptrRaw)                     // PointerToRawData
	_ = binary.Write(&coff, binary.LittleEndian, ptrReloc)                   // PointerToRelocations
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))                  // PointerToLinenumbers
	_ = binary.Write(&coff, binary.LittleEndian, uint16(len(relocAddrs)))    // NumberOfRelocations
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))                  // NumberOfLinenumbers
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0x40000040))         // Initialized | Read

	// Section data
	coff.Write(rsrcBytes)

	// Relocations (10 bytes each: VirtualAddress uint32, SymbolTableIndex uint32, Type uint16)
	for _, addr := range relocAddrs {
		_ = binary.Write(&coff, binary.LittleEndian, addr)
		_ = binary.Write(&coff, binary.LittleEndian, uint32(0)) // symbol 0 (.rsrc)
		_ = binary.Write(&coff, binary.LittleEndian, uint16(3)) // IMAGE_REL_AMD64_ADDR32NB
	}

	// Symbol Table (18 bytes: Name ".rsrc", Value 0, SectionNumber 1, Type 0, StorageClass 3 STATIC, NumberOfAuxSymbols 0)
	coff.Write(name[:])
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))
	_ = binary.Write(&coff, binary.LittleEndian, int16(1))
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))
	coff.WriteByte(3)
	coff.WriteByte(0)

	// String Table (4 bytes minimum)
	_ = binary.Write(&coff, binary.LittleEndian, uint32(4))

	return coff.Bytes()
}

func main() {
	// Include every native Windows 10/11 DPI scaling size (100%=16/32, 125%=20/40, 150%=24/48, 200%=32/64, plus 96/128/256)
	icoSizes := []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}
	webPNGSizes := map[int]bool{32: true, 48: true, 64: true, 128: true, 192: true, 256: true, 512: true}

	entries := make([]iconEntry, 0, len(icoSizes))
	pngBySize := make(map[int][]byte)

	for _, s := range icoSizes {
		img := renderImage(s)
		pngData := encodePNG(img)
		pngBySize[s] = pngData
		payload := pngData
		if s <= 48 {
			payload = encodeBMPDIB(img)
		}
		entries = append(entries, iconEntry{size: s, png: payload})
		fmt.Printf("Rendered ICO %dx%d (%d bytes)\n", s, s, len(payload))
	}
	for _, s := range []int{192, 512} {
		img := renderImage(s)
		pngBySize[s] = encodePNG(img)
		fmt.Printf("Rendered Web PNG %dx%d (%d bytes)\n", s, s, len(pngBySize[s]))
	}

	icoBytes := buildICO(entries)

	outDir := filepath.Join("cmd", "cove")
	if err := os.WriteFile(filepath.Join(outDir, "cove_tray_icon.png"), pngBySize[256], 0o644); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "cove.ico"), icoBytes, 0o644); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "rsrc_windows_amd64.syso"), buildRsrcSysoAMD64(entries), 0o644); err != nil {
		panic(err)
	}

	webPubDir := filepath.Join("web", "public")
	if err := os.MkdirAll(webPubDir, 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(webPubDir, "favicon.ico"), icoBytes, 0o644); err != nil {
		panic(err)
	}
	for s := range webPNGSizes {
		name := fmt.Sprintf("icon-%d.png", s)
		if err := os.WriteFile(filepath.Join(webPubDir, name), pngBySize[s], 0o644); err != nil {
			panic(err)
		}
	}

	manifest := `{
  "name": "Cove",
  "short_name": "Cove",
  "display": "standalone",
  "background_color": "#0b0c10",
  "theme_color": "#111319",
  "icons": [
    { "src": "/icon-48.png", "sizes": "48x48", "type": "image/png" },
    { "src": "/icon-64.png", "sizes": "64x64", "type": "image/png" },
    { "src": "/icon-128.png", "sizes": "128x128", "type": "image/png" },
    { "src": "/icon-192.png", "sizes": "192x192", "type": "image/png" },
    { "src": "/icon-256.png", "sizes": "256x256", "type": "image/png" },
    { "src": "/icon-512.png", "sizes": "512x512", "type": "image/png" }
  ]
}
`
	if err := os.WriteFile(filepath.Join(webPubDir, "manifest.webmanifest"), []byte(manifest), 0o644); err != nil {
		panic(err)
	}

	if len(os.Args) > 1 {
		_ = os.WriteFile(os.Args[1], pngBySize[256], 0o644)
	}
	fmt.Println("Successfully generated crisp HiDPI cmd/cove/* and web/public/* icons")
}
