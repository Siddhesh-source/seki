package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Siddhesh-source/seki/internal/control"
	"github.com/Siddhesh-source/seki/internal/rig"
	"github.com/Siddhesh-source/seki/internal/storage"
)

func lose(ctx context.Context, redis string) (t trial, err error) {
	t.Steps, t.Used, t.Admitted = map[string]float64{}, map[string]int{}, map[string]int{}
	dsn, err := archive(ctx, "up")
	if err != nil {
		return t, err
	}
	if err := errors.Join(storage.InstallPostgres(ctx, dsn), control.Install(ctx, dsn)); err != nil {
		return t, err
	}
	if _, err := change(ctx, dsn, 1); err != nil {
		return t, err
	}
	err = nodes(ctx, redis, dsn, func(n *rig.Nodes) (err error) {
		if t.Used["in the backup"], err = use(ctx, n, "in the backup", quota/2); err != nil {
			return err
		}
		if _, err := archive(ctx, "backup"); err != nil {
			return err
		}
		// From here on it is only in the archive ...
		if t.Used["in the archive"], err = use(ctx, n, "in the archive", quota); err != nil {
			return err
		}
		if t.Changes, err = change(ctx, dsn, 2); err != nil {
			return err
		}
		if _, err := archive(ctx, "flush"); err != nil {
			return err
		}
		// ... and from here on nowhere: what the last minute may lose.
		t.Used["nowhere"], err = use(ctx, n, "nowhere", quota)
		return err
	})
	if err != nil {
		return t, err
	}

	if _, err := archive(ctx, "lose"); err != nil {
		return t, err
	}
	lost := time.Now()
	step := func(what string) { t.Steps[what] = time.Since(lost).Seconds() }
	if dsn, err = archive(ctx, "restore"); err != nil {
		return t, err
	}
	step("database restored, with a standby")
	if err := storage.Restored(ctx, dsn, "a trial"); err != nil {
		return t, err
	}
	return t, nodes(ctx, redis, dsn, func(n *rig.Nodes) error {
		for i := range 2 {
			d, err := decide(ctx, n, i, "easy", fmt.Sprint(lost.UnixNano()))
			if err != nil {
				return err
			}
			if !d.Allowed || d.PolicyVersion != 2 || d.Limit != 1002 {
				return fmt.Errorf("not the last policies: %v", d)
			}
		}
		step("both nodes decide by the last policies")
		t.Minutes = time.Since(lost).Minutes()
		for _, key := range []string{"in the backup", "in the archive", "nowhere", "never seen"} {
			if t.Admitted[key], err = use(ctx, n, key, 20); err != nil {
				return err
			}
			if t.Admitted[key] > 0 {
				return fmt.Errorf("%q was refilled: %d admitted", key, t.Admitted[key])
			}
		}
		s, err := control.Open(ctx, dsn)
		if err != nil {
			return err
		}
		defer s.Close()
		history, err := s.History(ctx, "bench", 0)
		if err == nil && len(history) != t.Changes {
			err = fmt.Errorf("%d of %d changes are left", len(history), t.Changes)
		}
		return err
	})
}
