// Command cluster is scenario A17: it installs the Helm chart on a Kubernetes
// cluster in containers (kind), then upgrades, rolls back, scales and loses a
// machine, all while load runs. For each step it says how many decisions
// failed, and at the end whether a limit gave too much.
//
//	docker build -f deploy/docker/Dockerfile -t seki . && go run ./cmd/cluster
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/Siddhesh-source/seki/internal/evidence"
	"github.com/Siddhesh-source/seki/internal/service"
)

const metricsServer = "https://github.com/kubernetes-sigs/metrics-server/releases/download/v0.9.2/components.yaml"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "cluster:", err)
		os.Exit(1)
	}
}

// sh runs one command line and returns what it prints.
func sh(ctx context.Context, line string) (string, error) {
	c := exec.CommandContext(ctx, "bash", "-c", line)
	c.Stderr = os.Stderr
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", line, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func all(ctx context.Context, lines ...string) error {
	for _, l := range lines {
		if _, err := sh(ctx, l); err != nil {
			return err
		}
	}
	return nil
}

func run(ctx context.Context) error {
	token, hash := service.NewToken()
	clients := fmt.Sprintf(`{"clients":[{"name":"load","namespaces":["bench"],"tokens":[{"sha256":%q}]}]}`, hash)
	defer func() { _, _ = sh(context.WithoutCancel(ctx), "kind delete cluster -q --name seki") }()
	const helm = "helm upgrade seki deploy/helm/seki -f cmd/cluster/values.yaml --wait --timeout 3m "
	err := all(ctx,
		"kind create cluster --name seki --config cmd/cluster/kind.yaml --wait 2m",
		// kind itself would ask for the files of every platform, which are not here.
		"docker tag seki seki:one && docker tag seki seki:two && docker pull -q redis:8.12.2",
		"f=$(mktemp) && docker save --platform linux/$(go env GOARCH) -o $f seki:one seki:two redis:8.12.2 && kind load image-archive --name seki $f; rm $f",
		"kubectl apply -f cmd/cluster/redis.yaml && kubectl wait --for=condition=ready pod/redis --timeout=2m",
		"kubectl create secret generic seki --from-literal=key='only for measuring, not a secret!' --from-literal=clients.json='"+clients+"'",
		"curl -sSfL "+metricsServer+" | sed 's/- --metric-resolution=15s/&\\n        - --kubelet-insecure-tls/' | kubectl apply -f -",
		strings.Replace(helm, "upgrade", "install", 1))
	if err != nil {
		return err
	}
	if err := walls(ctx); err != nil {
		return err
	}
	l, err := start(ctx, "127.0.0.1:18099", token)
	if err != nil {
		return err
	}
	replicas := func(want string) string {
		return "until [ \"$(kubectl get deployment seki -o jsonpath='{.status.readyReplicas}')\" " + want + " ]; do sleep 1; done"
	}
	var lost string
	steps := []struct {
		name string
		do   func() error
	}{
		{"nothing", func() error { return nil }},
		{"upgrade", func() error { return all(ctx, helm+"--set image.tag=two") }},
		{"roll back", func() error { return all(ctx, "helm rollback seki --wait --timeout 3m") }},
		{"scale from 3 to 5", func() error { return all(ctx, helm+"--set replicas=5", replicas("-eq 5")) }},
		{"scale from 5 to 3", func() error { return all(ctx, helm+"--set replicas=3", replicas("-eq 3")) }},
		{"scale by itself", func() error {
			return all(ctx, helm+"--set autoscaling.enabled=true --set autoscaling.max=5 --set autoscaling.cpu=10", replicas("-gt 3"))
		}},
		{"lose a machine", func() (err error) {
			// The one of the newest pod: it has at least that one.
			lost, err = sh(ctx, "kubectl get pods -l app.kubernetes.io/name=seki --sort-by=.metadata.creationTimestamp -o jsonpath='{.items[-1:].spec.nodeName}'")
			if err != nil {
				return err
			}
			was, err := sh(ctx, "kubectl get deployment seki -o jsonpath='{.status.readyReplicas}'")
			if err != nil {
				return err
			}
			return all(ctx, "docker kill "+lost, replicas("-lt "+was), replicas("-ge "+was))
		}},
		{"the machine comes back", func() error {
			return all(ctx, "docker start "+lost, "kubectl wait --for=condition=ready node/"+lost+" --timeout=2m")
		}},
	}
	for _, s := range steps {
		fmt.Println(time.Now().Format(time.TimeOnly), s.name)
		l.step(s.name)
		if err := s.do(); err != nil {
			return errors.Join(err, all(context.WithoutCancel(ctx), "kubectl get pods -o wide >&2; kubectl get events --sort-by=.lastTimestamp | tail -15 >&2"))
		}
		time.Sleep(15 * time.Second) // what comes after it counts as well
	}
	r, err := l.stop()
	if err != nil {
		return err
	}
	return errors.Join(evidence.Write(os.Stdout, r), evidence.SaveRaw("kubernetes", r), r.verdict())
}

// walls checks the network policy: anybody may ask for decisions, and nobody
// may read the metrics. The network needs a moment until it knows a new pod.
func walls(ctx context.Context) error {
	pod, err := sh(ctx, "kubectl get pods -l app.kubernetes.io/name=seki -o jsonpath='{.items[0].status.podIP}'")
	if err != nil {
		return err
	}
	for port, open := range map[int]bool{8080: true, 9090: false} {
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Second) {
			_, err := sh(ctx, "kubectl exec redis -- timeout 3 bash -c '</dev/tcp/"+pod+"/"+strconv.Itoa(port)+"' 2> /dev/null")
			if (err == nil) == open {
				break
			}
			if time.Now().After(end) {
				return fmt.Errorf("port %d of a node: reachable is %t", port, err == nil)
			}
		}
	}
	return nil
}
