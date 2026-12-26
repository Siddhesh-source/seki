package seki

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"

	pb "github.com/Siddhesh-source/seki/sdk/go/sekiv1"
)

// deaf carries bytes until its line is dead: then it swallows them, and closes
// nothing, like a machine that has lost its power.
type deaf struct {
	net.Conn
	dead *atomic.Bool
}

func (d deaf) Write(b []byte) (int, error) {
	if d.dead.Load() {
		return len(b), nil
	}
	return d.Conn.Write(b)
}

// When a machine dies, its connection stays open. The client notices, and uses
// another one within 15 seconds.
func TestDeadMachine(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	pb.RegisterDecisionServiceServer(s, &node{answer: func(context.Context, int32) (*pb.DecideResponse, error) {
		return &pb.DecideResponse{Allowed: true}, nil
	}})
	go func() { _ = s.Serve(l) }() // ends with Stop
	defer s.Stop()
	way, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer way.Close()
	first := &atomic.Bool{}
	go func() {
		for dead := first; ; dead = new(atomic.Bool) { // only the first line dies
			from, err := way.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", l.Addr().String())
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(deaf{to, dead}, from) }()
			go func() { _, _ = io.Copy(deaf{from, dead}, to) }()
		}
	}()
	c, err := New(Options{Address: way.Addr().String(), Plaintext: true, Fallback: Closed(), Timeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ask := func() bool {
		d, err := c.Decide(t.Context(), Request{Descriptors: map[string]string{"user": "alice"}})
		if err != nil {
			t.Fatal(err)
		}
		return !d.Degraded
	}
	if !ask() {
		t.Fatal("no answer from a node that is there")
	}
	first.Store(true)
	start := time.Now()
	if ask() {
		t.Fatal("an answer over a dead line")
	}
	for !ask() {
		if time.Since(start) > 20*time.Second {
			t.Fatal("still on the dead line")
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("back after %s", time.Since(start).Round(100*time.Millisecond))
}
