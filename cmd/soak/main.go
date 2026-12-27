// Command soak is scenario A11: three nodes answer a steady load for a day, and
// have to do so as well at the end as at the beginning. It measures B23, the
// share of decisions that are right and in time, and B24, how much the memory
// of a node grows.
//
//	soak -redis ADDRESS [-seki PROGRAM]
//
// Each node counts as one run. Nothing is broken on purpose here; the other
// commands do that. Add -machine and -topology to write accepted results.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Siddhesh-source/seki/internal/evidence"
	"github.com/Siddhesh-source/seki/internal/load"
	"github.com/Siddhesh-source/seki/internal/rig"
	pb "github.com/Siddhesh-source/seki/sdk/go/sekiv1"
)

const (
	nodes    = 3
	hours    = 24 // parts of a run, whatever its length
	keys     = 5  // that ask for more than they get, and are checked
	limit    = 50 // of each of them, a second
	patience = 50 * time.Millisecond
	timeout  = time.Second
)

// Busy keys show whether a limit gives too much. All others are new after a
// while, as the users of a service are, and have to be forgotten.
const policies = `{"namespace":"bench","policies":[
	{"id":"busy","match":{"busy":"*"},"algorithm":{"type":"token_bucket","limit":50,"window":"1s","burst":50},
	 "profile":"standard","accounting":"compensated","on_failure":{"mode":"closed"}},
	{"id":"counter","match":{"counter":"*"},"algorithm":{"type":"sliding_window_counter","limit":20,"window":"1m"},
	 "profile":"standard","accounting":"compensated","on_failure":{"mode":"closed"}},
	{"id":"log","match":{"log":"*"},"algorithm":{"type":"sliding_window_log","limit":20,"window":"1m"},
	 "profile":"standard","accounting":"compensated","on_failure":{"mode":"closed"}}]}`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "soak:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	redis := flag.String("redis", "127.0.0.1:6390", "address of Redis")
	program := flag.String("seki", "", "the program of a release, instead of building it")
	length := flag.Duration("for", 24*time.Hour, "length")
	rate := flag.Int("rate", 1000, "decisions a second")
	machine := flag.String("machine", "", "CPU, cores, memory, system")
	topology := flag.String("topology", "", "what runs where")
	flag.Parse()
	runtime.GOMAXPROCS(4) // see D-033
	commit := ""
	if *machine != "" && *topology != "" {
		if *length < 24*time.Hour {
			return errors.New("a result needs 24 hours")
		}
		var err error
		if commit, err = evidence.Commit(); err != nil {
			return err
		}
	}
	r, err := rig.New(ctx, map[string]string{"bench": policies})
	if err != nil {
		return err
	}
	defer r.Close()
	r.Redis, r.Program = []string{*redis}, *program
	var d *day
	err = r.With(ctx, nodes, 2, func(n *rig.Nodes) error {
		d = &day{admin: n.Admin}
		watching, stop := context.WithCancel(ctx)
		defer stop()
		watched := make(chan error, 1)
		go func() { watched <- d.watch(watching, *length/hours) }()
		_, err := load.Run(n.Sign(ctx), load.Plan{Rate: *rate, Duration: *length, Workers: 1024, Timeout: timeout, Each: d.note}, nil, send(n))
		stop()
		return errors.Join(err, <-watched)
	})
	if err != nil {
		return err
	}
	available, growth := d.available(), d.growth()
	fmt.Printf("B23 %.6f\nB24 %.3f\n", available, growth)
	if err := d.verdict(available, growth); err != nil || commit == "" {
		return err
	}
	save := func(target string, runs []float64) error {
		return evidence.Save(evidence.Result{Target: target, Commit: commit, Machine: *machine, Topology: *topology,
			Command: "go run ./cmd/soak " + strings.Join(os.Args[1:], " "), Offered: float64(*rate), Runs: runs}, d.hours)
	}
	return errors.Join(save("B23", available), save("B24", growth))
}

// send asks the nodes in turn. The answer names its node also if it is an error.
func send(n *rig.Nodes) func(context.Context, int) (load.Answer, error) {
	began := time.Now()
	return func(ctx context.Context, i int) (load.Answer, error) {
		node, turn := i%nodes, i/nodes
		kind, key := "busy", fmt.Sprint(turn/2%keys)
		if turn%2 == 1 {
			kind, key = []string{"counter", "log"}[turn/2%2], fmt.Sprint(turn/5000, "-", turn%500)
		}
		a := load.Answer{Key: fmt.Sprint(node, kind, key), Cost: 1, At: time.Since(began).Microseconds()}
		got, err := n.Client(i).Decide(ctx, &pb.DecideRequest{Descriptors: map[string]string{kind: key}})
		if err == nil {
			a.Admitted, a.Degraded = got.Allowed, got.Degraded
		}
		return a, err
	}
}

// verdict looks at the worst node, where the accepted result has the median.
func (d *day) verdict(available, growth []float64) error {
	var problems []error
	if worst := slices.Min(available); worst < 0.9999 {
		problems = append(problems, fmt.Errorf("a node was right and in time for only %.6f", worst))
	}
	if worst := slices.Max(growth); worst > 0.05 {
		problems = append(problems, fmt.Errorf("the memory of a node grew by %.3f", worst))
	}
	first, last := d.hours[0], d.hours[len(d.hours)-1]
	for i := range nodes {
		for _, what := range []string{goroutines, files} {
			if a, b := first.Nodes[i].Uses[what], last.Nodes[i].Uses[what]; b > a*1.05+10 {
				problems = append(problems, fmt.Errorf("node %d: %s went from %.0f to %.0f", i, what, a, b))
			}
		}
	}
	for i, h := range d.hours {
		if len(h.Violations) > 0 {
			problems = append(problems, fmt.Errorf("part %d: limits gave too much: %v", i+1, h.Violations))
		}
	}
	return errors.Join(problems...)
}
