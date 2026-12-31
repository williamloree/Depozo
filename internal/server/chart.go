package server

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/williamloree/depozo/internal/ci"
)

// chart is one line over time, drawn here: the page needs no library.
type chart struct {
	Title, Unit    string
	Line, Area     string // SVG paths in a box of 1000 by 100
	Now, High, Top string
	From, To       int64
	Data           string // [[seconds, value], …] for the pointer
	Scale          float64
	Rows           []chartRow
}

type chartRow struct {
	At    int64
	Value string
}

func show(unit string, v float64) string {
	if unit == "percent" {
		return fmt.Sprintf("%.1f %%", v)
	}
	return size(int64(v))
}

// roundUp gives a scale that people can read: 1, 2 or 5 followed by zeros.
func roundUp(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 5} {
		if v <= m*p {
			return m * p
		}
	}
	return 10 * p
}

func newChart(title, unit string, top float64, points []ci.Point, get func(ci.Point) float64, from, to, step int64) chart {
	c := chart{Title: title, Unit: unit, From: from, To: to}
	if len(points) == 0 {
		return c
	}
	high := 0.0
	for _, p := range points {
		high = max(high, get(p))
	}
	if top < high || top == 0 {
		if top = roundUp(high); unit == "byte" {
			const mb = 1 << 20
			top = roundUp(high/mb) * mb
		}
	}
	var line, area strings.Builder
	data := make([][2]float64, len(points))
	var last int64
	start := ""
	x := func(at int64) string { return fmt.Sprintf("%.1f", max(0, float64(at-from))/float64(to-from)*1000) }
	for i, p := range points {
		v := get(p)
		data[i] = [2]float64{float64(p.At), math.Round(v*100) / 100}
		at := fmt.Sprintf("%s %.1f", x(p.At), 100-v/top*100)
		if i == 0 || p.At-last > 3*step { // nothing was measured in between: leave a hole
			if i > 0 {
				fmt.Fprintf(&area, "L%s 100Z", x(last))
			}
			start = "M"
			fmt.Fprintf(&area, "M%s 100L%s", x(p.At), at)
		} else {
			start = "L"
			fmt.Fprintf(&area, "L%s", at)
		}
		line.WriteString(start + at)
		if start == "M" {
			line.WriteString("h0") // a lone measure shows as a dot
		}
		last = p.At
	}
	fmt.Fprintf(&area, "L%s 100Z", x(last))
	b, _ := json.Marshal(data)
	c.Line, c.Area, c.Data, c.Scale = line.String(), area.String(), string(b), top
	c.Now, c.High, c.Top = show(unit, get(points[len(points)-1])), show(unit, high), show(unit, top)
	for i := 0; i < len(points); i += max(1, len(points)/24) {
		c.Rows = append(c.Rows, chartRow{points[i].At, show(unit, get(points[i]))})
	}
	return c
}
