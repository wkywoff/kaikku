package ingest

import (
	"os"
	"regexp"
	"strconv"
	"testing"
)

func cpuShares(t *testing.T, compose, service string) int {
	t.Helper()
	block := regexp.MustCompile(`(?s)\n  ` + service + `:\n(.*?)\n\n`).FindStringSubmatch(compose)
	if block == nil {
		t.Fatalf("no %s service in compose.yaml", service)
	}
	set := regexp.MustCompile(`\n    cpu_shares: (\d+)`).FindStringSubmatch(block[1])
	if set == nil {
		return 1024
	}
	n, err := strconv.Atoi(set[1])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCompose_DownloadsGiveWayToListeners(t *testing.T) {
	b, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	api, worker := cpuShares(t, string(b), "api"), cpuShares(t, string(b), "worker")
	if worker*4 > api {
		t.Errorf("cpu_shares: api %d, worker %d; a long queue of downloads slows the start of songs", api, worker)
	}
}
