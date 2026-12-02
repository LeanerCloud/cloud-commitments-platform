package api

import (
	"math"
	"time"
)

// planCashFlowStep is the O7 state after one step.
type planCashFlowStep struct {
	RecurringMonthly *float64
	FirstExpiry      *time.Time
}

// planCashFlow holds the O7 metrics. Cash basis by design: it ignores the
// amortizeUpfront setting. Every field is nil when the sums are not ok or any
// money field is missing; nothing is reconstructed.
type planCashFlow struct {
	BreakEven   *time.Time
	FirstExpiry *time.Time
	Steps       []planCashFlowStep
}

type cashPurchase struct {
	at      time.Time
	end     time.Time
	upfront float64
	// saving is covered on-demand minus recurring, per month.
	saving float64
	months int
}

// cashFlowFor derives the metrics from the bought recs and step dates only.
// Per-step figures count only commitments still running on that step's date.
func cashFlowFor(sums planPreviewSums) planCashFlow {
	out := planCashFlow{Steps: make([]planCashFlowStep, len(sums.Steps))}
	if !cashFlowComputable(sums) {
		return out
	}
	var all []stepPurchase
	for i := range sums.Steps {
		st := &sums.Steps[i]
		if st.NoPurchase == reasonNone {
			added, ok := stepPurchases(st)
			if !ok {
				return planCashFlow{Steps: make([]planCashFlowStep, len(sums.Steps))}
			}
			all = append(all, added...)
		}
		recurring, expiry := heldAt(all, dateOnly(st.Date))
		r := math.Round(recurring*100) / 100
		out.Steps[i] = planCashFlowStep{RecurringMonthly: &r, FirstExpiry: expiry}
	}
	buys := make([]cashPurchase, len(all))
	for i, p := range all {
		buys[i] = p.cashPurchase
		if out.FirstExpiry == nil || p.end.Before(*out.FirstExpiry) {
			e := p.end
			out.FirstExpiry = &e
		}
	}
	out.BreakEven = breakEvenDate(buys)
	return out
}

// heldAt is the monthly recurring cost and earliest expiry of the purchases still running on at.
func heldAt(all []stepPurchase, at time.Time) (recurring float64, expiry *time.Time) {
	for _, p := range all {
		if !p.end.After(at) {
			continue
		}
		recurring += p.recurring
		if expiry == nil || p.end.Before(*expiry) {
			e := p.end
			expiry = &e
		}
	}
	return recurring, expiry
}

type stepPurchase struct {
	cashPurchase
	recurring float64
}

// stepPurchases is false when a rec lacks the prices the sums already required.
func stepPurchases(st *planPreviewStepSums) ([]stepPurchase, bool) {
	var out []stepPurchase
	for j := range st.Bought {
		rec := &st.Bought[j]
		od, ok := rec.OnDemandBaseline()
		if !ok || rec.MonthlyCost == nil {
			return nil, false
		}
		at := dateOnly(st.Date)
		p := cashPurchase{at: at, months: rec.Term * 12, upfront: rec.UpfrontCost, saving: od - *rec.MonthlyCost}
		p.end = addMonths(at, p.months)
		out = append(out, stepPurchase{p, *rec.MonthlyCost})
	}
	return out, true
}

func cashFlowComputable(sums planPreviewSums) bool {
	if sums.Status != amountOK {
		return false
	}
	for i := range sums.Steps {
		s := &sums.Steps[i]
		if s.CommitmentMonthly == nil || s.OnDemandMonthly == nil || s.Upfront == nil {
			return false
		}
	}
	return true
}

// breakEvenDate walks a monthly grid from the first purchase to the last term
// end and returns the first date from which the running net stays at least zero, counting
// whole calendar months from each purchase's own date. When nothing has been
// paid yet, it needs a positive saving instead, so a no-upfront plan that
// costs more than on-demand never breaks even.
func breakEvenDate(buys []cashPurchase) *time.Time {
	if len(buys) == 0 {
		return nil
	}
	start, last := buys[0].at, buys[0].end
	for _, b := range buys {
		if b.at.Before(start) {
			start = b.at
		}
		if b.end.After(last) {
			last = b.end
		}
	}
	var from *time.Time
	for k := 0; ; k++ {
		g := addMonths(start, k)
		if g.After(last) {
			return from
		}
		switch {
		case !brokenEven(buys, g):
			from = nil
		case from == nil:
			from = &g
		}
	}
}

func brokenEven(buys []cashPurchase, g time.Time) bool {
	var net, paid, saving float64
	for _, b := range buys {
		if b.at.After(g) {
			continue
		}
		paid += b.upfront
		net += float64(min(wholeMonths(b.at, g), b.months))*b.saving - b.upfront
		saving += b.saving
	}
	cents := math.Round(net * 100)
	return (paid > 0 || saving > 0 || cents > 0) && cents >= 0
}

// wholeMonths is how many calendar months have fully elapsed from from to g.
func wholeMonths(from, g time.Time) int {
	n := (g.Year()-from.Year())*12 + int(g.Month()) - int(from.Month())
	for n > 0 && addMonths(from, n).After(g) {
		n--
	}
	return n
}

// addMonths adds calendar months and clamps to the month end (Jan 31 + 1 month = Feb 28).
func addMonths(d time.Time, n int) time.Time {
	first := time.Date(d.Year(), d.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(d.Day(), last), 0, 0, 0, 0, time.UTC)
}

func dateOnly(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
