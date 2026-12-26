package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"time"
)

// idle is how long without a request ends a stretch of use.
const idle = 5 * time.Minute

// usageReport sums up the history: what was spent, and what a long day would come to.
func usageReport(w io.Writer, es []entry, now time.Time) error {
	es = slices.DeleteFunc(slices.Clone(es), func(e entry) bool { return e.Cost == nil })
	if len(es) == 0 {
		fmt.Fprintln(w, "Nothing recorded yet. Costs are noted from this version on, with each request that used a model.")
		return nil
	}
	fmt.Fprintf(w, "%-12s %9s %9s %11s\n", "", "requests", "in use", "list price")
	for _, span := range []struct {
		name string
		from time.Time
	}{{"last 24 h", now.Add(-24 * time.Hour)}, {"last 7 days", now.Add(-7 * 24 * time.Hour)}, {"all", time.Time{}}} {
		n, active, total := 0, time.Duration(0), 0.0
		models := map[string]float64{}
		var end time.Time
		for _, e := range es {
			if e.At.Before(span.from) {
				continue
			}
			n++
			took := time.Duration(e.Seconds * float64(time.Second))
			if gap := e.At.Sub(end); !end.IsZero() && gap > 0 && gap < idle {
				active += gap
			}
			active += took
			end = e.At.Add(took)
			for m, d := range e.Cost {
				models[m] += d
				total += d
			}
		}
		fmt.Fprintf(w, "%-12s %9d %9s %10.2f$\n", span.name, n, active.Round(time.Minute), total)
		if span.name != "all" {
			continue
		}
		for _, m := range slices.Sorted(maps.Keys(models)) {
			fmt.Fprintf(w, "  %-28s %.4f$ per request\n", m, models[m]/float64(n))
		}
		if active > 10*time.Minute { // less says little
			fmt.Fprintf(w, "At this pace, 10 hours come to about %.2f$.\n", total/active.Hours()*10)
		}
	}
	if l := es[len(es)-1].Limits; l != nil && l.Hours5+l.Week > 0 {
		fmt.Fprintf(w, "Claude plan at %s: %.0f%% of the 5-hour limit and %.0f%% of the week's used, by everything you use Claude for.\n",
			es[len(es)-1].At.Local().Format("Mon 15:04"), l.Hours5*100, l.Week*100)
	}
	return nil
}
