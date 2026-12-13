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

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

type rgba struct{ r, g, b, a float64 }

func hexColor(r, g, b, a float64) rgba {
	return rgba{r / 255.0, g / 255.0, b / 255.0, a}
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

func roundedRectSDF(x, y, cx, cy, halfW, halfH, rx float64) float64 {
	qx := math.Abs(x-cx) - (halfW - rx)
	qy := math.Abs(y-cy) - (halfH - rx)
	outside := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	inside := math.Min(math.Max(qx, qy), 0)
	return outside + inside - rx
}

func distanceToSegment(x, y, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	lengthSquared := dx*dx + dy*dy
	if lengthSquared == 0 {
		return math.Hypot(x-x1, y-y1)
	}
	t := clamp01(((x-x1)*dx + (y-y1)*dy) / lengthSquared)
	return math.Hypot(x-(x1+t*dx), y-(y1+t*dy))
}

// sampleWorktreeMark renders a coordinator node connected to two isolated worker trees.
func sampleWorktreeMark(u, v float64, size int) rgba {
	// Draw only the mark on a transparent canvas. Avoid a light badge-like edge that reads as
	// an unwanted tile on the light Windows taskbar and title bar.
	var c rgba
	lineWidth := 5.5
	nodeRadius := 7.0
	centerRadius := 8.0
	if size <= 32 {
		lineWidth = 7.5
		nodeRadius = 8.2
		centerRadius = 9.3
	}
	mark := hexColor(0x32, 0x36, 0x39, 1)
	segments := [][4]float64{
		{54, 33, 54, 45},
		{54, 50, 32, 72},
		{54, 50, 76, 72},
		{32, 72, 32, 80},
		{76, 72, 76, 80},
	}
	for _, segment := range segments {
		distance := distanceToSegment(u, v, segment[0], segment[1], segment[2], segment[3])
		if distance <= lineWidth/2 {
			c = over(c, mark)
		}
	}

	// Lead node: a rounded square; worker nodes: two matching leaf nodes. The canvas stays transparent.
	if roundedRectSDF(u, v, 54, 26, nodeRadius, nodeRadius, nodeRadius*0.34) <= 0 {
		c = over(c, mark)
	}
	if math.Hypot(u-32, v-80) <= nodeRadius || math.Hypot(u-76, v-80) <= nodeRadius {
		c = over(c, mark)
	}

	// Shared orchestration hub.
	hub := hexColor(0x9B, 0xCA, 0xAE, 1)
	if math.Hypot(u-54, v-50) <= centerRadius {
		c = over(c, hub)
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
					s := sampleWorktreeMark(u, v, size)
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
	_ = binary.Write(&buf, binary.LittleEndian, uint32(40))                // biSize
	_ = binary.Write(&buf, binary.LittleEndian, int32(w))                  // biWidth
	_ = binary.Write(&buf, binary.LittleEndian, int32(h*2))                // biHeight (XOR + AND)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))                 // biPlanes
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))                // biBitCount
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))                 // biCompression (BI_RGB)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(xorBytes+andBytes)) // biSizeImage
	_ = binary.Write(&buf, binary.LittleEndian, int32(0))                  // biXPelsPerMeter
	_ = binary.Write(&buf, binary.LittleEndian, int32(0))                  // biYPelsPerMeter
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))                 // biClrUsed
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))                 // biClrImportant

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
		buf.WriteByte(dim)                                      // width
		buf.WriteByte(dim)                                      // height
		buf.WriteByte(0)                                        // color count
		buf.WriteByte(0)                                        // reserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // planes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32)) // bpp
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
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))               // VirtualSize
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))               // VirtualAddress
	_ = binary.Write(&coff, binary.LittleEndian, uint32(len(rsrcBytes)))  // SizeOfRawData
	_ = binary.Write(&coff, binary.LittleEndian, ptrRaw)                  // PointerToRawData
	_ = binary.Write(&coff, binary.LittleEndian, ptrReloc)                // PointerToRelocations
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))               // PointerToLinenumbers
	_ = binary.Write(&coff, binary.LittleEndian, uint16(len(relocAddrs))) // NumberOfRelocations
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))               // NumberOfLinenumbers
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0x40000040))      // Initialized | Read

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
		fmt.Printf("Rendered worktree ICO %dx%d (%d bytes)\n", s, s, len(payload))
	}
	for _, s := range []int{192, 512} {
		img := renderImage(s)
		pngBySize[s] = encodePNG(img)
		fmt.Printf("Rendered worktree web PNG %dx%d (%d bytes)\n", s, s, len(pngBySize[s]))
	}

	icoBytes := buildICO(entries)

	outDir := filepath.Join("cmd", "forktail")
	if err := os.WriteFile(filepath.Join(outDir, "forktail_tray_icon.png"), pngBySize[256], 0o644); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "forktail.ico"), icoBytes, 0o644); err != nil {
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
  "name": "Forktail",
  "short_name": "Forktail",
  "display": "standalone",
  "background_color": "#FFFFFF",
  "theme_color": "#FFFFFF",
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
	fmt.Println("Successfully generated crisp HiDPI worktree icons for cmd/forktail/* and web/public/*")
}
