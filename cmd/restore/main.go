// Command restore measures B25: from the loss of PostgreSQL, with its standby
// and the disks of all nodes, until new nodes decide by the last policies. It
// also checks what came back: every change of the policies, and strict quotas
// closed, not refilled.
//
//	restore -redis ADDRESS
//
// It starts and removes PostgreSQL servers with bench/postgres-archive.sh. Add
// -machine and -topology to write accepted results.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"time"

	"github.com/Siddhesh-source/seki/internal/control"
	"github.com/Siddhesh-source/seki/internal/evidence"
	"github.com/Siddhesh-source/seki/internal/rig"
	pb "github.com/Siddhesh-source/seki/sdk/go/sekiv1"
)

const quota = 100

func document(version int) string {
	const text = `{"id":%q,"match":{%q:"*"},"algorithm":{"type":"fixed_window","limit":%d,"calendar":"month","zone":"UTC"},
		"profile":%q,"accounting":"compensated","on_failure":{"mode":"closed"}}`
	return `{"namespace":"bench","policies":[` + fmt.Sprintf(text, "easy", "easy", 1000+version, "standard") + "," +
		fmt.Sprintf(text, "strict", "strict", quota, "strict") + `]}`
}

// trial is one run.
type trial struct {
	Minutes  float64            `json:"minutes"`
	Steps    map[string]float64 `json:"seconds_since_the_loss"`
	Changes  int                `json:"changes_before_and_after"`
	Used     map[string]int     `json:"used_before_the_loss"`
	Admitted map[string]int     `json:"admitted_after_the_restore"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "restore:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	redis := flag.String("redis", "127.0.0.1:6390", "address of Redis")
	runs := flag.Int("runs", 3, "how often")
	machine := flag.String("machine", "", "CPU, cores, memory, system")
	topology := flag.String("topology", "", "what runs where")
	flag.Parse()
	commit := ""
	if *machine != "" && *topology != "" {
		var err error
		if commit, err = evidence.Commit(); err != nil {
			return err
		}
	}
	var all []trial
	var minutes []float64
	for range *runs {
		t, err := lose(ctx, *redis)
		if _, bad := archive(context.WithoutCancel(ctx), "down"); err == nil {
			err = bad
		}
		if err != nil {
			return err
		}
		if err := evidence.Write(os.Stdout, t); err != nil {
			return err
		}
		all, minutes = append(all, t), append(minutes, t.Minutes)
	}
	fmt.Printf("B25 %.2f\n", minutes)
	if commit == "" {
		return nil
	}
	return evidence.Save(evidence.Result{Target: "B25", Commit: commit, Machine: *machine, Topology: *topology,
		Command: "go run ./cmd/restore " + strings.Join(os.Args[1:], " "), Runs: minutes}, all)
}

func archive(ctx context.Context, what string) (string, error) {
	c := exec.CommandContext(ctx, "bash", "bench/postgres-archive.sh", what)
	c.Stderr = os.Stderr
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("postgres-archive.sh %s: %w", what, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// nodes starts two that have never run before.
func nodes(ctx context.Context, redis, dsn string, f func(*rig.Nodes) error) error {
	r, err := rig.New(ctx, map[string]string{"bench": document(0)})
	if err != nil {
		return err
	}
	defer r.Close()
	r.Redis, r.Control, r.Postgres = []string{redis}, dsn, func(int) string { return dsn }
	return r.With(ctx, 2, 2, f)
}

func decide(ctx context.Context, n *rig.Nodes, i int, kind, key string) (*pb.DecideResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return n.Client(i).Decide(n.Sign(ctx), &pb.DecideRequest{Descriptors: map[string]string{kind: key}})
}

// use asks for a strict quota so many times.
func use(ctx context.Context, n *rig.Nodes, key string, times int) (admitted int, err error) {
	for i := range times {
		d, err := decide(ctx, n, i, "strict", key)
		if err == nil && d.Degraded {
			err = errors.New("PostgreSQL did not answer")
		}
		if err != nil {
			return admitted, err
		}
		if d.Allowed {
			admitted++
		}
	}
	return admitted, nil
}

func change(ctx context.Context, dsn string, version int) (changes int, err error) {
	s, err := control.Open(ctx, dsn)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	now, err := s.State(ctx, "bench")
	if err != nil {
		return 0, err
	}
	for _, c := range []control.Change{{Action: control.Save, Document: document(version)}, {Action: control.Activate, Version: int64(version)}} {
		c.Namespace, c.Actor, c.Reason = "bench", "restore", fmt.Sprint("version ", version)
		if now, err = s.Apply(ctx, now.Revision, c); err != nil {
			return 0, err
		}
	}
	return int(now.Revision), nil
}
