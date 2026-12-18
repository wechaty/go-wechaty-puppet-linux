// Package qrdecode decodes login QR code PNG images into their embedded URL or
// text payloads without CGO dependencies.
package qrdecode

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"math/bits"
	"sort"
	"strings"

	"github.com/maruel/rs"
	"github.com/tuotoo/qrcode"
)

const (
	maxQRImageDim = 4096
	maxQRVersion  = 10
)

// Decode extracts the UTF-8 payload from a QR code image (PNG/JPEG/GIF).
func Decode(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", errors.New("qrdecode: empty image")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("qrdecode: decode image config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxQRImageDim || cfg.Height > maxQRImageDim {
		return "", fmt.Errorf("qrdecode: invalid image dimensions %dx%d", cfg.Width, cfg.Height)
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("qrdecode: decode image: %w", err)
	}

	gray, w, h := toNormalizedGrayscale(img)
	thresholds := []uint8{
		otsuThreshold(gray),
		midrangeThreshold(gray),
		128,
		176,
		96,
	}
	seenThresh := make(map[uint8]bool, len(thresholds))
	var diagErr error
	for _, thresh := range thresholds {
		if seenThresh[thresh] {
			continue
		}
		seenThresh[thresh] = true
		if text, err := decodeBinaryMatrix(binarize(gray, thresh), w, h); err == nil {
			return text, nil
		} else if diagErr == nil {
			diagErr = err
		}
	}

	if text, err := decodeWithTuotooNormalized(img); err == nil {
		return text, nil
	}
	return "", fmt.Errorf("qrdecode: failed to decode QR code (%w)", diagErr)
}

