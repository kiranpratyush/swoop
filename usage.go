package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"swoop/internal/model"
)

// idle is how long without a request ends a stretch of use.
const idle = 5 * time.Minute

// usageReport sums up the history: what was spent, and what a long day would come to.
func usageReport(w io.Writer, es []entry, now time.Time) error {
	defer timeReport(w, es, now)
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

// timeReport says where the time of the last week's requests went, whichever model did them.
func timeReport(w io.Writer, es []entry, now time.Time) {
	var sum model.Waits
	var each []float64
	total := 0.0
	for _, e := range es {
		if e.Waits == nil || e.Waits.Turns == 0 || e.At.Before(now.Add(-7*24*time.Hour)) {
			continue
		}
		x := e.Waits
		each, total = append(each, e.Seconds), total+e.Seconds
		sum.Model, sum.Acting, sum.Waiting, sum.Paused = sum.Model+x.Model, sum.Acting+x.Acting, sum.Waiting+x.Waiting, sum.Paused+x.Paused
		sum.Asked, sum.Planner = sum.Asked+x.Asked, sum.Planner+x.Planner
		sum.Turns, sum.Failed, sum.Same, sum.Retried = sum.Turns+x.Turns, sum.Failed+x.Failed, sum.Same+x.Same, sum.Retried+x.Retried
	}
	if total == 0 {
		return
	}
	slices.Sort(each)
	n, part := float64(len(each)), func(f float64) float64 { return 100 * f / total }
	fmt.Fprintf(w, "Time in the last 7 days: %d requests, half of them within %.1f s, %.1f turns each.\n", len(each), each[len(each)/2], float64(sum.Turns)/n)
	fmt.Fprintf(w, "  %.0f%% model, %.0f%% acting (%.0f%% in the wait action, %.0f%% until you allowed something), %.0f%% waiting for the planner, %.0f%% paused in jobs that go on, %.0f%% other.\n",
		part(sum.Model), part(sum.Acting), part(sum.Waiting), part(sum.Asked), part(sum.Planner), part(sum.Paused), max(0, 100-part(sum.Model+sum.Acting+sum.Planner+sum.Paused)))
	fmt.Fprintf(w, "  Turns in which an action failed: %d; that changed nothing: %d; that tried the same again after that: %d.\n", sum.Failed, sum.Same, sum.Retried)
}
