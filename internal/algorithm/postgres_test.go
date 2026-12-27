package algorithm_test

import (
	"math/rand/v2"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Siddhesh-source/seki/internal/algorithm"
	"github.com/Siddhesh-source/seki/internal/algorithm/replay"
	"github.com/Siddhesh-source/seki/internal/testenv"
)

// The functions are compared with the same models as the scripts.
func TestOnPostgres(t *testing.T) {
	t.Parallel()
	c, err := pgxpool.ParseConfig(testenv.Postgres(t).DSN())
	if err != nil {
		t.Fatal(err)
	}
	c.MaxConns = 20
	db, err := pgxpool.NewWithConfig(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	for range 2 { // it can be installed again
		if _, err := db.Exec(t.Context(), algorithm.PostgresSchema, pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatal(err)
		}
	}
	replayed := func(t *testing.T, run func(replay.Backend, uint64) (replay.Result, error)) {
		t.Helper()
		seed := uint64(time.Now().UnixNano())
		res, err := run(replay.OnPostgres(db), seed)
		if err != nil {
			t.Fatal(err)
		}
		if res.Mismatches > 0 || res.Allowed == 0 || res.Allowed == res.Steps {
			t.Errorf("seed %d: %d mismatches, %d of %d allowed: %s", seed, res.Mismatches, res.Allowed, res.Steps, res.First)
		}
	}
	t.Run("FunctionsMatchTheirModels", func(t *testing.T) {
		t.Parallel()
		each(t, func(t *testing.T, kind algorithm.Kind) {
			replayed(t, func(b replay.Backend, seed uint64) (replay.Result, error) {
				return replay.Run(t.Context(), b, "pg"+string(kind), kind, 20_000, seed)
			})
		})
	})
	t.Run("SeveralLimitsMatchTheirModels", func(t *testing.T) {
		t.Parallel()
		replayed(t, func(b replay.Backend, seed uint64) (replay.Result, error) {
			return replay.Together(t.Context(), b, "together", 20_000, seed)
		})
	})

	// The clock was far ahead, and a state from then is still there.
	t.Run("GivingBackLongBefore", func(t *testing.T) {
		const now, ahead = 1e15, 1e15 + 1e12
		for _, kind := range algorithm.Kinds {
			l := algorithm.Limit{Kind: kind, Count: 1, Period: 1000}
			if kind == algorithm.TokenBucket || kind == algorithm.LeakyBucket || kind == algorithm.GCRA {
				l.Burst = 1
			}
			r := one("ahead"+string(kind), l, 1)
			r.Record, r.Asks = "record"+string(kind), "x"
			var b pgx.Batch
			var reply []int64
			algorithm.Queue(&b, r, []int64{now}, now).QueryRow(func(row pgx.Row) error { return row.Scan(&reply) })
			algorithm.Queue(&b, one("ahead"+string(kind), l, 1), []int64{ahead}, ahead)
			if err := db.SendBatch(t.Context(), &b).Close(); err != nil {
				t.Fatalf("%s: %v", kind, err)
			}
			a, err := r.Parse(reply)
			if err != nil {
				t.Fatal(err)
			}
			var back pgx.Batch
			algorithm.QueueBack(&back, r, a, now+1)
			if err := db.SendBatch(t.Context(), &back).Close(); err != nil {
				t.Errorf("%s: %v", kind, err)
			}
		}
	})
}

// After a restore, a limit that the backup does not know, or knows from before,
// behaves like one that was used up at that moment. Once released, it does not.
func TestRestored(t *testing.T) {
	t.Parallel()
	c, err := pgxpool.ParseConfig(testenv.Postgres(t).DSN())
	if err != nil {
		t.Fatal(err)
	}
	c.ConnConfig.RuntimeParams["synchronous_commit"] = "off" // nothing is lost here, and the disk is slow
	db, err := pgxpool.NewWithConfig(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err := db.Exec(t.Context(), algorithm.PostgresSchema, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
	seed := uint64(time.Now().UnixNano())
	r := rand.New(rand.NewPCG(seed, 0))
	const restored = 1_800_000_000_000_000
	type trial struct {
		kind  algorithm.Kind
		limit algorithm.Limit
		key   string
	}
	ask := func(key string, l algorithm.Limit, cost, now int64) (a algorithm.Answer) {
		t.Helper()
		var b pgx.Batch
		var reply []int64
		req := one(key, l, cost)
		algorithm.Queue(&b, req, []int64{now}, now).QueryRow(func(row pgx.Row) error { return row.Scan(&reply) })
		if err := db.SendBatch(t.Context(), &b).Close(); err != nil {
			t.Fatalf("seed %d: %+v: %v", seed, l, err)
		}
		a, err := req.Parse(reply)
		if err != nil {
			t.Fatalf("seed %d: %+v: %v", seed, l, err)
		}
		a.Created = 0 // a limit that nobody has asked for is new, a closed one too
		return a
	}
	var trials []trial
	for _, kind := range algorithm.Kinds {
		for i := range 30 {
			l := replay.Limit(r, kind)
			if l.Period == 0 { // of a calendar
				l = algorithm.Limit{Kind: kind, Count: 1 + r.Int64N(100), Period: 1 + r.Int64N(1e9)}
			}
			key := string(kind) + string(rune('A'+i))
			if a := ask("used"+key, l, l.Capacity(), restored); !a.Allowed {
				t.Fatalf("seed %d: %+v: %+v", seed, l, a)
			}
			if i%2 == 0 {
				ask("back"+key, l, 1, restored-1)
			}
			trials = append(trials, trial{kind, l, key})
		}
	}
	if _, err := db.Exec(t.Context(), "INSERT INTO seki.restored (at, reason) VALUES ($1, 'a test')", int64(restored)); err != nil {
		t.Fatal(err)
	}
	allowed := 0
	for _, c := range trials {
		if a := ask("new"+c.key, c.limit, 1, restored); a.Allowed {
			t.Errorf("seed %d: %+v is open at once", seed, c.limit)
		}
		for now := int64(restored); now < restored+2*c.limit.Period; now += 1 + r.Int64N(1+c.limit.Period/4) {
			cost := 1 + r.Int64N(c.limit.Capacity())
			used, back := ask("used"+c.key, c.limit, cost, now), ask("back"+c.key, c.limit, cost, now)
			if !reflect.DeepEqual(used, back) {
				t.Fatalf("seed %d: %+v after %d: used up %+v, restored %+v", seed, c.limit, now-restored, used, back)
			}
			if used.Allowed {
				allowed++
			}
		}
	}
	if allowed < 100 {
		t.Errorf("only %d were allowed again", allowed)
	}
	if _, err := db.Exec(t.Context(), "UPDATE seki.restored SET released = now(), released_by = 'me', released_reason = 'counted by hand'"); err != nil {
		t.Fatal(err)
	}
	for _, c := range trials {
		if a := ask("new"+c.key, c.limit, 1, restored); !a.Allowed {
			t.Errorf("seed %d: %+v is closed after the release", seed, c.limit)
		}
	}
}
