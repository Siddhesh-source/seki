package main

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// What is read of a node.
const (
	memory     = "process_resident_memory_bytes"
	goroutines = "go_goroutines"
	files      = "process_open_fds"
)

func read(ctx context.Context, admin string) (map[string]float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+admin+"/metrics", nil)
	if err != nil {
		return nil, err
	}
	got, err := http.DefaultClient.Do(r)
	if err != nil {
		return nil, err
	}
	defer got.Body.Close()
	uses := map[string]float64{}
	lines := bufio.NewScanner(got.Body)
	for lines.Scan() {
		if name, text, _ := strings.Cut(lines.Text(), " "); name == memory || name == goroutines || name == files {
			if uses[name], err = strconv.ParseFloat(text, 64); err != nil {
				return nil, err
			}
		}
	}
	if len(uses) != 3 {
		return nil, fmt.Errorf("%s: only %d of 3 metrics", admin, len(uses))
	}
	return uses, lines.Err()
}
