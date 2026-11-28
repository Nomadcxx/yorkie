package main

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"

	"github.com/Nomadcxx/yorkie"
	terminal "github.com/charmbracelet/x/ansi"
)

// The welcome header reveals itself the way sysc-greet's installer does:
// beams sweep across the block art, rows and columns at their own speeds,
// each cell lighting up from grey to teal as a sweep passes, then a diagonal
// wipe brings every cell to full colour and holds. Plain foreground SGR,
// one pass, no loop; beamMaxTicks caps the run so it always settles.

const (
	beamMaxTicks = 40 // roughly two seconds at the model's tick rate
	beamGlow     = 6  // ticks a swept cell stays bright before fading
)

// beam phases.
const (
	beamSweeping = iota
	beamWiping
	beamHolding
)

// dim and lit ends of the sweep gradient, and the two final colours.
var (
	beamDim  = [3]int{88, 88, 88}
	beamTeal = [3]int{95, 215, 215}
	beamLit  = [3]int{95, 215, 215}
	beamWarm = [3]int{175, 135, 255}
)

// artRows is the header art without colours, one padded row each.
func artRows() []string {
	return strings.Split(strings.TrimRight(terminal.Strip(yorkie.HeaderArt()), "\n"), "\n")
}

// beamCell is one glyph of the art.
type beamCell struct {
	r    rune
	x, y int
	glow int  // counts down after a sweep passes; -1 before the first touch
	lit  bool // brightened by the final wipe
}

// beamSweep walks a row or a column at its own speed.
type beamSweep struct {
	cells   []int
	acc     float64 // distance travelled
	head    int     // next cell to light
	speed   float64
	started bool
	done    bool
}

// beams is the reveal state for one header block.
type beams struct {
	width, height int
	cells         []beamCell
	grid          []int // height*width, index into cells or -1
	rows, cols    []beamSweep
	diags         [][]int
	phase         int
	diag          int
	ticks         int
	wake          int
	rng           *rand.Rand
}

