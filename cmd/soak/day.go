package main

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/status"

	"github.com/Siddhesh-source/seki/internal/bound"
	"github.com/Siddhesh-source/seki/internal/load"
)

// day collects what happens, in parts.
type day struct {
	admin []string

	mu    sync.Mutex
	now   *hour
	hours []*hour
}

type hour struct {
	Began      time.Time   `json:"began"`
	Nodes      [nodes]node `json:"nodes"`
	Violations []string    `json:"violations"`

	admitted map[string][]bound.Admission
}

type node struct {
	Sent  int                `json:"sent"`
	Right int                `json:"right_and_in_time"`
	Late  int                `json:"late"`
	Wrong map[string]int     `json:"errors"`
	P50   float64            `json:"p50_ms"`
	P99   float64            `json:"p99_ms"`
	Uses  map[string]float64 `json:"uses"` // the median of the part

	took    []time.Duration
	samples map[string][]float64
}

func newHour() *hour {
	h := &hour{Began: time.Now(), Violations: []string{}, admitted: map[string][]bound.Admission{}}
	for i := range h.Nodes {
		h.Nodes[i] = node{Wrong: map[string]int{}, Uses: map[string]float64{}, samples: map[string][]float64{}}
	}
	return h
}

func (d *day) note(due, done time.Time, a load.Answer, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.now == nil {
		d.now = newHour()
	}
	n := &d.now.Nodes[a.Key[0]-'0']
	took := done.Sub(due)
	n.Sent++
	n.took = append(n.took, took)
	switch {
	case err != nil:
		n.Wrong[status.Convert(err).Code().String()]++
	case a.Degraded:
		n.Wrong["degraded"]++
	case took > patience:
		n.Late++
	default:
		n.Right++
	}
	// An answer that did not come may have been counted, but it admitted nobody.
	if key, busy := strings.CutPrefix(a.Key[1:], "busy"); busy && err == nil && a.Admitted {
		d.now.admitted[key] = append(d.now.admitted[key], bound.Admission{At: a.At, Cost: 1})
	}
}

// watch reads the nodes, and ends a part when it is over. The last one ends
// with ctx.
func (d *day) watch(ctx context.Context, part time.Duration) error {
	sample, next := time.NewTicker(max(part/60, 100*time.Millisecond)), time.NewTicker(part)
	defer sample.Stop()
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return d.end()
		case <-next.C:
			if len(d.hours) < hours-1 {
				if err := d.end(); err != nil {
					return err
				}
			}
		case <-sample.C:
			for i, admin := range d.admin {
				uses, err := read(ctx, admin)
				if ctx.Err() != nil {
					break
				}
				if err != nil {
					return err
				}
				d.mu.Lock()
				if d.now != nil {
					for what, v := range uses {
						d.now.Nodes[i].samples[what] = append(d.now.Nodes[i].samples[what], v)
					}
				}
				d.mu.Unlock()
			}
		}
	}
}

func (d *day) end() error {
	d.mu.Lock()
	h := d.now
	d.now = nil
	d.mu.Unlock()
	if h == nil {
		return nil
	}
	for i := range h.Nodes {
		n := &h.Nodes[i]
		slices.Sort(n.took)
		if k := len(n.took); k > 0 {
			n.P50, n.P99 = n.took[k/2].Seconds()*1000, n.took[k*99/100].Seconds()*1000
		}
		for what, all := range n.samples {
			slices.Sort(all)
			n.Uses[what] = all[len(all)/2]
		}
		n.took, n.samples = nil, nil
	}
	for key, a := range h.admitted {
		v, found, err := bound.Check(a, bound.Rate{Burst: limit, Interval: 1e6 / limit, Slack: timeout.Microseconds()})
		if err != nil {
			return err
		}
		if found {
			h.Violations = append(h.Violations, key+": "+v.String())
		}
	}
	h.admitted = nil
	d.hours = append(d.hours, h)
	// If the computer stops in the night, what is known until then stays.
	return json.NewEncoder(os.Stdout).Encode(h)
}

// available is the share of decisions that were right and in time, by node.
func (d *day) available() []float64 {
	var all []float64
	for i := range nodes {
		sent, right := 0, 0
		for _, h := range d.hours {
			sent, right = sent+h.Nodes[i].Sent, right+h.Nodes[i].Right
		}
		all = append(all, float64(right)/float64(max(sent, 1)))
	}
	return all
}

// growth compares the last part with the first, by node.
func (d *day) growth() []float64 {
	var all []float64
	for i := range nodes {
		all = append(all, d.hours[len(d.hours)-1].Nodes[i].Uses[memory]/d.hours[0].Nodes[i].Uses[memory]-1)
	}
	return all
}
