package server

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// chart is drawn here: the page needs no library.
type chart struct {
	Title, About, Unit string
	Series             []series
	Stacked            bool // each line stands on the one before
	Scale              float64
	Top, Half          string
	Now, High          string
	From, To           int64
	Data, Names        string // [[seconds, value, …], …] for the pointer, and what the values are
	Ticks              []int64
	Rows               []chartRow
}

type series struct {
	Name       string
	Slot       int    // its colour, 0 for the rest
	Line, Area string // SVG paths in a box of 1000 by 100
	Now        string
	v          []float64
}

type chartRow struct {
	At     int64
	Values []string
}

func show(unit string, v float64) string {
	switch unit {
	case "percent":
		return fmt.Sprintf("%.1f %%", v)
	case "rate":
		return size(int64(v)) + "/s"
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

// newChart draws the values of each series at the given times. A scale of 0 follows them.
func newChart(c chart, p span, at []int64, list []series) chart {
	c.From, c.To, c.Series = p.From, p.To, list
	if len(at) == 0 {
		c.Series = nil
		return c
	}
	high, now := 0.0, 0.0
	for i := range at {
		sum := 0.0
		for _, s := range list {
			if c.Stacked {
				sum += s.v[i]
			} else {
				sum = max(sum, s.v[i])
			}
		}
		high, now = max(high, sum), sum
	}
	if c.Scale < high || c.Scale == 0 {
		unit := 1.0
		if c.Unit != "percent" {
			for unit = 1 << 10; unit*1024 <= high; unit *= 1024 {
			}
		}
		c.Scale = roundUp(high/unit) * unit
	}
	x := func(i int) string {
		return fmt.Sprintf("%.1f", max(0, float64(at[i]-p.From))/float64(p.To-p.From)*1000)
	}
	base, names := make([]float64, len(at)), make([]string, len(list))
	for n := range list {
		s := &list[n]
		names[n] = s.Name
		y := func(i int, v float64) string { return fmt.Sprintf("%s %.1f", x(i), 100-v/c.Scale*100) }
		var line, area strings.Builder
		first := 0
		for i := range at {
			sum := base[i] + s.v[i]
			if i == 0 || at[i]-at[i-1] > 3*p.Step { // nothing was measured in between: leave a hole
				first = i
				line.WriteString("M" + y(i, sum) + "h0") // a lone measure shows as a dot
				area.WriteString("M" + y(i, sum))
			} else {
				line.WriteString("L" + y(i, sum))
				area.WriteString("L" + y(i, sum))
			}
			if i == len(at)-1 || at[i+1]-at[i] > 3*p.Step {
				for j := i; j >= first; j-- {
					area.WriteString("L" + y(j, base[j]))
				}
				area.WriteString("Z")
			}
		}
		if c.Stacked {
			for i := range at {
				base[i] += s.v[i]
			}
		}
		s.Line, s.Area, s.Now = line.String(), area.String(), show(c.Unit, s.v[len(at)-1])
	}
	data := make([][]float64, len(at))
	for i, t := range at {
		data[i] = []float64{float64(t)}
		for _, s := range list {
			data[i] = append(data[i], math.Round(s.v[i]*100)/100)
		}
		if i%max(1, len(at)/24) == 0 {
			r := chartRow{At: t}
			for _, s := range list {
				r.Values = append(r.Values, show(c.Unit, s.v[i]))
			}
			c.Rows = append(c.Rows, r)
		}
	}
	b, _ := json.Marshal(data)
	c.Data = string(b)
	b, _ = json.Marshal(names)
	c.Names = string(b)
	c.Now, c.High, c.Top, c.Half = show(c.Unit, now), show(c.Unit, high), show(c.Unit, c.Scale), show(c.Unit, c.Scale/2)
	for i := range int64(5) {
		c.Ticks = append(c.Ticks, p.From+(p.To-p.From)*i/4)
	}
	return c
}