func toNormalizedGrayscale(img image.Image) (gray []uint8, width, height int) {
	bounds := img.Bounds()
	width = bounds.Dx()
	height = bounds.Dy()

	rgba := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(rgba, rgba.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(rgba, rgba.Bounds(), img, bounds.Min, draw.Over)

	gray = make([]uint8, width*height)
	for y := 0; y < height; y++ {
		rowOff := y * rgba.Stride
		dstOff := y * width
		for x := 0; x < width; x++ {
			off := rowOff + x*4
			r := uint32(rgba.Pix[off])
			g := uint32(rgba.Pix[off+1])
			b := uint32(rgba.Pix[off+2])
			// ITU-R BT.601 integer luma.
			gray[dstOff+x] = uint8((299*r + 587*g + 114*b) / 1000)
		}
	}
	return gray, width, height
}

func otsuThreshold(gray []uint8) uint8 {
	var hist [256]int
	for _, v := range gray {
		hist[v]++
	}
	total := len(gray)
	if total == 0 {
		return 128
	}
	var sumTotal float64
	for i, c := range hist {
		sumTotal += float64(i * c)
	}

	var sumBG float64
	weightBG := 0
	maxVar := -1.0
	threshold := uint8(128)
	for i, c := range hist {
		weightBG += c
		if weightBG == 0 {
			continue
		}
		weightFG := total - weightBG
		if weightFG == 0 {
			break
		}
		sumBG += float64(i * c)
		meanBG := sumBG / float64(weightBG)
		meanFG := (sumTotal - sumBG) / float64(weightFG)
		diff := meanBG - meanFG
		between := float64(weightBG) * float64(weightFG) * diff * diff
		if between > maxVar {
			maxVar = between
			threshold = uint8(i)
		}
	}
	if threshold == 0 {
		return 128
	}
	return threshold
}

func midrangeThreshold(gray []uint8) uint8 {
	if len(gray) == 0 {
		return 128
	}
	minV, maxV := gray[0], gray[0]
	for _, v := range gray[1:] {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	return uint8((int(minV) + int(maxV)) / 2)
}

func binarize(gray []uint8, threshold uint8) []bool {
	out := make([]bool, len(gray))
	for i, v := range gray {
		out[i] = v <= threshold
	}
	return out
}

type finderCenter struct {
	x, y       float64
	moduleSize float64
	count      int
}

func decodeBinaryMatrix(dark []bool, w, h int) (string, error) {
	centers := findFinderCenters(dark, w, h, true)
	text, lastErr := tryDecodeFromFinders(dark, w, h, centers)
	if lastErr == nil {
		return text, nil
	}

	// Retry without diagonal cross-check for slightly rounded/anti-aliased finder corners.
	relaxedCenters := findFinderCenters(dark, w, h, false)
	if len(relaxedCenters) >= 3 {
		if text, err := tryDecodeFromFinders(dark, w, h, relaxedCenters); err == nil {
			return text, nil
		}
	}

	if text, ok := decodeFromTightBounds(dark, w, h); ok {
		return text, nil
	}
	return "", lastErr
}

func tryDecodeFromFinders(dark []bool, w, h int, centers []finderCenter) (string, error) {
	var lastErr error
	if len(centers) >= 3 {
		triples := rankFinderTriples(centers)
		for _, tri := range triples {
			tl, tr, bl := tri[0], tri[1], tri[2]
			dist := (math.Hypot(tr.x-tl.x, tr.y-tl.y) + math.Hypot(bl.x-tl.x, bl.y-tl.y)) / 2.0
			avgMod := (tl.moduleSize + tr.moduleSize + bl.moduleSize) / 3.0
			if avgMod <= 0 {
				continue
			}
			estN := int(math.Round(dist/avgMod)) + 7
			estVer := clampVersion((estN-21+2)/4 + 1)

			seenVer := make(map[int]bool)
			for _, v := range []int{estVer, estVer - 1, estVer + 1, estVer - 2, estVer + 2} {
				if v < 1 || v > maxQRVersion || seenVer[v] {
					continue
				}
				seenVer[v] = true
				n := 21 + 4*(v-1)
				mat := sampleFromThreeFinders(dark, w, h, tl, tr, bl, n)
				text, err := decodeSymbolMatrix(mat, v)
				if err == nil {
					return text, nil
				}
				lastErr = fmt.Errorf("v=%d(est=%d,mod=%.2f,dist=%.1f): %w", v, estVer, avgMod, dist, err)
			}
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", fmt.Errorf("finder patterns not matched (centers=%d)", len(centers))
}

func clampVersion(v int) int {
	if v < 1 {
		return 1
	}
	if v > maxQRVersion {
		return maxQRVersion
	}
	return v
}

func findFinderCenters(dark []bool, w, h int, requireDiagonal bool) []finderCenter {
	var centers []finderCenter
	var counts [5]int

	for y := 0; y < h; y++ {
		counts = [5]int{}
		state := 0
		rowOff := y * w
		for x := 0; x < w; x++ {
			isDark := dark[rowOff+x]
			if isDark {
				if (state & 1) == 1 {
					state++
				}
				counts[state]++
			} else {
				if (state & 1) == 0 {
					if state == 4 {
						if foundRatio(counts) {
							cx := centerFromEnd(counts, x)
							total := counts[0] + counts[1] + counts[2] + counts[3] + counts[4]
							if cy, ok := crossCheckVertical(dark, w, h, int(cx), y, counts[2], total); ok {
								if rcx, ok := crossCheckHorizontal(dark, w, h, int(cx), int(cy), counts[2], total); ok {
									if !requireDiagonal || crossCheckDiagonal(dark, w, h, int(rcx), int(cy), counts[2], total) {
										mod := float64(total) / 7.0
										addFinderCandidate(&centers, rcx, cy, mod)
									}
								}
							}
							counts = [5]int{counts[2], counts[3], counts[4], 1, 0}
							state = 3
							continue
						}
						counts = [5]int{counts[2], counts[3], counts[4], 1, 0}
						state = 3
						continue
					}
					state++
					counts[state]++
				} else {
					counts[state]++
				}
			}
		}
		if state == 4 && foundRatio(counts) {
			cx := centerFromEnd(counts, w)
			total := counts[0] + counts[1] + counts[2] + counts[3] + counts[4]
			if cy, ok := crossCheckVertical(dark, w, h, int(cx), y, counts[2], total); ok {
				if rcx, ok := crossCheckHorizontal(dark, w, h, int(cx), int(cy), counts[2], total); ok {
					if !requireDiagonal || crossCheckDiagonal(dark, w, h, int(rcx), int(cy), counts[2], total) {
						mod := float64(total) / 7.0
						addFinderCandidate(&centers, rcx, cy, mod)
					}
				}
			}
		}
	}
	return centers
}

func foundRatio(counts [5]int) bool {
	total := 0
	for _, c := range counts {
		if c == 0 {
			return false
		}
		total += c
	}
	if total < 7 {
		return false
	}
	mod := float64(total) / 7.0
	maxVar := mod*0.5 + 0.5
	return math.Abs(mod-float64(counts[0])) < maxVar &&
		math.Abs(mod-float64(counts[1])) < maxVar &&
		math.Abs(3*mod-float64(counts[2])) < 3*maxVar &&
		math.Abs(mod-float64(counts[3])) < maxVar &&
		math.Abs(mod-float64(counts[4])) < maxVar
}

func centerFromEnd(counts [5]int, end int) float64 {
	return float64(end-counts[4]-counts[3]) - float64(counts[2])/2.0
}

func crossCheckVertical(dark []bool, w, h, cx, startY, maxCenterCount, origTotal int) (float64, bool) {
	if cx < 0 || cx >= w || startY < 0 || startY >= h {
		return 0, false
	}
	var counts [5]int
	y := startY
	for y >= 0 && dark[y*w+cx] {
		counts[2]++
		y--
	}
	if y < 0 || counts[2] == 0 {
		return 0, false
	}
	for y >= 0 && !dark[y*w+cx] && counts[1] <= maxCenterCount {
		counts[1]++
		y--
	}
	if y < 0 || counts[1] > maxCenterCount {
		return 0, false
	}
	for y >= 0 && dark[y*w+cx] && counts[0] <= maxCenterCount {
		counts[0]++
		y--
	}
	if counts[0] > maxCenterCount {
		return 0, false
	}

	y = startY + 1
	for y < h && dark[y*w+cx] {
		counts[2]++
		y++
	}
	if y == h {
		return 0, false
	}
	for y < h && !dark[y*w+cx] && counts[3] <= maxCenterCount {
		counts[3]++
		y++
	}
	if y == h || counts[3] > maxCenterCount {
		return 0, false
	}
	for y < h && dark[y*w+cx] && counts[4] <= maxCenterCount {
		counts[4]++
		y++
	}
	if counts[4] > maxCenterCount {
		return 0, false
	}
	total := counts[0] + counts[1] + counts[2] + counts[3] + counts[4]
	if 5*absInt(total-origTotal) >= 2*origTotal {
		return 0, false
	}
	if !foundRatio(counts) {
		return 0, false
	}
	return centerFromEnd(counts, y), true
}

func crossCheckHorizontal(dark []bool, w, h, startX, cy, maxCenterCount, origTotal int) (float64, bool) {
	if cy < 0 || cy >= h || startX < 0 || startX >= w {
		return 0, false
	}
	var counts [5]int
	rowOff := cy * w
	x := startX
	for x >= 0 && dark[rowOff+x] {
		counts[2]++
		x--
	}
	if x < 0 || counts[2] == 0 {
		return 0, false
	}
	for x >= 0 && !dark[rowOff+x] && counts[1] <= maxCenterCount {
		counts[1]++
		x--
	}
	if x < 0 || counts[1] > maxCenterCount {
		return 0, false
	}
	for x >= 0 && dark[rowOff+x] && counts[0] <= maxCenterCount {
		counts[0]++
		x--
	}
	if counts[0] > maxCenterCount {
		return 0, false
	}

	x = startX + 1
	for x < w && dark[rowOff+x] {
		counts[2]++
		x++
	}
	if x == w {
		return 0, false
	}
	for x < w && !dark[rowOff+x] && counts[3] <= maxCenterCount {
		counts[3]++
		x++
	}
	if x == w || counts[3] > maxCenterCount {
		return 0, false
	}
	for x < w && dark[rowOff+x] && counts[4] <= maxCenterCount {
		counts[4]++
		x++
	}
	if counts[4] > maxCenterCount {
		return 0, false
	}
	total := counts[0] + counts[1] + counts[2] + counts[3] + counts[4]
	if 5*absInt(total-origTotal) >= origTotal {
		return 0, false
	}
	if !foundRatio(counts) {
		return 0, false
	}
	return centerFromEnd(counts, x), true
}

func crossCheckDiagonal(dark []bool, w, h, cx, cy, maxCenterCount, origTotal int) bool {
	if cx < 0 || cx >= w || cy < 0 || cy >= h {
		return false
	}
	var counts [5]int
	i := 0
	for cy >= i && cx >= i && dark[(cy-i)*w+(cx-i)] {
		counts[2]++
		i++
	}
	if counts[2] == 0 {
		return false
	}
	for cy >= i && cx >= i && !dark[(cy-i)*w+(cx-i)] && counts[1] <= maxCenterCount {
		counts[1]++
		i++
	}
	if counts[1] > maxCenterCount {
		return false
	}
	for cy >= i && cx >= i && dark[(cy-i)*w+(cx-i)] && counts[0] <= maxCenterCount {
		counts[0]++
		i++
	}
	if counts[0] > maxCenterCount {
		return false
	}

	i = 1
	for cy+i < h && cx+i < w && dark[(cy+i)*w+(cx+i)] {
		counts[2]++
		i++
	}
	for cy+i < h && cx+i < w && !dark[(cy+i)*w+(cx+i)] && counts[3] <= maxCenterCount {
		counts[3]++
		i++
	}
	if counts[3] > maxCenterCount {
		return false
	}
	for cy+i < h && cx+i < w && dark[(cy+i)*w+(cx+i)] && counts[4] <= maxCenterCount {
		counts[4]++
		i++
	}
	if counts[4] > maxCenterCount {
		return false
	}
	total := counts[0] + counts[1] + counts[2] + counts[3] + counts[4]
	if 2*absInt(total-origTotal) >= origTotal {
		return false
	}
	return foundRatio(counts)
}

func addFinderCandidate(centers *[]finderCenter, x, y, mod float64) {
	for i := range *centers {
		c := &(*centers)[i]
		if math.Hypot(x-c.x, y-c.y) <= math.Max(10.0, c.moduleSize*2.5) &&
			math.Abs(mod-c.moduleSize) <= math.Max(1.5, c.moduleSize*0.5) {
			n := float64(c.count)
			c.x = (c.x*n + x) / (n + 1)
			c.y = (c.y*n + y) / (n + 1)
			c.moduleSize = (c.moduleSize*n + mod) / (n + 1)
			c.count++
			return
		}
	}
	*centers = append(*centers, finderCenter{x: x, y: y, moduleSize: mod, count: 1})
}

type scoredTriple struct {
	tri   [3]finderCenter
	score float64
}

func rankFinderTriples(centers []finderCenter) [][3]finderCenter {
	if len(centers) > 16 {
		sort.Slice(centers, func(i, j int) bool { return centers[i].count > centers[j].count })
		centers = centers[:16]
	}

	var scored []scoredTriple
	for i := 0; i < len(centers); i++ {
		tl := centers[i]
		for j := 0; j < len(centers); j++ {
			if j == i {
				continue
			}
			tr := centers[j]
			dx := tr.x - tl.x
			if dx <= 0 || math.Abs(tr.y-tl.y) > dx*0.15 {
				continue
			}
			for k := 0; k < len(centers); k++ {
				if k == i || k == j {
					continue
				}
				bl := centers[k]
				dy := bl.y - tl.y
				if dy <= 0 || math.Abs(bl.x-tl.x) > dy*0.15 {
					continue
				}
				ratio := dx / dy
				if ratio < 0.85 || ratio > 1.18 {
					continue
				}
				avgMod := (tl.moduleSize + tr.moduleSize + bl.moduleSize) / 3.0
				maxModDiff := math.Max(
					math.Abs(tl.moduleSize-avgMod),
					math.Max(math.Abs(tr.moduleSize-avgMod), math.Abs(bl.moduleSize-avgMod)),
				)
				if maxModDiff > avgMod*0.35 {
					continue
				}
				votes := float64(tl.count + tr.count + bl.count)
				skewPenalty := (math.Abs(tr.y-tl.y)/dx + math.Abs(bl.x-tl.x)/dy + math.Abs(1.0-ratio)) * 100.0
				scored = append(scored, scoredTriple{
					tri:   [3]finderCenter{tl, tr, bl},
					score: votes - skewPenalty,
				})
			}
		}
	}
	sort.Slice(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
	out := make([][3]finderCenter, 0, len(scored))
	for _, s := range scored {
		out = append(out, s.tri)
	}
	return out
}

func sampleFromThreeFinders(dark []bool, w, h int, tl, tr, bl finderCenter, n int) [][]bool {
	span := float64(n - 7)
	ux := (tr.x - tl.x) / span
	uy := (tr.y - tl.y) / span
	vx := (bl.x - tl.x) / span
	vy := (bl.y - tl.y) / span

	// centerFromEnd returns the half-open edge between modules 3 and 4; subtract
	// 0.5 so module (3,3) maps to the middle of its pixel span and every
	// module (row,col) is sampled at its pixel center rather than its top-left edge.
	originX := tl.x - 0.5
	originY := tl.y - 0.5

	mat := make([][]bool, n)
	for row := 0; row < n; row++ {
		mat[row] = make([]bool, n)
		dr := float64(row) - 3.0
		for col := 0; col < n; col++ {
			dc := float64(col) - 3.0
			px := int(math.Round(originX + dc*ux + dr*vx))
			py := int(math.Round(originY + dc*uy + dr*vy))
			if px >= 0 && px < w && py >= 0 && py < h {
				mat[row][col] = dark[py*w+px]
			}
		}
	}
	return mat
}

func decodeFromTightBounds(dark []bool, w, h int) (string, bool) {
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		rowOff := y * w
		for x := 0; x < w; x++ {
			if dark[rowOff+x] {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX <= minX || maxY <= minY {
		return "", false
	}
	bw := maxX - minX + 1
	bh := maxY - minY + 1
	for v := 1; v <= maxQRVersion; v++ {
		n := 21 + 4*(v-1)
		modX := float64(bw) / float64(n)
		modY := float64(bh) / float64(n)
		if modX < 1.0 || math.Abs(modX-modY) > 0.25*math.Max(modX, modY) {
			continue
		}
		mat := make([][]bool, n)
		for row := 0; row < n; row++ {
			mat[row] = make([]bool, n)
			py := minY + int((float64(row)+0.5)*modY)
			if py >= h {
				py = h - 1
			}
			rowOff := py * w
			for col := 0; col < n; col++ {
				px := minX + int((float64(col)+0.5)*modX)
				if px >= w {
					px = w - 1
				}
				mat[row][col] = dark[rowOff+px]
			}
		}
		if text, err := decodeSymbolMatrix(mat, v); err == nil {
			return text, true
		}
	}
	return "", false
}

var maskedFormatWords = func() [32]uint16 {
	var table [32]uint16
	for id := 0; id < 32; id++ {
		d := id << 10
		for i := 4; i >= 0; i-- {
			if d&(1<<(10+i)) != 0 {
				d ^= 0x537 << i
			}
		}
		table[id] = uint16(((id << 10) | d) ^ 0x5412)
	}
	return table
}()

type formatCandidate struct {
	ecl  int // 0=Low, 1=Medium, 2=High, 3=Highest
	mask int
	dist int
}

func decodeFormatBits(raw uint16) (formatCandidate, bool) {
	bestID := -1
	bestDist := 16
	for id, word := range maskedFormatWords {
		d := bits.OnesCount16(raw ^ word)
		if d < bestDist {
			bestDist = d
			bestID = id
		}
	}
	if bestID < 0 || bestDist > 3 {
		return formatCandidate{}, false
	}
	var ecl int
	switch (bestID >> 3) & 3 {
	case 1:
		ecl = 0 // Low
	case 0:
		ecl = 1 // Medium
	case 3:
		ecl = 2 // High (Quartile)
	case 2:
		ecl = 3 // Highest
	}
	return formatCandidate{
		ecl:  ecl,
		mask: bestID & 7,
		dist: bestDist,
	}, true
}

func readFormatCandidates(mat [][]bool, n int) []formatCandidate {
	// ISO/IEC 18004 format bits 14..0 (MSB -> LSB):
	// Copy 1: row 8 cols [0..5, 7, 8], then col 8 rows [7, 5..0].
	var copy1 uint16
	for c := 0; c <= 5; c++ {
		copy1 = (copy1 << 1) | boolBit(mat[8][c])
	}
	copy1 = (copy1 << 1) | boolBit(mat[8][7])
	copy1 = (copy1 << 1) | boolBit(mat[8][8])
	copy1 = (copy1 << 1) | boolBit(mat[7][8])
	for r := 5; r >= 0; r-- {
		copy1 = (copy1 << 1) | boolBit(mat[r][8])
	}

	// Copy 2: col 8 rows [n-1..n-7], then row 8 cols [n-8..n-1].
	var copy2 uint16
	for r := n - 1; r >= n-7; r-- {
		copy2 = (copy2 << 1) | boolBit(mat[r][8])
	}
	for c := n - 8; c < n; c++ {
		copy2 = (copy2 << 1) | boolBit(mat[8][c])
	}

	var out []formatCandidate
	if c1, ok := decodeFormatBits(copy1); ok {
		out = append(out, c1)
	}
	if c2, ok := decodeFormatBits(copy2); ok {
		if len(out) == 0 || c2.ecl != out[0].ecl || c2.mask != out[0].mask {
			out = append(out, c2)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].dist < out[j].dist })
	return out
}

func decodeSymbolMatrix(mat [][]bool, version int) (string, error) {
	n := len(mat)
	candidates := readFormatCandidates(mat, n)
	if len(candidates) == 0 {
		return "", errors.New("invalid format info")
	}
	for _, fmtInfo := range candidates {
		codewords := readCodewords(mat, version, fmtInfo.mask)
		spec := versionBlockSpecs[version][fmtInfo.ecl]
		dataStream, err := correctAndDeinterleave(codewords, spec)
		if err != nil {
			continue
		}
		if text, err := decodeBitstream(dataStream, version); err == nil {
			return text, nil
		}
	}
	return "", errors.New("reed-solomon or bitstream decode failed")
}

var alignmentCenters = [maxQRVersion + 1][]int{
	{},
	{},
	{6, 18},
	{6, 22},
	{6, 26},
	{6, 30},
	{6, 34},
	{6, 22, 38},
	{6, 24, 42},
	{6, 26, 46},
	{6, 28, 50},
}

func buildFunctionMask(version int) [][]bool {
	n := 21 + 4*(version-1)
	fn := make([][]bool, n)
	for r := 0; r < n; r++ {
		fn[r] = make([]bool, n)
	}
	markRect := func(r0, c0, h, w int) {
		for r := r0; r < r0+h; r++ {
			for c := c0; c < c0+w; c++ {
				fn[r][c] = true
			}
		}
	}
	// Three finder + separator + format areas.
	markRect(0, 0, 9, 9)
	markRect(0, n-8, 9, 8)
	markRect(n-8, 0, 8, 9)

	// Timing patterns.
	for i := 0; i < n; i++ {
		fn[6][i] = true
		fn[i][6] = true
	}

	// Alignment patterns (versions >= 2).
	centers := alignmentCenters[version]
	for _, cy := range centers {
		for _, cx := range centers {
			if (cx <= 8 && cy <= 8) || (cx >= n-9 && cy <= 8) || (cx <= 8 && cy >= n-9) {
				continue
			}
			markRect(cy-2, cx-2, 5, 5)
		}
	}

	// Version info blocks (versions >= 7).
	if version >= 7 {
		markRect(0, n-11, 6, 3)
		markRect(n-11, 0, 3, 6)
	}
	return fn
}

func isMasked(mask, row, col int) bool {
	switch mask {
	case 0:
		return (row+col)%2 == 0
	case 1:
		return row%2 == 0
	case 2:
		return col%3 == 0
	case 3:
		return (row+col)%3 == 0
	case 4:
		return (row/2+col/3)%2 == 0
	case 5:
		return (row*col)%2+(row*col)%3 == 0
	case 6:
		return ((row*col)%2+(row*col)%3)%2 == 0
	case 7:
		return ((row+col)%2+(row*col)%3)%2 == 0
	default:
		return false
	}
}

func readCodewords(mat [][]bool, version, mask int) []byte {
	n := 21 + 4*(version-1)
	fn := buildFunctionMask(version)

	var out []byte
	var currentByte byte
	bitsRead := 0

	readingUp := true
	for col := n - 1; col > 0; col -= 2 {
		if col == 6 {
			col--
		}
		for i := 0; i < n; i++ {
			row := i
			if readingUp {
				row = n - 1 - i
			}
			for offset := 0; offset < 2; offset++ {
				c := col - offset
				if fn[row][c] {
					continue
				}
				bit := mat[row][c] != isMasked(mask, row, c)
				currentByte <<= 1
				if bit {
					currentByte |= 1
				}
				bitsRead++
				if bitsRead == 8 {
					out = append(out, currentByte)
					currentByte = 0
					bitsRead = 0
				}
			}
		}
		readingUp = !readingUp
	}
	return out
}

type qrBlockGroup struct {
	count         int
	totalBytes    int
	dataCodewords int
}

// versionBlockSpecs maps [version][ecl] (ecl: 0=Low, 1=Medium, 2=High, 3=Highest)
// to ISO/IEC 18004 error correction block definitions for Versions 1..10.
var versionBlockSpecs = [maxQRVersion + 1][4][]qrBlockGroup{
	{},
	// Version 1
	{
		{{1, 26, 19}},
		{{1, 26, 16}},
		{{1, 26, 13}},
		{{1, 26, 9}},
	},
	// Version 2
	{
		{{1, 44, 34}},
		{{1, 44, 28}},
		{{1, 44, 22}},
		{{1, 44, 16}},
	},
	// Version 3
	{
		{{1, 70, 55}},
		{{1, 70, 44}},
		{{2, 35, 17}},
		{{2, 35, 13}},
	},
	// Version 4
	{
		{{1, 100, 80}},
		{{2, 50, 32}},
		{{2, 50, 24}},
		{{4, 25, 9}},
	},
	// Version 5
	{
		{{1, 134, 108}},
		{{2, 67, 43}},
		{{2, 33, 15}, {2, 34, 16}},
		{{2, 33, 11}, {2, 34, 12}},
	},
	// Version 6
	{
		{{2, 86, 68}},
		{{4, 43, 27}},
		{{4, 43, 19}},
		{{4, 43, 15}},
	},
	// Version 7
	{
		{{2, 98, 78}},
		{{4, 49, 31}},
		{{2, 32, 14}, {4, 33, 15}},
		{{4, 39, 13}, {1, 40, 14}},
	},
	// Version 8
	{
		{{2, 121, 97}},
		{{2, 60, 38}, {2, 61, 39}},
		{{4, 40, 18}, {2, 41, 19}},
		{{4, 40, 14}, {2, 41, 15}},
	},
	// Version 9
	{
		{{2, 146, 116}},
		{{3, 58, 36}, {2, 59, 37}},
		{{4, 36, 16}, {4, 37, 17}},
		{{4, 36, 12}, {4, 37, 13}},
	},
	// Version 10
	{
		{{2, 86, 68}, {2, 87, 69}},
		{{4, 69, 43}, {1, 70, 44}},
		{{6, 43, 19}, {2, 44, 20}},
		{{6, 43, 15}, {2, 44, 16}},
	},
}

func correctAndDeinterleave(raw []byte, spec []qrBlockGroup) ([]byte, error) {
	type blockBuf struct {
		data []byte
		ecc  []byte
	}
	var blocks []blockBuf
	expectedTotal := 0
	maxDataLen := 0
	ecLen := 0
	for _, g := range spec {
		ecLen = g.totalBytes - g.dataCodewords
		if g.dataCodewords > maxDataLen {
			maxDataLen = g.dataCodewords
		}
		for i := 0; i < g.count; i++ {
			expectedTotal += g.totalBytes
			blocks = append(blocks, blockBuf{
				data: make([]byte, g.dataCodewords),
				ecc:  make([]byte, ecLen),
			})
		}
	}
	if len(raw) < expectedTotal {
		return nil, errors.New("insufficient codewords")
	}

	pos := 0
	for col := 0; col < maxDataLen; col++ {
		for b := range blocks {
			if col < len(blocks[b].data) {
				blocks[b].data[col] = raw[pos]
				pos++
			}
		}
	}
	for col := 0; col < ecLen; col++ {
		for b := range blocks {
			blocks[b].ecc[col] = raw[pos]
			pos++
		}
	}

	dec := rs.NewDecoder(rs.QRCodeField256)
	var data []byte
	for b := range blocks {
		if _, err := dec.Decode(blocks[b].data, blocks[b].ecc); err != nil {
			return nil, err
		}
		data = append(data, blocks[b].data...)
	}
	return data, nil
}

const alphanumericAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:"

type bitReader struct {
	data      []byte
	bytePos   int
	bitOffset int
}

func (r *bitReader) remaining() int {
	return (len(r.data)-r.bytePos)*8 - r.bitOffset
}

func (r *bitReader) readBits(n int) (int, error) {
	if n < 0 || n > 31 || n > r.remaining() {
		return 0, errors.New("bitstream truncated")
	}
	val := 0
	for n > 0 {
		avail := 8 - r.bitOffset
		take := n
		if take > avail {
			take = avail
		}
		shift := avail - take
		mask := (1 << take) - 1
		chunk := (int(r.data[r.bytePos]) >> shift) & mask
		val = (val << take) | chunk
		n -= take
		r.bitOffset += take
		if r.bitOffset == 8 {
			r.bitOffset = 0
			r.bytePos++
		}
	}
	return val, nil
}

func charCountBits(version, mode int) int {
	switch mode {
	case 1: // Numeric
		if version <= 9 {
			return 10
		}
		return 12
	case 2: // Alphanumeric
		if version <= 9 {
			return 9
		}
		return 11
	case 4: // Byte
		if version <= 9 {
			return 8
		}
		return 16
	default:
		return 0
	}
}

func decodeBitstream(data []byte, version int) (string, error) {
	br := &bitReader{data: data}
	var out strings.Builder

	for br.remaining() >= 4 {
		mode, err := br.readBits(4)
		if err != nil {
			return "", err
		}
		if mode == 0 {
			break
		}
		switch mode {
		case 1: // Numeric
			count, err := br.readBits(charCountBits(version, mode))
			if err != nil {
				return "", err
			}
			for count >= 3 {
				v, err := br.readBits(10)
				if err != nil || v >= 1000 {
					return "", errors.New("invalid numeric triple")
				}
				fmt.Fprintf(&out, "%03d", v)
				count -= 3
			}
			switch count {
			case 2:
				v, err := br.readBits(7)
				if err != nil || v >= 100 {
					return "", errors.New("invalid numeric pair")
				}
				fmt.Fprintf(&out, "%02d", v)
			case 1:
				v, err := br.readBits(4)
				if err != nil || v >= 10 {
					return "", errors.New("invalid numeric digit")
				}
				fmt.Fprintf(&out, "%d", v)
			}

		case 2: // Alphanumeric
			count, err := br.readBits(charCountBits(version, mode))
			if err != nil {
				return "", err
			}
			for count >= 2 {
				v, err := br.readBits(11)
				if err != nil || v >= 45*45 {
					return "", errors.New("invalid alphanumeric pair")
				}
				out.WriteByte(alphanumericAlphabet[v/45])
				out.WriteByte(alphanumericAlphabet[v%45])
				count -= 2
			}
			if count == 1 {
				v, err := br.readBits(6)
				if err != nil || v >= 45 {
					return "", errors.New("invalid alphanumeric char")
				}
				out.WriteByte(alphanumericAlphabet[v])
			}

		case 4: // Byte
			count, err := br.readBits(charCountBits(version, mode))
			if err != nil {
				return "", err
			}
			for i := 0; i < count; i++ {
				b, err := br.readBits(8)
				if err != nil {
					return "", err
				}
				out.WriteByte(byte(b))
			}

		case 7: // ECI
			first, err := br.readBits(8)
			if err != nil {
				return "", err
			}
			switch {
			case first&0x80 == 0:
				// Single-byte ECI assignment.
			case first&0xc0 == 0x80:
				if _, err := br.readBits(8); err != nil {
					return "", err
				}
			case first&0xe0 == 0xc0:
				if _, err := br.readBits(16); err != nil {
					return "", err
				}
			default:
				return "", errors.New("invalid ECI designator")
			}

		default:
			return "", fmt.Errorf("unsupported QR mode %d", mode)
		}
	}

	result := strings.TrimSpace(out.String())
	if result == "" {
		return "", errors.New("empty QR payload")
	}
	return result, nil
}

func decodeWithTuotooNormalized(img image.Image) (result string, err error) {
	defer func() {
		if r := recover(); r != nil {
			result = ""
			err = fmt.Errorf("tuotoo panic: %v", r)
		}
	}()

	const border = 24
	b := img.Bounds()
	canvas := image.NewRGBA(image.Rect(0, 0, b.Dx()+2*border, b.Dy()+2*border))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(border, border, border+b.Dx(), border+b.Dy()), img, b.Min, draw.Over)

	var buf bytes.Buffer
	if encodeErr := png.Encode(&buf, canvas); encodeErr != nil {
		return "", encodeErr
	}
	mat, decErr := qrcode.Decode(&buf)
	if decErr != nil {
		return "", decErr
	}
	text := strings.TrimSpace(mat.Content)
	if text == "" {
		return "", errors.New("empty tuotoo decode result")
	}
	return text, nil
}

func boolBit(b bool) uint16 {
	if b {
		return 1
	}
	return 0
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
