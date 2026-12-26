package main

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/Siddhesh-source/seki/internal/bound"
	"github.com/Siddhesh-source/seki/internal/load"
	pb "github.com/Siddhesh-source/seki/sdk/go/sekiv1"
)

const (
	rate        = 500 // requests a second
	keys        = 5   // each gets twice what its limit allows
	limit       = 50  // a second, as in values.yaml
	connections = 16
	patience    = time.Second
)

// result is the raw output.
type result struct {
	Steps      []*step  `json:"steps"`
	Admitted   int      `json:"admitted"`
	Violations []string `json:"violations"`
}

type step struct {
	Name     string         `json:"name"`
	Seconds  float64        `json:"seconds"`
	Sent     int            `json:"sent"`
	Failed   int            `json:"failed"` // no answer, or a degraded one
	Why      map[string]int `json:"why"`
	Outage   float64        `json:"seconds_from_the_first_to_the_last_failure"`
	P50, P99 float64        // in ms

	began, first, last time.Time
	took               []time.Duration
}

type running struct {
	mu       sync.Mutex
	steps    []*step
	admitted map[string][]bound.Admission
	cancel   func()
	done     chan struct{}
}

// start sends load until stop.
func start(ctx context.Context, address, token string) (*running, error) {
	ctx, cancel := context.WithCancel(ctx)
	r := &running{admitted: map[string][]bound.Admission{}, cancel: cancel, done: make(chan struct{})}
	r.step("start")
	var nodes []pb.DecisionServiceClient
	for range connections {
		conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 10 * time.Second, Timeout: 3 * time.Second})) // as the SDK
		if err != nil {
			cancel()
			return nil, err
		}
		context.AfterFunc(ctx, func() { conn.Close() })
		nodes = append(nodes, pb.NewDecisionServiceClient(conn))
	}
	signed := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	began := time.Now()
	go func() {
		defer close(r.done)
		_, _ = load.Run(signed, load.Plan{Rate: rate, Duration: time.Hour, Workers: 4 * rate, Timeout: patience, Each: r.note}, nil,
			func(ctx context.Context, i int) (load.Answer, error) {
				key, sent := fmt.Sprint("key", i%keys), time.Since(began).Microseconds()
				d, err := nodes[i/keys%connections].Decide(ctx, &pb.DecideRequest{Descriptors: map[string]string{"hot": key}})
				if err != nil {
					return load.Answer{}, err
				}
				return load.Answer{Key: key, Admitted: d.Allowed, Degraded: d.Degraded, At: sent, Cost: 1}, nil
			})
	}()
	return r, nil
}

func (r *running) note(due, done time.Time, a load.Answer, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.steps[len(r.steps)-1]
	s.Sent++
	s.took = append(s.took, done.Sub(due))
	switch {
	case err != nil || a.Degraded:
		why := "degraded"
		if err != nil {
			why = status.Convert(err).Code().String()
		}
		s.Failed++
		s.Why[why]++
		if s.first.IsZero() {
			s.first = due
		}
		s.last = due
	case a.Admitted:
		r.admitted[a.Key] = append(r.admitted[a.Key], bound.Admission{At: a.At, Cost: 1})
	}
}

// step begins the next one.
func (r *running) step(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.steps) > 0 {
		r.steps[len(r.steps)-1].end()
	}
	r.steps = append(r.steps, &step{Name: name, Why: map[string]int{}, began: time.Now()})
}

func (s *step) end() {
	s.Seconds, s.Outage = time.Since(s.began).Seconds(), s.last.Sub(s.first).Seconds()
	slices.Sort(s.took)
	if n := len(s.took); n > 0 {
		s.P50, s.P99 = s.took[n/2].Seconds()*1000, s.took[n*99/100].Seconds()*1000
	}
}

func (r *running) stop() (*result, error) {
	r.step("end")
	r.cancel()
	<-r.done
	out := &result{Steps: r.steps[1 : len(r.steps)-1], Violations: []string{}}
	for key, a := range r.admitted {
		out.Admitted += len(a)
		v, found, err := bound.Check(a, bound.Rate{Burst: limit, Interval: 1e6 / limit, Slack: patience.Microseconds()})
		if err != nil {
			return nil, err
		}
		if found {
			out.Violations = append(out.Violations, key+": "+v.String())
		}
	}
	return out, nil
}

// verdict is what has to hold: no limit gives too much, and steps that are
// planned cost nobody an answer. Losing a machine does, but not for long.
func (r *result) verdict() error {
	if len(r.Violations) > 0 {
		return fmt.Errorf("limits gave too much: %v", r.Violations)
	}
	for _, s := range r.Steps {
		if s.Name == "lose a machine" {
			if s.Outage > 60 {
				return fmt.Errorf("a minute after a machine was lost, decisions still failed: %.0f s", s.Outage)
			}
		} else if s.Failed > 0 {
			return fmt.Errorf("%q: %d of %d decisions failed", s.Name, s.Failed, s.Sent)
		}
	}
	return nil
}