// newBeams centres the art in width and prepares the sweeps. The seed only
// picks speeds and directions; the final frame is the same for every seed.
func newBeams(rows []string, width int, seed int64) *beams {
	block := 0
	for _, row := range rows {
		block = max(block, len([]rune(row)))
	}
	width = max(width, block)
	b := &beams{
		width:  width,
		height: len(rows),
		rng:    rand.New(rand.NewSource(seed)),
	}
	b.grid = make([]int, width*b.height)
	for i := range b.grid {
		b.grid[i] = -1
	}
	start := (width - block) / 2
	byRow := make([][]int, b.height)
	byCol := make([][]int, block)
	byDiag := make(map[int][]int)
	for y, row := range rows {
		for x, r := range []rune(row) {
			if r == ' ' {
				continue
			}
			i := len(b.cells)
			b.cells = append(b.cells, beamCell{r: r, x: start + x, y: y, glow: -1})
			b.grid[y*width+start+x] = i
			byRow[y] = append(byRow[y], i)
			byCol[x] = append(byCol[x], i)
			byDiag[start+x+y] = append(byDiag[start+x+y], i)
		}
	}
	for _, idx := range byRow {
		b.rows = append(b.rows, b.newSweep(idx, 1.8, 3.5))
	}
	for _, idx := range byCol {
		b.cols = append(b.cols, b.newSweep(idx, 0.9, 1.6))
	}
	keys := make([]int, 0, len(byDiag))
	for k := range byDiag {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	for _, k := range keys {
		b.diags = append(b.diags, byDiag[k])
	}
	return b
}

// newSweep reverses half the sweeps so beams cross in both directions.
func (b *beams) newSweep(cells []int, lo, hi float64) beamSweep {
	if b.rng.Intn(2) == 0 {
		for i, j := 0, len(cells)-1; i < j; i, j = i+1, j-1 {
			cells[i], cells[j] = cells[j], cells[i]
		}
	}
	return beamSweep{cells: cells, speed: lo + b.rng.Float64()*(hi-lo)}
}

// done reports whether the reveal has reached its held final frame.
func (b *beams) done() bool { return b.phase == beamHolding }

// tick advances the reveal one frame and settles on its own.
func (b *beams) tick() {
	if b.done() {
		return
	}
	b.ticks++
	if b.ticks >= beamMaxTicks {
		b.finish()
		return
	}
	switch b.phase {
	case beamSweeping:
		if b.wake == 0 {
			b.wakeSweeps()
			b.wake = 2
		} else {
			b.wake--
		}
		lively := false
		for i := range b.rows {
			if b.advance(&b.rows[i]) {
				lively = true
			}
		}
		for i := range b.cols {
			if b.advance(&b.cols[i]) {
				lively = true
			}
		}
		for i := range b.cells {
			if b.cells[i].glow > 0 {
				b.cells[i].glow--
			}
		}
		if !lively {
			b.phase = beamWiping
		}
	case beamWiping:
		for n := 0; n < 3 && b.diag < len(b.diags); n++ {
			for _, i := range b.diags[b.diag] {
				b.cells[i].lit = true
				b.cells[i].glow = -1
			}
			b.diag++
		}
		if b.diag >= len(b.diags) {
			b.phase = beamHolding
		}
	}
}

// advance steps one sweep, lighting the cells it passes. It reports whether
// any work is left in this or future ticks.
func (b *beams) advance(s *beamSweep) bool {
	if !s.started {
		return true
	}
	if s.done {
		return false
	}
	s.acc += s.speed
	for s.head < len(s.cells) && float64(s.head) < s.acc {
		b.cells[s.cells[s.head]].glow = beamGlow
		s.head++
	}
	if s.head >= len(s.cells) {
		s.done = true
	}
	return !s.done
}

// wakeSweeps starts a few idle sweeps per round, rows and columns alike.
func (b *beams) wakeSweeps() {
	for n := 0; n < 3; n++ {
		if idle := b.unstarted(b.rows); len(idle) > 0 {
			b.rows[idle[b.rng.Intn(len(idle))]].started = true
		}
		if idle := b.unstarted(b.cols); len(idle) > 0 {
			b.cols[idle[b.rng.Intn(len(idle))]].started = true
		}
	}
}

func (b *beams) unstarted(sweeps []beamSweep) []int {
	var idle []int
	for i := range sweeps {
		if !sweeps[i].started {
			idle = append(idle, i)
		}
	}
	return idle
}

// finish jumps straight to the held final frame.
func (b *beams) finish() {
	for i := range b.cells {
		b.cells[i].lit = true
		b.cells[i].glow = -1
	}
	b.phase = beamHolding
}

// frame paints the reveal as width-wide rows; unseen cells read as space.
func (b *beams) frame() string {
	var out strings.Builder
	for y := 0; y < b.height; y++ {
		for x := 0; x < b.width; x++ {
			i := b.grid[y*b.width+x]
			if i < 0 {
				out.WriteByte(' ')
				continue
			}
			out.WriteString(b.paint(b.cells[i]))
		}
		if y < b.height-1 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// paint colours one cell: grey fading to teal along the trail, and the
// held final colours once the wipe passed, deterministic by position.
func (b *beams) paint(c beamCell) string {
	switch {
	case c.lit:
		colour := beamLit
		if (c.x+c.y)%4 == 0 {
			colour = beamWarm
		}
		return sgrRGB(colour, c.r)
	case c.glow > 0:
		t := float64(c.glow) / beamGlow
		return sgrRGB(beamMix(t), c.r)
	default:
		return " "
	}
}

// beamMix fades from the lit teal back towards dim grey.
func beamMix(t float64) [3]int {
	return [3]int{
		beamDim[0] + int(t*float64(beamTeal[0]-beamDim[0])),
		beamDim[1] + int(t*float64(beamTeal[1]-beamDim[1])),
		beamDim[2] + int(t*float64(beamTeal[2]-beamDim[2])),
	}
}

func sgrRGB(colour [3]int, r rune) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%c\x1b[0m", colour[0], colour[1], colour[2], r)
}
