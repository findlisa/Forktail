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

func sampleProposalA(x, y float64) rgba {
	// 1. Sculpted Obsidian Squircle Container: rect(3,3,102,102, rx=24)
	sdf := roundedRectSDF(x, y, 54, 54, 51, 51, 24)
	if sdf > 0 {
		return rgba{}
	}

	// Vertical obsidian gradient: #262933 (0%) -> #16181E (52%) -> #0B0C10 (100%)
	bgT := clamp01((y - 2) / 104.0)
	var c rgba
	cTop := hexColor(0x26, 0x29, 0x33, 1)
	cMid := hexColor(0x16, 0x18, 0x1E, 1)
	cBot := hexColor(0x0B, 0x0C, 0x10, 1)
	if bgT <= 0.52 {
		c = lerpColor(cTop, cMid, bgT/0.52)
	} else {
		c = lerpColor(cMid, cBot, (bgT-0.52)/0.48)
	}

	// Radial top indigo glow: cx=54, cy=3 + 102*0.14 = 17.28, r = 102*0.72 = 73.44
	glowDist := math.Hypot(x-54.0, y-17.28) / 73.44
	if glowDist < 1 {
		ga := 0.28 * (1 - glowDist) * (1 - glowDist)
		c = over(c, hexColor(110, 149, 255, ga))
	}

	// Specular Rim Stroke: rect(3.75,3.75,100.5,100.5,rx=23.25) strokeWidth=1.5
	rimSdf := roundedRectSDF(x, y, 54, 54, 50.25, 50.25, 23.25)
	if math.Abs(rimSdf) <= 0.75 {
		rt := clamp01((y - 3) / 102.0)
		var rimA float64
		if rt <= 0.45 {
			rimA = lerp(0.24, 0.04, rt/0.45)
		} else {
			rimA = 0.04
		}
		c = over(c, rgba{1, 1, 1, rimA})
	}

	// 2. Outer Sculpted Crescent C: annulus 17.5..30.5 around (54,54), |angle| > 45 deg
	dx, dy := x-54.0, y-54.0
	r := math.Hypot(dx, dy)
	ang := math.Atan2(dy, dx)
	const openAngle = math.Pi / 4.0 // 45 deg exact
	if r >= 17.5 && r <= 30.5 && math.Abs(ang) >= openAngle {
		at := linGradT(x, y, 22, 18, 88, 96)
		arc1 := hexColor(0xFF, 0xFF, 0xFF, 1)
		arc2 := hexColor(0xD4, 0xD9, 0xE6, 1)
		arc3 := hexColor(0x8B, 0x95, 0xAC, 1)
		var ac rgba
		if at <= 0.55 {
			ac = lerpColor(arc1, arc2, at/0.55)
		} else {
			ac = lerpColor(arc2, arc3, (at-0.55)/0.45)
		}
		c = over(c, ac)
	}

	// 3. Precision Inner Harbor Echo Arc: r=12.5, width=1.6, from (-12.5,0) to (0,-12.5) (upper-left quadrant)
	if math.Abs(r-12.5) <= 0.8 && dx <= 0 && dy <= 0 {
		c = over(c, rgba{1, 1, 1, 0.22})
	} else {
		// Round linecaps at (41.5, 54) and (54, 41.5)
		if math.Hypot(x-41.5, y-54.0) <= 0.8 || math.Hypot(x-54.0, y-41.5) <= 0.8 {
			c = over(c, rgba{1, 1, 1, 0.22})
		}
	}

	// 4. Calm Harbor 4-Point Star Beacon
	if pointInPolygon(x, y, starPoly) {
		st := linGradT(x, y, 56, 42, 72, 70)
		sc := lerpColor(hexColor(0xA5, 0xC0, 0xFF, 1), hexColor(0x6E, 0x95, 0xFF, 1), st)
		c = over(c, sc)
	}

	return c
}

func renderPNG(size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	ss := 6 // 6x6 supersampling (36 samples/px)
	if size <= 48 {
		ss = 8 // 8x8 supersampling (64 samples/px) for crisp small icons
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
					s := sampleProposalA(u, v)
					// Premultiply before averaging for accurate anti-aliasing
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

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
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
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	entries := make([]iconEntry, 0, len(sizes))
	var png64, png256 []byte
	for _, s := range sizes {
		data := renderPNG(s)
		entries = append(entries, iconEntry{size: s, png: data})
		if s == 64 {
			png64 = data
		}
		if s == 256 {
			png256 = data
		}
		fmt.Printf("Rendered %dx%d PNG (%d bytes)\n", s, s, len(data))
	}

	outDir := filepath.Join("cmd", "cove")
	if err := os.WriteFile(filepath.Join(outDir, "cove_tray_icon.png"), png64, 0o644); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "cove.ico"), buildICO(entries), 0o644); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "rsrc_windows_amd64.syso"), buildRsrcSysoAMD64(entries), 0o644); err != nil {
		panic(err)
	}

	if len(os.Args) > 1 {
		_ = os.WriteFile(os.Args[1], png256, 0o644)
	}
	fmt.Println("Successfully generated cmd/cove/cove_tray_icon.png, cove.ico, and rsrc_windows_amd64.syso")
}
